package engine

// The attachments half of a load (DAT-01).
//
// An exported document carries a `_files` manifest: the File rows attached to
// it, each with the sha256 of its bytes. The bytes themselves sit under the
// directory's files/ folder. Loading them means three things, in this order:
// check the checksum, write the bytes, write the File row — with its own id
// and its own url, because every link to that file is the url.
//
// The one guard that is not about fidelity is the extension. The upload
// handler never lets a public file keep an extension a browser would execute
// on this origin, and an import must not be the way around it.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/storage"
)

// dangerousExt lists the extensions a browser would execute on this origin.
// RandomFileName rewrites them to .bin; an import, which keeps the url it is
// given, refuses them instead (unsafePublicExt).
var dangerousExt = map[string]bool{".html": true, ".htm": true, ".svg": true, ".xhtml": true,
	".xml": true, ".js": true, ".mjs": true, ".wasm": true, ".shtml": true}

// unsafePublicExt applies the upload handler's rule to an imported public
// file: an extension a browser would execute on this origin, one with a
// character outside [a-z0-9], an empty one or an implausibly long one. Upload
// rewrites such a name to .bin because it chooses the stored name; an import
// keeps the url it is given, so it has to refuse instead.
func unsafePublicExt(names ...string) (bool, string) {
	for _, name := range names {
		ext := strings.ToLower(filepath.Ext(name))
		switch {
		case ext == "":
			continue
		case dangerousExt[ext], ext == ".", len(ext) > 10:
			return true, ext
		}
		for _, r := range ext[1:] {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				return true, ext
			}
		}
	}
	return false, ""
}

// importAttachments loads the files one document carries. It returns how many
// it wrote; a file already on the site is left alone, so a second run neither
// duplicates the row nor rewrites the bytes.
func (c *Ctx) importAttachments(a ImportArgs, src *ImportSource, stage importStage, rec ImportRecord, doc Doc) (int, []string, error) {
	files, ok := rec.Doc["_files"].([]any)
	if !ok || len(files) == 0 {
		return 0, nil, nil
	}
	n := 0
	var notes []string
	for _, raw := range files {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		f := importFileFrom(m)
		if f.Missing {
			notes = append(notes, fmt.Sprintf("%s %s: the export marked %s as missing; its bytes were already gone",
				stage.source, doc.ID(), f.FileURL))
			continue
		}
		key, ok := storage.KeyFromURL(f.FileURL)
		if !ok {
			return n, notes, cerr.Validation("{0} is not a file url this site can hold", f.FileURL)
		}
		if strings.HasPrefix(key, "public/") {
			// What decides how a browser treats the bytes is the url it
			// fetches, not the name the record carries, so the url is what is
			// judged — and the name too, since it reaches the browser in the
			// Content-Disposition of a download.
			if bad, ext := unsafePublicExt(key, f.FileName); bad {
				return n, notes, cerr.Validation("{0} is public and {1} would be served as active content from this site", f.FileURL, ext)
			}
		}
		exists, err := c.idExists("File", f.ID)
		if err != nil {
			return n, notes, err
		}
		if err := c.refuseOtherSpaceFile(f.FileURL); err != nil {
			return n, notes, err
		}
		if err := c.putAttachmentBytes(src, f, key); err != nil {
			return n, notes, err
		}
		if exists {
			continue
		}
		file := Doc{
			"doctype": "File", "id": f.ID, "file_name": f.FileName, "file_url": f.FileURL,
			"file_size": f.Size, "content_type": f.ContentType, "is_private": f.Private,
			"attached_to_doctype": stage.target, "attached_to_id": doc.ID(), "attached_to_field": f.Field,
			"owner": doc["owner"], "creation": doc["creation"], "modified": doc["modified"],
			"modified_by": doc["modified_by"],
		}
		if a.DryRun {
			n++
			continue
		}
		if _, err := c.ImportDoc(file, ImportOpts{}); err != nil {
			return n, notes, err
		}
		n++
	}
	return n, notes, nil
}

// refuseOtherSpaceFile refuses a url that a File of another space already
// holds. Storage keys carry no tenant: writing the bytes would overwrite that
// space's file, and deleting this one later would delete them. The same
// export loaded into two tenants meets this on its first attachment.
func (c *Ctx) refuseOtherSpaceFile(url string) error {
	other, err := c.otherSpaceHoldsFile(url)
	if err != nil {
		return err
	}
	if other {
		return cerr.Validation("{0} already belongs to a file of another tenant: storage keys are site-wide, so loading it here would overwrite that file", url)
	}
	return nil
}

// otherSpaceHoldsFile reports whether a File of another space already names
// url. Storage keys carry no tenant, so such a row is the owner of those bytes.
func (c *Ctx) otherSpaceHoldsFile(url string) (bool, error) {
	if !c.Tenancy() || url == "" {
		return false, nil
	}
	var other bool
	err := c.elevated(func() error {
		return c.Q().QueryRow(c.Ctx, `SELECT EXISTS (SELECT 1 FROM tab_file WHERE file_url = $1 AND tenant <> $2)`,
			url, c.Tenant).Scan(&other)
	})
	return other, err
}

// putAttachmentBytes verifies the bytes against the manifest before they are
// written. A dry run reads and checks them and writes nothing: knowing the
// bytes are there and are the right ones is most of what a rehearsal is for.
func (c *Ctx) putAttachmentBytes(src *ImportSource, f ExportFile, key string) error {
	path := src.AttachmentPath(f.FileURL, key)
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cerr.Validation("{0} is not in the export: {1} is missing", f.FileURL, filepath.Base(path))
		}
		return err
	}
	if f.SHA256 != "" {
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != f.SHA256 {
			return cerr.Validation("{0} does not match its checksum: the export recorded {1}, the file on disk is {2}", f.FileURL, short(f.SHA256), short(got))
		}
	}
	if c.Flags["rollback"] == true {
		return nil
	}
	return c.E.Storage().Put(c.Ctx, key, bytes.NewReader(b), int64(len(b)), f.ContentType)
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// importFileFrom reads one `_files` entry.
func importFileFrom(m map[string]any) ExportFile {
	f := ExportFile{
		ID: db.Str(m["id"]), AttachedTo: db.Str(m["attachedTo"]), Field: db.Str(m["field"]),
		FileName: db.Str(m["fileName"]), FileURL: db.Str(m["fileUrl"]), ContentType: db.Str(m["contentType"]),
		SHA256: db.Str(m["sha256"]),
	}
	if v, ok := m["private"].(bool); ok {
		f.Private = v
	}
	if v, ok := m["missing"].(bool); ok {
		f.Missing = v
	}
	f.Size = int64(toFloat(m["size"]))
	if f.ID == "" {
		f.ID = randomID()
	}
	return f
}
