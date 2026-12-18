package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestMCPUsersOnByDefaultAndOffInTheFile(t *testing.T) {
	clearMailEnv(t)
	f, _, err := Load(site(t, `{}`))
	if err != nil || !f.MCP.UsersOn() || f.MCP.OAuth() {
		t.Fatalf("default: on=%v oauth=%v %v", f.MCP.UsersOn(), f.MCP.OAuth(), err)
	}
	if f, _, err = Load(site(t, `{"mcp":{"users":false}}`)); err != nil || f.MCP.UsersOn() {
		t.Fatalf("off: %v %v", f.MCP.UsersOn(), err)
	}
}

func mcpProviderEnv(t *testing.T) {
	t.Setenv("DDCORE_URL", "https://gestao.example.com/")
	t.Setenv("DDCORE_OIDC_PROVIDERS", "keycloak")
	t.Setenv("DDCORE_OIDC_KEYCLOAK_ISSUER", "https://kc.example.com/realms/acme")
	t.Setenv("DDCORE_OIDC_KEYCLOAK_CLIENT_ID", "ddcore")
	t.Setenv("DDCORE_OIDC_KEYCLOAK_CLIENT_SECRET", "s")
}

func TestMCPProviderFromEnvironment(t *testing.T) {
	clearMailEnv(t)
	mcpProviderEnv(t)
	t.Setenv("DDCORE_MCP_OIDC_PROVIDER", "Keycloak")
	t.Setenv("DDCORE_MCP_SCOPES", "openid, email")
	f, _, err := Load(site(t, `{}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if f.MCP.Provider != "keycloak" || !reflect.DeepEqual(f.MCP.Scopes, []string{"openid", "email"}) {
		t.Fatalf("mcp = %+v", f.MCP)
	}
	if !reflect.DeepEqual(f.MCP.RequestScopes(), []string{"openid", "email"}) {
		t.Fatalf("scopes %v", f.MCP.RequestScopes())
	}
	// without DDCORE_MCP_SCOPES a client is still told what to ask for (#187)
	if got := (MCP{Provider: "keycloak"}).RequestScopes(); !reflect.DeepEqual(got, DefaultMCPScopes) {
		t.Fatalf("default scopes %v", got)
	}
	if got := f.MCP.AudienceFor(f.PublicURL()); got != "https://gestao.example.com/api/mcp" {
		t.Fatalf("default audience %q", got)
	}
	t.Setenv("DDCORE_MCP_AUDIENCE", "ddcore-mcp")
	if f, _, err = Load(site(t, `{}`)); err != nil || f.MCP.AudienceFor(f.PublicURL()) != "ddcore-mcp" {
		t.Fatalf("audience: %v %v", f.MCP.Audience, err)
	}
}

func TestMCPProviderRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		env  map[string]string
		file string
		want string
	}{
		"unknown provider": {map[string]string{"DDCORE_MCP_OIDC_PROVIDER": "google"}, `{}`, "not one of DDCORE_OIDC_PROVIDERS"},
		"turned off":       {map[string]string{"DDCORE_MCP_OIDC_PROVIDER": "keycloak"}, `{"mcp":{"users":false}}`, "mcp.users is false"},
		"audience alone":   {map[string]string{"DDCORE_MCP_AUDIENCE": "x"}, `{}`, "need DDCORE_MCP_OIDC_PROVIDER"},
	} {
		t.Run(name, func(t *testing.T) {
			clearMailEnv(t)
			mcpProviderEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			if _, _, err := Load(site(t, c.file)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("wanted %q, got %v", c.want, err)
			}
		})
	}
}
