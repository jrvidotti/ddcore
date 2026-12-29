// Package watch polls app directories and triggers reloads (no fsnotify dependency).
package watch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jrvidotti/ddcore/internal/config"
	"github.com/jrvidotti/ddcore/internal/engine"
)

func snapshot(dirs []string) map[string]int64 {
	m := map[string]int64{}
	for _, dir := range dirs {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if n := d.Name(); n == "node_modules" || strings.HasPrefix(n, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".csv") {
				if info, err := d.Info(); err == nil {
					m[p] = info.ModTime().UnixNano() + info.Size()
				}
			}
			return nil
		})
	}
	return m
}

// siteRange is the ddcore range in ddcore.json, or what stops it from being
// read: either changing is a reason to reload. The file's other settings are
// read at startup only, so a change to them is not.
func siteRange(e *engine.Engine) string {
	if e.Cfg.DDCoreFile == "" {
		return ""
	}
	r, err := config.ReadRange(e.Cfg.DDCoreFile)
	if err != nil {
		return err.Error()
	}
	return r
}

// Apps calls onChange whenever a .ts/.csv file in any app changes, or the
// site's ddcore range does.
func Apps(ctx context.Context, e *engine.Engine, onChange func()) {
	var dirs []string
	for _, a := range e.Current().Apps {
		if a.Embedded == nil {
			dirs = append(dirs, a.Dir)
		}
	}
	last, lastRange := snapshot(dirs), siteRange(e)
	t := time.NewTicker(700 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if cur := snapshot(dirs); !same(last, cur) || siteRange(e) != lastRange {
				// debounce: wait for writes to settle
				time.Sleep(150 * time.Millisecond)
				last, lastRange = snapshot(dirs), siteRange(e)
				e.Log.Info("change detected, reloading apps")
				onChange()
			}
		}
	}
}

func same(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
