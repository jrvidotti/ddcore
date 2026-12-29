package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A running process reads the site's range again on each load, and keeps a
// refused reload for the desks that connect after it (#209).
func TestReloadReadsTheSiteRangeAgain(t *testing.T) {
	e := setup(t)
	defer func(v string) { Version = v }(Version)
	Version = "v0.35.6"
	file := filepath.Join(t.TempDir(), "ddcore.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e.Cfg.DDCoreFile = file

	write(`{"ddcore": ">=0.35.6 <0.36.0"}`)
	if err := e.Load(); err != nil {
		t.Fatalf("in range: %v", err)
	}
	before := e.Current()

	write(`{"ddcore": ">=0.35.7 <0.36.0"}`)
	err := e.Load()
	if err == nil || !strings.Contains(err.Error(), "site requires ddcore >=0.35.7 <0.36.0 (ddcore.json), but this binary is 0.35.6") {
		t.Fatalf("a raised range must refuse the reload: %v", err)
	}
	if e.Current() != before {
		t.Fatal("a refused reload must keep the state that loaded")
	}
	e.ReloadFailed(err)
	if re := e.ReloadError(); re == nil || !re.Version || re.Error != err.Error() {
		t.Fatalf("reload error = %+v", re)
	}

	// a file caught half written is refused too, and is no version problem
	write(`{"ddcore": `)
	err = e.Load()
	if err == nil || !strings.Contains(err.Error(), "ddcore.json") {
		t.Fatalf("broken file: %v", err)
	}
	e.ReloadFailed(err)
	if re := e.ReloadError(); re == nil || re.Version {
		t.Fatalf("reload error = %+v", re)
	}

	write(`{}`)
	if err := e.Load(); err != nil {
		t.Fatalf("no range: %v", err)
	}
	if re := e.ReloadError(); re != nil {
		t.Fatalf("a reload that succeeds forgets the refusal: %+v", re)
	}
}
