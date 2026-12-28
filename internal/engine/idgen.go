package engine

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/meta"
)

const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomID() string { return secureRandomString(10) }

var hashRun = regexp.MustCompile(`#+`)

// setID decides the id of a new document following its idGeneration rule.
func (c *Ctx) setID(d *meta.DocType, doc Doc) error {
	if err := c.assignID(d, doc, c.nextCounter); err != nil {
		return err
	}
	if ok, _ := c.idExists(d.Name, doc.Str("id")); ok {
		return cerr.Duplicate("{0} {1} already exists", c.DocTypeLabel(d), doc.Str("id")).WithTitleKey("Duplicate ID")
	}
	return nil
}

// counterFunc hands out the next number of a counter prefix. setID takes it
// from the database one at a time; a bulk insert hands it out of a block it
// reserved for the whole call.
type counterFunc func(prefix string) (int64, error)

// assignID is setID without the duplicate check: it writes the id the
// idGeneration rule gives, numbering a series or a format with next.
func (c *Ctx) assignID(d *meta.DocType, doc Doc, next counterFunc) error {
	if d.IsSingle {
		doc["id"] = "singleton"
		return nil
	}
	g := d.IDGeneration
	switch {
	case doc.Str("amended_from") != "" && doc.Str("id") != "":
		// amended documents keep "<original>-<n>"
	case g.Series != "":
		series := g.Series
		if doc.Str("id_series") != "" {
			series = doc.Str("id_series")
		}
		id, err := c.nextInSeries(series, doc, next)
		if err != nil {
			return err
		}
		doc["id"] = id
	case g.Field != "":
		v := strings.TrimSpace(doc.Str(g.Field))
		if v == "" {
			return cerr.Mandatory("{0} is required to identify the document", c.FieldLabel(d, d.Field(g.Field)))
		}
		doc["id"] = v
	case g.Format != "":
		id, err := c.formatID(g.Format, doc, next)
		if err != nil {
			return err
		}
		doc["id"] = id
	case g.Prompt:
		if strings.TrimSpace(doc.Str("id")) == "" {
			return cerr.Mandatory("Provide the document ID")
		}
	default:
		if strings.TrimSpace(doc.Str("id")) == "" {
			doc["id"] = randomID()
		}
	}
	doc["id"] = strings.TrimSpace(doc.Str("id"))
	if doc.Str("id") == "" {
		doc["id"] = randomID()
	}
	return nil
}

// countsIDs reports whether d's ids come from a counter: a series, or a
// format with a {###} run.
func countsIDs(d *meta.DocType) bool {
	return d.IDGeneration.Series != "" || (d.IDGeneration.Format != "" && fmtCounter.MatchString(d.IDGeneration.Format))
}

var fmtCounter = regexp.MustCompile(`\{#+\}`)

// nextInSeries renders a Frappe-style series like "CTR-.YYYY.-.####".
func (c *Ctx) nextInSeries(series string, doc Doc, next counterFunc) (string, error) {
	parts := strings.Split(series, ".")
	now := time.Now()
	var prefix strings.Builder
	digits := 0
	for _, p := range parts {
		switch {
		case p == "":
			continue
		case hashRun.MatchString(p) && strings.Trim(p, "#") == "":
			digits = len(p)
		case p == "YYYY":
			prefix.WriteString(now.Format("2006"))
		case p == "YY":
			prefix.WriteString(now.Format("06"))
		case p == "MM":
			prefix.WriteString(now.Format("01"))
		case p == "DD":
			prefix.WriteString(now.Format("02"))
		case strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}"):
			prefix.WriteString(doc.Str(strings.Trim(p, "{}")))
		default:
			prefix.WriteString(p)
		}
	}
	if digits == 0 {
		digits = 5
	}
	n, err := next(prefix.String())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%0*d", prefix.String(), digits, n), nil
}

func (c *Ctx) nextCounter(key string) (int64, error) { return c.nextCounterN(key, 1) }

// nextCounterN advances a counter by n and returns its new value: the numbers
// current-n+1 … current are the caller's.
func (c *Ctx) nextCounterN(key string, n int64) (int64, error) {
	var cur int64
	err := c.Q().QueryRow(c.Ctx, `INSERT INTO ddcore_series (prefix, current) VALUES ($1, $2)
		ON CONFLICT (`+c.seriesKey()+`) DO UPDATE SET current = ddcore_series.current + EXCLUDED.current RETURNING current`, key, n).Scan(&cur)
	return cur, err
}

// seriesKey is what a counter is addressed by: its prefix, and on a site with
// tenancy the tenant counting — each one numbers its own documents from 1.
func (c *Ctx) seriesKey() string {
	if c.Tenancy() {
		return "tenant, prefix"
	}
	return "prefix"
}

var fmtField = regexp.MustCompile(`\{([a-zA-Z_#]+)\}`)

// formatID renders "{imovel}-{YYYY}-{###}".
func (c *Ctx) formatID(format string, doc Doc, next counterFunc) (string, error) {
	now := time.Now()
	counter := 0
	out := fmtField.ReplaceAllStringFunc(format, func(m string) string {
		k := strings.Trim(m, "{}")
		switch {
		case k == "YYYY":
			return now.Format("2006")
		case k == "YY":
			return now.Format("06")
		case k == "MM":
			return now.Format("01")
		case k == "DD":
			return now.Format("02")
		case strings.Trim(k, "#") == "":
			counter = len(k)
			return "\x00"
		}
		return doc.Str(k)
	})
	if counter > 0 {
		prefix := strings.ReplaceAll(out, "\x00", "")
		n, err := next(prefix)
		if err != nil {
			return "", err
		}
		out = strings.ReplaceAll(out, "\x00", fmt.Sprintf("%0*d", counter, n))
	}
	return out, nil
}

// SeriesOptions returns the series prefixes a doctype allows.
func SeriesOptions(d *meta.DocType) []string {
	if f := d.Field("id_series"); f != nil {
		return f.SelectValues()
	}
	if d.IDGeneration.Series != "" {
		return []string{d.IDGeneration.Series}
	}
	return nil
}
