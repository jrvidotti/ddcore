package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/db"
	"github.com/jrvidotti/ddcore/internal/meta"
	"github.com/jrvidotti/ddcore/internal/storage"
)

// A tenant's look: the `brand_*` fields of its Site Tenant, laid over the
// site's own theme key by key once a session works in the tenant. The sign-in
// page wears it too, for a tenant that turned `brand_sign_in` on (SignInBrand).

// FontFace is one file of a tenant's font and the weights it stands for.
type FontFace struct{ Family, URL, Format, Weight string }

// css: every part is the framework's own but the URL, made of a slug and a hash.
func (f FontFace) css() string {
	return `@font-face{font-family:` + f.Family + `;src:url(` + f.URL + `) format('` + f.Format + `');font-weight:` + f.Weight + `;font-display:swap}`
}

const headingFamily, bodyFamily = "ddcore-tenant-heading", "ddcore-tenant-body"

// tenantFonts are the font fields, each family from its lightest file up.
var tenantFonts = []struct {
	name, family string
	weight       int
}{
	{"heading_regular", headingFamily, 400}, {"heading_bold", headingFamily, 600},
	{"body_regular", bodyFamily, 400}, {"body_semibold", bodyFamily, 600}, {"body_bold", bodyFamily, 700},
}

var brandFontTypes = map[string]struct{ mime, format string }{
	".woff2": {"font/woff2", "woff2"}, ".woff": {"font/woff", "woff"}, ".ttf": {"font/ttf", "truetype"},
}

// tenantBrandFiles are the fields that hold a file, by the name in its URL.
var tenantBrandFiles = []string{"logo", "favicon", "heading_regular", "heading_bold", "body_regular", "body_semibold", "body_bold"}

var tenantBrandColors = []string{"primary", "link", "title", "text", "muted", "selected", "on_selected", "bg", "border", "control",
	"sidebar_bg", "sidebar_text", "sidebar_active", "sidebar_on_active"}

func tenantBrandColumns() string {
	cols := []string{"brand_font_size"}
	for _, list := range [][]string{tenantBrandColors, tenantBrandFiles} {
		for _, n := range list {
			cols = append(cols, "brand_"+n)
		}
	}
	return strings.Join(cols, ", ")
}

func brandVersion(fileURL string) string {
	sum := sha256.Sum256([]byte(fileURL))
	return hex.EncodeToString(sum[:])[:12]
}

// Brand is the look of the space this ctx works in: the site's, with the
// tenant's over it. Read outside the transaction, so that a site not migrated
// yet boots with the site's look instead of not at all.
func (c *Ctx) Brand() (*Brand, error) {
	site := c.St.Brand()
	if !c.Tenancy() || c.Tenant == "" || c.User == "Guest" {
		return site, nil
	}
	if b := c.E.tenantBrand(c.Ctx, site, c.space(), c.Tenant, ""); b != nil {
		return b, nil
	}
	return site, nil
}

// signInShown picks the tenants whose look the sign-in page may wear. One that
// is disabled, one that did not turn it on and one that does not exist answer
// alike: before a sign-in, nothing tells which tenants a site has.
const signInShown = ` AND enabled IS TRUE AND brand_sign_in IS TRUE`

// SignInBrand is the look of the sign-in page for a visitor who came for
// tenant, and whether it is that tenant's; the site's own otherwise.
func (e *Engine) SignInBrand(ctx context.Context, st *State, tenant string) (*Brand, bool) {
	if on, err := e.tenancy(ctx); on && err == nil && db.ValidTenantID(tenant) {
		if b := e.tenantBrand(ctx, st.Brand(), spaceStatements{e: e}, tenant, signInShown); b != nil {
			return b, true
		}
	}
	return st.Brand(), false
}

