package engine

import (
	"errors"

	"github.com/jrvidotti/ddcore/internal/config"
)

// ReloadError is a hot reload that was refused, as the desk shows it: the site
// goes on with the last apps that loaded until one succeeds.
type ReloadError struct {
	Error string `json:"error"`
	// Version says the binary is outside a declared ddcore range, so saving
	// the apps again does not help: another binary has to be started.
	Version bool `json:"version"`
}

// ReloadFailed records why a hot reload was refused and tells the open desks.
// The next Load that succeeds forgets it.
func (e *Engine) ReloadFailed(err error) {
	var ce *compatError
	re := &ReloadError{Error: err.Error(), Version: errors.As(err, &ce) && ce.outside}
	e.reloadErr.Store(re)
	e.Events.Publish(Event{Name: "reload_error", SiteWide: true, Payload: re})
}

// ReloadError is the refusal still standing, or nil: what a desk opened after
// it, or reconnecting to a restarted server, has to know.
func (e *Engine) ReloadError() *ReloadError { return e.reloadErr.Load() }

// siteRange is the site's ddcore range as of this load.
func (e *Engine) siteRange() (string, error) {
	if e.Cfg.DDCoreFile == "" {
		return e.Cfg.DDCore, nil
	}
	return config.ReadRange(e.Cfg.DDCoreFile)
}
