package engine

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The core/app compatibility contract (PRD-07). An app declares the range of
// ddcore releases it was written against — `ddcore: ">=0.14.0 <1.0.0"` in
// defineApp — and a binary outside that range refuses to load it, instead of
// failing later on a hook that changed shape or a method that no longer exists.
//
// The range grammar is deliberately small: whitespace-separated constraints
// that must all hold, each one `>=`, `>`, `<=`, `<`, `=` or a bare version, or
// `^X.Y.Z` / `~X.Y.Z` with npm's meaning. Anything else is a load error: a range
// that silently matched everything would be worse than no range at all.

// semver is a release number; pre-release and build metadata are not part of
// the contract, so they are not represented.
type semver [3]int

func (v semver) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

func (v semver) cmp(o semver) int {
	for i := range v {
		if v[i] != o[i] {
			if v[i] < o[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

var versionRe = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?$`)

// parseVersion reads `1`, `1.2`, `1.2.3`, with or without a leading `v`. parts
// is how many were written: `^` and `~` bound what the author left out, so
// `~1` cannot be told from `~1.0` once the zeros are filled in.
func parseVersion(s string) (v semver, parts int, ok bool) {
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return semver{}, 0, false
	}
	for i := 0; i < 3; i++ {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return semver{}, 0, false
		}
		v[i] = n
		parts = i + 1
	}
	return v, parts, true
}

var coreVersionRe = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)(?:-.*)?$`)

// parseCoreVersion reads the version the binary was built with. A release tag
// (`v0.14.0`) and a `git describe` build on top of one (`v0.14.0-3-gabc-dirty`)
// both count as that release; `dev`, `latest` or a bare hash are not releases,
// and ok is false.
func parseCoreVersion(s string) (semver, bool) {
	m := coreVersionRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return semver{}, false
	}
	v, _, ok := parseVersion(m[1])
	return v, ok
}

// IsRelease reports whether s names a release at all. `v0.14.0` and the
// `git describe` build `v0.14.0-3-gabc123` do; `dev`, `latest` and a bare hash
// do not.
func IsRelease(s string) bool {
	_, ok := parseCoreVersion(s)
	return ok
}

// Newer reports whether release b is newer than release a, by the same reading
// of a version that the compatibility contract uses: `v0.14.0-3-gabc123` is
// release 0.14.0. ok is false when either side is not a release — a `dev` or
// `latest` build — and no comparison is meaningful.
func Newer(a, b string) (newer bool, ok bool) {
	av, aok := parseCoreVersion(a)
	bv, bok := parseCoreVersion(b)
	if !aok || !bok {
		return false, false
	}
	return bv.cmp(av) > 0, true
}

type constraint struct {
	op string // >=, >, <=, <, =
	v  semver
}

// versionRange is a conjunction of constraints.
type versionRange []constraint

func (r versionRange) allows(v semver) bool {
	for _, c := range r {
		d := v.cmp(c.v)
		ok := false
		switch c.op {
		case ">=":
			ok = d >= 0
		case ">":
			ok = d > 0
		case "<=":
			ok = d <= 0
		case "<":
			ok = d < 0
		case "=":
			ok = d == 0
		}
		if !ok {
			return false
		}
	}
	return true
}

func parseRange(s string) (versionRange, error) {
	parts := strings.Fields(s)
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty range")
	}
	var r versionRange
	for _, p := range parts {
		op := ""
		for _, o := range []string{">=", "<=", ">", "<", "=", "^", "~"} {
			if strings.HasPrefix(p, o) {
				op, p = o, strings.TrimPrefix(p, o)
				break
			}
		}
		v, parts, ok := parseVersion(p)
		if !ok {
			return nil, fmt.Errorf("%q is not a version", p)
		}
		switch op {
		case "":
			r = append(r, constraint{"=", v})
		case "^":
			// npm: the leftmost non-zero part is fixed, and a part nobody wrote
			// is a range rather than a zero — `^0` is every 0.x, `^0.0` every
			// 0.0.x, while the spelt-out `^0.0.0` is that patch alone.
			var upper semver
			switch {
			case v[0] > 0:
				upper = semver{v[0] + 1, 0, 0}
			case v[1] > 0:
				upper = semver{0, v[1] + 1, 0}
			case v[2] > 0 || parts == 3:
				upper = semver{0, 0, v[2] + 1}
			case parts == 2:
				upper = semver{0, 1, 0}
			default:
				upper = semver{1, 0, 0}
			}
			r = append(r, constraint{">=", v}, constraint{"<", upper})
		case "~":
			// npm: with a minor written, the minor is fixed; without one, `~1`
			// bounds the major the way `^1` does.
			upper := semver{v[0], v[1] + 1, 0}
			if parts == 1 {
				upper = semver{v[0] + 1, 0, 0}
			}
			r = append(r, constraint{">=", v}, constraint{"<", upper})
		default:
			r = append(r, constraint{op, v})
		}
	}
	return r, nil
}

// compatError is checkCoreCompat's refusal. outside says a range excludes this
// binary, which another release of ddcore fixes; a typo in a range is not that.
type compatError struct {
	msg     string
	outside bool
}

func (e *compatError) Error() string { return e.msg }

// checkCoreCompat refuses a load where the site (ddcore.json `ddcore`) or an
// app declares a ddcore range this binary is outside of, or a range or version
// that does not parse. Every problem is named at once, so an upgrade shows the
// whole list.
//
// A binary that is not a release (`dev`, `latest`) cannot be compared: ranges
// are still parsed, so a typo fails on a dev checkout too, but not enforced,
// and skipped reports that.
func checkCoreCompat(snap *Snapshot, site, core string) (skipped bool, err error) {
	cv, release := parseCoreVersion(core)
	var problems []string
	outside := false
	if site != "" {
		if r, perr := parseRange(site); perr != nil {
			problems = append(problems, fmt.Sprintf("ddcore.json declares an invalid ddcore range %q: %v", site, perr))
		} else if !release {
			skipped = true
		} else if !r.allows(cv) {
			problems = append(problems, fmt.Sprintf("site requires ddcore %s (ddcore.json), but this binary is %s", site, cv))
			outside = true
		}
	}
	names := make([]string, 0, len(snap.Apps))
	for n := range snap.Apps {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		am := snap.Apps[n]
		if am == nil {
			continue
		}
		if am.Version != "" {
			if _, _, ok := parseVersion(am.Version); !ok {
				problems = append(problems, fmt.Sprintf("app %s declares version %q, which is not a version (1, 1.2 or 1.2.3)", n, am.Version))
			}
		}
		if am.Ddcore == "" {
			continue
		}
		r, perr := parseRange(am.Ddcore)
		if perr != nil {
			problems = append(problems, fmt.Sprintf("app %s declares an invalid ddcore range %q: %v", n, am.Ddcore, perr))
			continue
		}
		if !release {
			skipped = true
			continue
		}
		if !r.allows(cv) {
			problems = append(problems, fmt.Sprintf("app %s requires ddcore %s, but this binary is %s", n, am.Ddcore, cv))
			outside = true
		}
	}
	if len(problems) > 0 {
		return skipped, &compatError{msg: "incompatible apps: " + strings.Join(problems, "; "), outside: outside}
	}
	return skipped, nil
}

// idKeyRelease is the release that renamed the document key from `name` to
// `id`. An app written before it and still claiming to run on it probably
// says `name` somewhere the compiler cannot see — a filter, a raw SQL patch —
// and would fail at the first query instead of at load.
var idKeyRelease = semver{0, 17, 0}

// predatesIDKey names the apps whose declared range reaches below 0.17.0, in
// order. It only warns: a range like `>=0.14.0 <1.0.0` may belong to an app
// that has already been updated and simply never narrowed its floor. A binary
// older than 0.17.0, or not a release at all, warns about nothing: the build
// between the change and its tag still reports the previous version.
func predatesIDKey(snap *Snapshot, core string) []string {
	if cv, ok := parseCoreVersion(core); !ok || cv.cmp(idKeyRelease) < 0 {
		return nil
	}
	var out []string
	for n, am := range snap.Apps {
		if am == nil || am.Ddcore == "" {
			continue
		}
		r, err := parseRange(am.Ddcore)
		if err != nil {
			continue
		}
		if r.lowerBound().cmp(idKeyRelease) < 0 {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// lowerBound is the least version the range could allow: the tightest of its
// `>=`, `>` and `=` constraints, or 0.0.0 when it has none. A `>` bound counts
// as its own version, which is close enough for a warning.
func (r versionRange) lowerBound() semver {
	var lo semver
	for _, c := range r {
		if (c.op == ">=" || c.op == ">" || c.op == "=") && c.v.cmp(lo) > 0 {
			lo = c.v
		}
	}
	return lo
}

// AppRange is the `ddcore` range `ddcore init` writes into a new site's
// ddcore.json, and `ddcore new-app` into an app when the site has none, for
// work started on this binary: from its minor release up to, not including, the next one.
// ok is false for a binary that is not a release, including the unstamped
// default 0.1.0, whose number says nothing about the API an app is written to.
func AppRange(core string) (string, bool) {
	v, ok := parseCoreVersion(core)
	if !ok || strings.TrimSpace(core) == "0.1.0" {
		return "", false
	}
	return fmt.Sprintf(">=%d.%d.0 <%d.%d.0", v[0], v[1], v[0], v[1]+1), true
}

// ImageTag is the tag of the official image a new site's Dockerfile starts
// from: this binary's minor series (`0.21` for `v0.21.0-3-gabc`), which the
// release workflow moves to each patch. It stays inside the range AppRange
// writes, so a deploy takes the series' fixes and never its next minor, which
// may break. ok is false for a binary that is not a release, including the
// unstamped default 0.1.0.
func ImageTag(core string) (string, bool) {
	v, ok := parseCoreVersion(core)
	if !ok || strings.TrimSpace(core) == "0.1.0" {
		return "", false
	}
	return fmt.Sprintf("%d.%d", v[0], v[1]), true
}