// tenantBrand lays tenant's look over site's; nil when no such tenant meets
// cond, or when it could not be read.
func (e *Engine) tenantBrand(ctx context.Context, site *Brand, q db.Querier, tenant, cond string) *Brand {
	rows, err := db.Select(ctx, q, `SELECT `+tenantBrandColumns()+` FROM `+meta.TenantTable+` WHERE id = $1`+cond, tenant)
	if err != nil {
		e.Log.Warn("could not read the tenant's appearance; using the site's", "tenant", tenant, "err", err)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	// a file since deleted, or never attached, is a field left empty
	files, err := e.tenantBrandURLs(ctx, tenant)
	if err != nil {
		e.Log.Warn("could not read the tenant's files; using the site's look", "tenant", tenant, "err", err)
		return nil
	}
	return site.withTenant(tenant, func(n string) string {
		v := db.Str(rows[0]["brand_"+n])
		if slices.Contains(tenantBrandFiles, n) && !files["brand_"+n+" "+v] {
			return ""
		}
		return v
	})
}

// tenantBrandURLs is what was uploaded to the tenant's own record, as
// "field url". The operator's files are the platform space's.
func (e *Engine) tenantBrandURLs(ctx context.Context, tenant string) (map[string]bool, error) {
	out := map[string]bool{}
	err := e.InSpace(ctx, "", func(q db.Querier) error {
		rows, err := db.Select(ctx, q, `SELECT attached_to_field, file_url FROM tab_file
			WHERE attached_to_doctype = $1 AND attached_to_id = $2`, meta.TenantDocType, tenant)
		for _, r := range rows {
			out[db.Str(r["attached_to_field"])+" "+db.Str(r["file_url"])] = true
		}
		return err
	})
	return out, err
}

func (b *Brand) withTenant(tenant string, get func(string) string) *Brand {
	out := *b
	t := DeskTheme{}
	if b.Theme != nil {
		t = *b.Theme
	}
	c, s := &t.Colors, &t.Sidebar
	// derived are the site's values that go with the one replaced: its hover
	// and its text would not suit the tenant's colour
	set := func(n string, dst *string, derived ...*string) {
		// checked when saved; a value written past the controller is left out
		v := get(n)
		if v == "" || checkColor(v) != nil {
			return
		}
		*dst = v
		for _, d := range derived {
			*d = ""
		}
	}
	set("primary", &c.Primary, &c.PrimaryHover, &c.OnPrimary, &t.ThemeColor)
	set("link", &c.Link)
	set("title", &c.Title)
	set("text", &c.Text)
	set("muted", &c.Muted)
	set("selected", &c.Selected, &c.OnSelected)
	set("on_selected", &c.OnSelected)
	set("bg", &c.Bg, &c.SurfaceAlt)
	set("border", &c.Border)
	set("control", &c.Control)
	set("sidebar_bg", &s.Bg, &s.Text, &s.Active, &s.OnActive)
	set("sidebar_text", &s.Text)
	set("sidebar_active", &s.Active, &s.OnActive)
	set("sidebar_on_active", &s.OnActive)

	asset := func(n string) string {
		u := get(n)
		if u == "" {
			return ""
		}
		return "/assets/tenant/" + tenant + "/" + n + "?v=" + brandVersion(u)
	}
	if out.LogoURL = asset("logo"); out.LogoURL != "" {
		out.FaviconURL = out.LogoURL
	}
	if u := asset("favicon"); u != "" {
		out.FaviconURL = u
	}
	out.FontFaces = nil
	for i, f := range tenantFonts {
		u := asset(f.name)
		if u == "" {
			continue
		}
		// a file covers the weights up to the next one the tenant has, and the
		// lightest one everything below it
		from, to := f.weight, 900
		if n := len(out.FontFaces); n == 0 || out.FontFaces[n-1].Family != f.family {
			from = 1
		}
		for _, next := range tenantFonts[i+1:] {
			if next.family == f.family && get(next.name) != "" {
				to = next.weight - 1
				break
			}
		}
		format := brandFontTypes[strings.ToLower(path.Ext(get(f.name)))].format
		if format == "" {
			continue
		}
		out.FontFaces = append(out.FontFaces, FontFace{Family: f.family, URL: u, Format: format, Weight: fmt.Sprintf("%d %d", from, to)})
		if f.family == headingFamily {
			t.Fonts.Heading = headingFamily + ", system-ui, sans-serif"
		} else {
			t.Fonts.Body = bodyFamily + ", system-ui, sans-serif"
		}
	}
	switch size := get("font_size"); size {
	case "14px", "15px":
		out.FontSize = size
	}
	out.Theme = &t
	return &out
}

// TenantBrandFile is one file of a tenant's look, ready to be served.
type TenantBrandFile struct{ Key, ContentType, Version string }

// tenantBrandType is what a file of the look is served as: its name says so,
// because an SVG is stored as .bin (RandomFileName).
func tenantBrandType(field, fileName string) string {
	if field == "logo" || field == "favicon" {
		return BrandImageType(fileName)
	}
	return brandFontTypes[strings.ToLower(path.Ext(fileName))].mime
}

// TenantBrandFile finds the file a field of tenant's look holds; nil when
// there is none. A visitor outside the tenant (inside false) finds it only
// when the sign-in page wears that look. A URL in the field vouches for nothing, since storage
// keys carry no tenant: the file must be the one uploaded to this very field
// of this very tenant, which only the operator can do.
func (e *Engine) TenantBrandFile(ctx context.Context, tenant, name string, inside bool) (*TenantBrandFile, error) {
	on, err := e.tenancy(ctx)
	if err != nil {
		return nil, err
	}
	if !on || !slices.Contains(tenantBrandFiles, name) || !db.ValidTenantID(tenant) {
		return nil, nil
	}
	field, cond := "brand_"+name, ""
	if !inside {
		cond = signInShown
	}
	var rows []map[string]any
	// the operator's files are the platform space's
	err = e.InSpace(ctx, "", func(q db.Querier) (err error) {
		rows, err = db.Select(ctx, q, `SELECT f.file_url, f.file_name FROM `+meta.TenantTable+` t
			JOIN tab_file f ON f.file_url = t.`+field+`
			WHERE t.id = $1 AND f.attached_to_doctype = $2 AND f.attached_to_id = $1 AND f.attached_to_field = $3`+cond+` LIMIT 1`,
			tenant, meta.TenantDocType, field)
		return err
	})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	url := db.Str(rows[0]["file_url"])
	key, ok := storage.KeyFromURL(url)
	typ := tenantBrandType(name, db.Str(rows[0]["file_name"]))
	if !ok || typ == "" {
		return nil, nil
	}
	return &TenantBrandFile{Key: key, ContentType: typ, Version: brandVersion(url)}, nil
}

// checkTenantBrand refuses a look that would not work, by the rules of
// desk.theme and desk.logo, and returns a warning for one that would be hard
// to read.
func (c *Ctx) checkTenantBrand(doc Doc) (string, error) {
	d, err := c.St.DocType(meta.TenantDocType)
	if err != nil {
		return "", err
	}
	label := func(n string) string { return c.FieldLabel(d, d.Field("brand_"+n)) }
	for _, n := range tenantBrandColors {
		if v := doc.Str("brand_" + n); v != "" && checkColor(v) != nil {
			return "", cerr.Validation("{0}: {1} is not a color", label(n), v)
		}
	}
	// a value already there is not checked again: its file may be gone, and
	// that must not stand in the way of disabling the tenant
	stored, err := db.Select(c.Ctx, c.Q(), `SELECT `+tenantBrandColumns()+` FROM `+meta.TenantTable+` WHERE id = $1`, doc.Str("slug"))
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, n := range tenantBrandFiles {
		u := doc.Str("brand_" + n)
		if u == "" {
			continue
		}
		if used[u] {
			return "", cerr.Validation("{0}: upload the file to this field", label(n))
		}
		used[u] = true
		if len(stored) > 0 && db.Str(stored[0]["brand_"+n]) == u {
			continue
		}
		f, err := c.GetValues("File", map[string]any{"file_url": u}, append([]string{"file_name"}, FilePermFields...))
		if err != nil {
			return "", err
		}
		// detached is a file this person just picked on the form: the save
		// attaches it (claimAttachments)
		if f == nil || (db.Str(f["attached_to_id"]) == "" && db.Str(f["owner"]) != c.User) || (db.Str(f["attached_to_id"]) != "" && (db.Str(f["attached_to_doctype"]) != meta.TenantDocType ||
			db.Str(f["attached_to_id"]) != doc.Str("slug") || db.Str(f["attached_to_field"]) != "brand_"+n)) {
			return "", cerr.Validation("{0}: upload the file to this field", label(n))
		}
		if tenantBrandType(n, db.Str(f["file_name"])) == "" {
			if n == "logo" || n == "favicon" {
				return "", cerr.Validation("{0} takes an image: SVG, PNG, WebP, JPEG, GIF or ICO", label(n))
			}
			return "", cerr.Validation("{0} takes a font file: WOFF2, WOFF or TTF", label(n))
		}
	}
	t := c.St.Brand().withTenant(doc.Str("slug"), func(n string) string { return doc.Str("brand_" + n) }).Theme
	surface, bg := firstOf(t.Colors.Surface, deskSurface), firstOf(t.Colors.Bg, deskSurface)
	text, muted, primary := firstOf(t.Colors.Text, deskText), firstOf(t.Colors.Muted, deskMuted), firstOf(t.Colors.Primary, deskPrimary)
	sidebar := firstOf(t.Sidebar.Bg, surface)
	var poor []string
	named := map[string]bool{}
	// each pair is measured when the tenant sets either side, and named after
	// the first side it sets
	for _, p := range []struct{ fg, bg, fgField, bgField string }{
		{firstOf(t.Colors.OnPrimary, onColor(primary)), primary, "", "primary"},
		{t.Colors.Link, surface, "link", ""},
		{firstOf(t.Colors.Title, text), surface, "title", ""},
		{text, surface, "text", ""}, {muted, surface, "muted", ""},
		{text, bg, "text", "bg"}, {muted, bg, "muted", "bg"},
		{firstOf(t.onSelected(), primary), firstOf(t.Colors.Selected, surface), "on_selected", "selected"},
		{firstOf(t.sidebarText(), text), sidebar, "sidebar_text", "sidebar_bg"},
		{firstOf(t.sidebarOnActive(), primary), firstOf(t.Sidebar.Active, sidebar), "sidebar_on_active", "sidebar_active"},
	} {
		for _, field := range []string{p.fgField, p.bgField} {
			if field == "" || doc.Str("brand_"+field) == "" {
				continue
			}
			if r, ok := contrastRatio(p.fg, p.bg); ok && r < minContrast && !named[field] {
				named[field] = true
				poor = append(poor, fmt.Sprintf("%s (%.2f:1)", label(field), r))
			}
			break
		}
	}
	if len(poor) == 0 {
		return "", nil
	}
	return c.T("Text in these colors may be hard to read, below a contrast of 4.5:1: {0}", strings.Join(poor, ", ")), nil
}
