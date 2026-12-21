package engine

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/jrvidotti/ddcore/internal/cerr"
	"github.com/jrvidotti/ddcore/internal/config"
)

// The users' MCP (/api/mcp, #184) reaches a site's documents as the person
// who signed in to it, under the permissions REST gives them. Its credential
// is an API key, as for REST, or an access token issued by one of the site's
// single sign-on providers (config.MCP.Provider): ddcore is the resource
// server and never issues a token itself.

// mcpKey marks a request that came through the users' MCP, with how it was
// signed in to.
type mcpKey struct{}

// WithMCP records that the request under ctx came through the users' MCP,
// signed in to by method (SignInMCP).
func WithMCP(ctx context.Context, method string) context.Context {
	return context.WithValue(ctx, mcpKey{}, method)
}

// MCPSignIn is how a request of the users' MCP was signed in to, or "" for
// a request that did not come through it.
func MCPSignIn(ctx context.Context) string { v, _ := ctx.Value(mcpKey{}).(string); return v }

// MCPResource is the users' MCP's resource identifier on a site served at
// base: its address, with the ?tenant= a connector is pinned to, if any.
func MCPResource(base string, tenant *string) string {
	u := config.ResourceURL(base)
	if tenant != nil {
		u += "?tenant=" + url.QueryEscape(*tenant)
	}
	return u
}

// SignInMCP names a sign-in through the users' MCP: "mcp:api_key", or
// "mcp:sso:<provider>" for a provider's access token.
func SignInMCP(method string) string { return "mcp:" + method }

// MCPBearerUser verifies an access token of the MCP's provider and answers
// the User it signs in: the token must be signed by the provider, issued by
// its issuer, carry the MCP's audience and still be valid, and its subject is
// found the way a single sign-on finds it — the identity a sign-in linked, or
// else the address the provider vouches for, linked here on first use. A
// token never creates an account and never maps groups to roles: those happen
// when the person signs in to the desk. method is the sign-in to record.
func (e *Engine) MCPBearerUser(ctx context.Context, raw, ip string, tenant *string) (user, method string, err error) {
	m := e.Cfg.MCP
	if !m.OAuth() {
		return "", "", cerr.Auth("This server accepts API keys only (Authorization: token key:secret)")
	}
	user, err = e.mcpBearerUser(ctx, m, raw, ip, tenant)
	if err != nil {
		var ce *cerr.Error
		if !errors.As(err, &ce) {
			e.Log.Info("an MCP access token was refused", "provider", m.Provider, "err", err)
			err = cerr.Auth("Invalid access token")
		}
		return "", "", err
	}
	return user, SignInMCP(SignInSSO(m.Provider)), nil
}

func (e *Engine) mcpBearerUser(ctx context.Context, m config.MCP, raw, ip string, tenant *string) (string, error) {
	cl, err := e.oidcClientFor(ctx, m.Provider)
	if err != nil {
		return "", err
	}
	octx := oidcCtx(ctx)
	tok, err := cl.provider.Verifier(&oidc.Config{SkipClientIDCheck: true}).Verify(octx, raw)
	if err != nil {
		return "", err
	}
	// The audience is the site's MCP. A provider that makes the requested
	// resource the audience (RFC 8707) names the address the connector was
	// given, ?tenant= included, so that one is the site's MCP too (#188).
	audiences := []string{m.AudienceFor(e.Cfg.SiteURL)}
	if tenant != nil && m.Audience == "" {
		audiences = append(audiences, MCPResource(e.Cfg.SiteURL, tenant))
	}
	if !slices.ContainsFunc(tok.Audience, func(a string) bool { return slices.Contains(audiences, a) }) {
		return "", fmt.Errorf("the token's audience %v is not this site's MCP (%s)", tok.Audience, audiences[0])
	}
	var claims struct {
		Typ           string `json:"typ"`
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"`
	}
	if err := tok.Claims(&claims); err != nil {
		return "", err
	}
	// Keycloak marks what a token is for: an ID token proves a sign-in to
	// the client it was issued to, and is not a key to this resource.
	if claims.Typ != "" && !strings.EqualFold(claims.Typ, "Bearer") {
		return "", errors.New("not an access token: typ " + claims.Typ)
	}
	// The person is found again on every call, not cached: disabling them,
	// deleting them or unlinking the identity takes effect on the next one.
	// An MCP client calls at a person's pace, and a linked identity costs a
	// few reads.
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	emailOK := email != "" && (claims.EmailVerified == true || claims.EmailVerified == "true")
	domainOK := len(cl.cfg.AllowedDomains) == 0
	if !domainOK {
		_, domain, _ := strings.Cut(email, "@")
		domainOK = slices.Contains(cl.cfg.AllowedDomains, domain)
	}
	if !domainOK {
		return "", errors.New("the address is outside the provider's allowed domains")
	}
	account, err := e.identityAccount(ctx, m.Provider, tok.Subject, email, emailOK)
	if err != nil {
		return "", err
	}
	if account == "" {
		return "", cerr.Auth("No account on this site for this sign-in")
	}
	space, err := e.LandingSpace(ctx, account)
	if err != nil {
		return "", err
	}
	if space, err = e.signInSpace(ctx, account, space); err != nil {
		return "", err
	}
	var user string
	if err := e.Run(WithTenant(ctx, space), "Admin", func(c *Ctx) error {
		var linked bool
		var err error
		if user, linked, err = e.resolveIdentity(c, m.Provider, tok.Subject, account, emailOK); err != nil {
			return err
		}
		if !linked {
			return e.recordIdentityLink(c, m.Provider, tok.Subject, user, email, ip, map[string]any{"via": "mcp"})
		}
		return nil
	}); err != nil {
		var oe *OIDCError
		if errors.As(err, &oe) && (oe.Code == OIDCErrDisabled || oe.Code == OIDCErrNoAccount || oe.Code == OIDCErrUnverified) {
			return "", cerr.Auth("No account on this site for this sign-in")
		}
		return "", err
	}
	return user, nil
}
