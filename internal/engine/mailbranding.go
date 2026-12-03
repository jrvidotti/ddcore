package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"

	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/mail"
)

// defaultLetterHead picks "the" Letter Head: the controller keeps one default,
// and should several exist anyway (a direct SQL write), the most recently
// modified enabled one wins. Print and mail read the same one.
const defaultLetterHead = `WHERE is_default AND NOT disabled ORDER BY modified DESC, id LIMIT 1`

// MailLogoMaxBytes caps the logo a message carries. It travels inside every
// message, so a print-sized image would be paid for again on each one.
const MailLogoMaxBytes = 256 << 10

// mailLogoTypes are the images every mail client draws. WebP is not among them.
var mailLogoTypes = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif"}

// mailBranding reads the look of this space's mail off its default Letter
// Head. Letter Head belongs to the tenant, so a tenant's own default overrides
// the site's and a tenant without one sends the core's neutral look.
//
// Nothing here stops a message. A logo that cannot be read is logged and left
// out: a recovery link matters more than a crest.
func (c *Ctx) mailBranding() mail.Branding {
	if _, err := c.St.DocType("Letter Head"); err != nil {
		return mail.Branding{}
	}
	// Read in this space but outside the job's transaction: should the query
	// fail (a site upgraded without `ddcore migrate`, say), the transaction that
	// records the delivery must not be left aborted along with it.
	rows, err := db.Select(c.Ctx, c.space(), `SELECT id, letter_head_name, image, align, mail_logo, mail_accent_color,
		mail_heading_color, mail_footer FROM tab_letter_head `+defaultLetterHead)
	if err != nil {
		c.E.Log.Warn("mail: could not read the default Letter Head; sending without branding", "err", err)
		return mail.Branding{}
	}
	if len(rows) == 0 {
		return mail.Branding{}
	}
	r := rows[0]
	name := db.Str(r["letter_head_name"])
	br := mail.Branding{
		Align:   db.Str(r["align"]),
		Accent:  db.Str(r["mail_accent_color"]),
		Heading: db.Str(r["mail_heading_color"]),
		Footer:  db.Str(r["mail_footer"]),
	}
	if image := db.Str(r["image"]); db.Str(r["mail_logo"]) == "1" && image != "" {
		logo, err := c.mailLogo(db.Str(r["id"]), image)
		if err != nil {
			c.E.Log.Warn("mail: leaving the logo out", "letter_head", name, "image", image, "err", err)
		} else {
			br.Logo = logo
			if br.LogoAlt = c.St.SiteTitle(); br.LogoAlt == "" {
				br.LogoAlt = name
			}
		}
	}
	return br
}

// mailLogo reads the Letter Head's image as an inline part. Its Content-ID is
// derived from the bytes, so a client that caches inline images by id never
// shows last year's logo.
//
// The bytes are mailed to whoever the message goes to, and storage keys carry
// no tenant, so a URL alone vouches for nothing: one tenant's System Manager
// could type another tenant's private file into `image` and mail it to
// themselves. The image is read only when this space holds a File with that
// URL attached to this very Letter Head through `image` — which is what saving
// the Letter Head records for a file its author uploaded there.
func (c *Ctx) mailLogo(letterHead, fileURL string) (*mail.Attachment, error) {
	own, err := db.Select(c.Ctx, c.space(), `SELECT 1 FROM tab_file
		WHERE file_url = $1 AND attached_to_doctype = 'Letter Head' AND attached_to_id = $2 AND attached_to_field = 'image'
		LIMIT 1`, fileURL, letterHead)
	if err != nil {
		return nil, err
	}
	if len(own) == 0 {
		return nil, fmt.Errorf("the image is not a file uploaded to this Letter Head")
	}
	rc, err := c.OpenAttachment(fileURL)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	content, err := io.ReadAll(io.LimitReader(rc, MailLogoMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(content) > MailLogoMaxBytes {
		return nil, fmt.Errorf("the image is larger than %d KiB", MailLogoMaxBytes>>10)
	}
	typ := http.DetectContentType(content)
	ext, ok := mailLogoTypes[typ]
	if !ok {
		return nil, fmt.Errorf("the image is %s; mail takes PNG, JPEG or GIF", typ)
	}
	sum := sha256.Sum256(content)
	id := hex.EncodeToString(sum[:8])
	return &mail.Attachment{
		Filename: "logo." + ext, ContentType: typ, Content: content,
		ContentID: "logo-" + id + "@ddcore",
	}, nil
}
