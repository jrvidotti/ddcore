package api

import (
	"net/http"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/engine"
)

// Sign-in with a one-time code sent by e-mail (#180). Both routes answer for
// Guest under /api/auth/, so they skip the CSRF header check as /api/login
// does; the engine holds the policy.

// emailCodeRequest mails a code. It answers the same for every address —
// one with an account, one without, a disabled one — so it cannot be asked
// who has an account. It is throttled like forgot-password: it sends mail.
func (s *Server) emailCodeRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Redirect string `json:"redirect"`
	}
	if err := readJSON(r, &body); err != nil {
		s.writeErr(w, r, err)
		return
	}
	pol := s.E.Cfg.Auth.EmailCode
	if !pol.Enabled {
		s.writeErr(w, r, cerr.NotFound("Sign-in with a code by e-mail is not enabled"))
		return
	}
	if err := s.authThrottle(r, "emailcode", body.Email); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.authRecord(r, "emailcode", body.Email, false)
	req, err := s.E.RequestEmailCode(r.Context(), body.Email, body.Redirect, clientIP(r))
	switch {
	case err != nil && cerr.From(err).Status < 500:
		// a malformed address: says nothing about who has an account
		s.writeErr(w, r, err)
		return
	case err != nil:
		// Still answered as success: a failure here would otherwise be one
		// more way to tell a real address from an imaginary one.
		s.E.Log.Error("could not send a sign-in code", "err", err)
	case req.Code != "":
		s.E.Log.Info("sign-in code (mail is not being delivered)", "email", body.Email, "code", req.Code)
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{"ttlMinutes": int(pol.TTL().Minutes())}})
}

// emailCodeLogin signs in with the code, answered like /api/login.
func (s *Server) emailCodeLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := readJSON(r, &body); err != nil {
		s.writeErr(w, r, err)
		return
	}
	sid, redirect, err := s.E.EmailCodeLogin(r.Context(), body.Email, body.Code, engine.LoginFrom{
		IP: clientIP(r), UserAgent: r.UserAgent(),
	})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.signedIn(w, r, sid, redirect)
}
