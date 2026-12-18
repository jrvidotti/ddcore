package config

import (
	"fmt"
	"strings"
)

// MCP is the users' MCP server, /api/mcp (#184): the site's users reach their
// own documents from an MCP client, under the permissions REST gives them.
//
// Whether it is on is the site's decision, so it lives in ddcore.json
// (`"mcp": {"users": false}` turns it off). Which provider signs people in
// to it, and the audience its tokens carry, differ between staging and
// production, so they come from the environment only.
type MCP struct {
	// Users turns the users' MCP on or off; nil is on, as REST is.
	Users *bool `json:"users,omitempty"`
	// Provider is DDCORE_MCP_OIDC_PROVIDER: the id of one of the single
	// sign-on providers (DDCORE_OIDC_PROVIDERS) whose access tokens the MCP
	// accepts as `Authorization: Bearer`. Empty accepts API keys only.
	Provider string `json:"-"`
	// Audience is DDCORE_MCP_AUDIENCE: what an access token's `aud` must
	// contain. Empty defaults to the MCP's own address, <url>/api/mcp
	// (see ResourceURL).
	Audience string `json:"-"`
	// Scopes is DDCORE_MCP_SCOPES, published as the protected resource's
	// scopes_supported: what a client asks the provider for. Empty is
	// DefaultMCPScopes (see RequestScopes).
	Scopes []string `json:"-"`
}

// DefaultMCPScopes is what the MCP needs from a token: the `email` and
// `email_verified` that find the person. The audience comes from a default
// client scope on the provider, so nothing else has to be asked for.
var DefaultMCPScopes = []string{"openid", "email"}

// RequestScopes is what a client is told to ask the provider for:
// DDCORE_MCP_SCOPES, or DefaultMCPScopes. Never empty: a client that finds
// no scopes falls back to asking for every scope the provider lists, and
// Keycloak refuses such a request with "Invalid scopes" before anyone can
// sign in (#187).
func (m MCP) RequestScopes() []string {
	if len(m.Scopes) > 0 {
		return m.Scopes
	}
	return DefaultMCPScopes
}

// UsersOn reports whether /api/mcp is served.
func (m MCP) UsersOn() bool { return m.Users == nil || *m.Users }

// OAuth reports whether access tokens of a provider are accepted.
func (m MCP) OAuth() bool { return m.Provider != "" }

// ResourceURL is the users' MCP's address on a site served at base: the
// resource its protected-resource document names.
func ResourceURL(base string) string { return strings.TrimSuffix(base, "/") + "/api/mcp" }

// AudienceFor is the audience an access token must carry on a site served at
// base: DDCORE_MCP_AUDIENCE, or the MCP's own address.
func (m MCP) AudienceFor(base string) string {
	if m.Audience != "" {
		return m.Audience
	}
	return ResourceURL(base)
}

func (m *MCP) fromEnv() {
	m.Provider = strings.ToLower(strings.TrimSpace(env("DDCORE_MCP_OIDC_PROVIDER", "")))
	m.Audience = strings.TrimSpace(env("DDCORE_MCP_AUDIENCE", ""))
	m.Scopes = strings.Fields(strings.ReplaceAll(env("DDCORE_MCP_SCOPES", ""), ",", " "))
}

// validateMCP checks the provider against the list it names, once both are
// known: a typo there would otherwise answer every token with a 401 nobody
// can explain.
func (f *File) validateMCP() error {
	m := f.MCP
	if m.Provider == "" {
		if m.Audience != "" || len(m.Scopes) > 0 {
			return fmt.Errorf("DDCORE_MCP_AUDIENCE and DDCORE_MCP_SCOPES need DDCORE_MCP_OIDC_PROVIDER")
		}
		return nil
	}
	if !m.UsersOn() {
		return fmt.Errorf("DDCORE_MCP_OIDC_PROVIDER is set but mcp.users is false in ddcore.json")
	}
	found := false
	for _, p := range f.OIDC {
		found = found || p.ID == m.Provider
	}
	if !found {
		return fmt.Errorf("DDCORE_MCP_OIDC_PROVIDER: %q is not one of DDCORE_OIDC_PROVIDERS", m.Provider)
	}
	// the protected-resource document names the MCP by its public address,
	// and a client checks it against the one it connected to
	if !f.HasPublicURL() {
		return fmt.Errorf("DDCORE_MCP_OIDC_PROVIDER needs DDCORE_URL: the MCP's address is built from it")
	}
	return nil
}
