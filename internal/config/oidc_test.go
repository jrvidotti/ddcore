package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOIDCFromEnv(t *testing.T) {
	if ps, err := oidcFromEnv(); err != nil || ps != nil {
		t.Fatalf("nothing configured: %v %v", ps, err)
	}

	t.Setenv("DDCORE_OIDC_PROVIDERS", "google, PocketID")
	if _, err := oidcFromEnv(); err == nil || !strings.Contains(err.Error(), "DDCORE_OIDC_GOOGLE_CLIENT_ID") {
		t.Fatalf("google without credentials: %v", err)
	}
	t.Setenv("DDCORE_OIDC_GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("DDCORE_OIDC_GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("DDCORE_OIDC_GOOGLE_ALLOWED_DOMAINS", "Example.com, @corp.example")
	if _, err := oidcFromEnv(); err == nil || !strings.Contains(err.Error(), "DDCORE_OIDC_POCKETID_ISSUER") {
		t.Fatalf("pocketid has no default issuer: %v", err)
	}
	t.Setenv("DDCORE_OIDC_POCKETID_ISSUER", "https://id.example.com/")
	t.Setenv("DDCORE_OIDC_POCKETID_CLIENT_ID", "p-id")
	t.Setenv("DDCORE_OIDC_POCKETID_CLIENT_SECRET", "p-secret")
	t.Setenv("DDCORE_OIDC_POCKETID_SCOPES", "email profile")
	ps, err := oidcFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	g, p := ps[0], ps[1]
	if g.Issuer != GoogleIssuer || g.Label != "Google" || strings.Join(g.AllowedDomains, ",") != "example.com,corp.example" {
		t.Errorf("google: %+v", g)
	}
	if p.ID != "pocketid" || p.Issuer != "https://id.example.com" || p.Label != "PocketID" || strings.Join(p.Scopes, " ") != "openid email profile" {
		t.Errorf("pocketid: %+v", p)
	}

	for k, v := range map[string]string{"DDCORE_OIDC_PROVIDERS": "google,google", "DDCORE_OIDC_POCKETID_ISSUER": "id.example.com"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := oidcFromEnv(); err == nil {
				t.Errorf("%s=%s accepted", k, v)
			}
		})
	}
	t.Run("bad id", func(t *testing.T) {
		t.Setenv("DDCORE_OIDC_PROVIDERS", "../x")
		if _, err := oidcFromEnv(); err == nil {
			t.Error("accepted")
		}
	})
}

func TestLoadValidatesOIDC(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, Name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"auth": {"passwordLogin": false}}`)
	if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "passwordLogin") {
		t.Fatalf("password off with no provider: %v", err)
	}

	write(`{}`)
	t.Setenv("DDCORE_OIDC_PROVIDERS", "google")
	t.Setenv("DDCORE_OIDC_GOOGLE_CLIENT_ID", "g-id")
	t.Setenv("DDCORE_OIDC_GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("DDCORE_URL", "")
	if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "DDCORE_URL") {
		t.Fatalf("provider without a public URL: %v", err)
	}

	t.Setenv("DDCORE_URL", "https://erp.example.com")
	write(`{"auth": {"passwordLogin": false}}`)
	f, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f.Auth.AllowPasswordLogin() || len(f.OIDC) != 1 {
		t.Fatalf("loaded: %+v %+v", f.Auth, f.OIDC)
	}
}

func TestOIDCProvisioningFromEnv(t *testing.T) {
	t.Setenv("DDCORE_OIDC_PROVIDERS", "pocketid,corp")
	for _, id := range []string{"POCKETID", "CORP"} {
		t.Setenv("DDCORE_OIDC_"+id+"_ISSUER", "https://id.example.com")
		t.Setenv("DDCORE_OIDC_"+id+"_CLIENT_ID", "c")
		t.Setenv("DDCORE_OIDC_"+id+"_CLIENT_SECRET", "s")
	}
	t.Setenv("DDCORE_OIDC_POCKETID_API_KEY", "pk")
	ps, err := oidcFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if ps[0].Kind != OIDCKindPocketID || !ps[0].Provisions() || ps[1].Kind != OIDCKindGeneric || ps[1].Provisions() {
		t.Fatalf("kinds: %+v", ps)
	}

	t.Run("api key on a generic provider", func(t *testing.T) {
		t.Setenv("DDCORE_OIDC_CORP_API_KEY", "pk2")
		if _, err := oidcFromEnv(); err == nil || !strings.Contains(err.Error(), "only understood") {
			t.Errorf("accepted: %v", err)
		}
	})
	t.Run("two provisioners", func(t *testing.T) {
		t.Setenv("DDCORE_OIDC_CORP_KIND", "pocketid")
		t.Setenv("DDCORE_OIDC_CORP_API_KEY", "pk2")
		if _, err := oidcFromEnv(); err == nil || !strings.Contains(err.Error(), "only one provider") {
			t.Errorf("accepted: %v", err)
		}
	})
	t.Run("unknown kind", func(t *testing.T) {
		t.Setenv("DDCORE_OIDC_CORP_KIND", "saml")
		if _, err := oidcFromEnv(); err == nil {
			t.Error("accepted")
		}
	})
}

func TestLoadValidatesSSOPolicy(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, Name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DDCORE_URL", "https://erp.example.com")
	t.Setenv("DDCORE_OIDC_PROVIDERS", "pocketid")
	t.Setenv("DDCORE_OIDC_POCKETID_ISSUER", "https://id.example.com")
	t.Setenv("DDCORE_OIDC_POCKETID_CLIENT_ID", "c")
	t.Setenv("DDCORE_OIDC_POCKETID_CLIENT_SECRET", "s")

	for body, want := range map[string]string{
		`{"auth": {"sso": {"google": {"groupRoles": {"a": ["Gestor"]}}}}}`:                     "no provider",
		`{"auth": {"sso": {"pocketid": {"groupRoles": {"a": ["Admin"]}}}}}`:                    "cannot be granted",
		`{"auth": {"sso": {"pocketid": {"groupRoles": {"a": []}}}}}`:                           "maps to no role",
		`{"auth": {"sso": {"pocketid": {"groupRoles": {"a": ["System Manager", ""]}}}}}`:       "role name is empty",
		`{"auth": {"sso": {"pocketid": {"missingGroups": "none"}}}}`:                           "missingGroups",
		`{"auth": {"sso": {"pocketid": {"provision": {"roles": ["System Manager"]}}}}}`:        "cannot be given to everyone",
		`{"auth": {"sso": {"pocketid": {"provision": {"roles": ["admin"]}}}}}`:                 "cannot be given to everyone",
		`{"auth": {"sso": {"pocketid": {"provision": {"userType": "Guest"}}}}}`:                "provision.userType",
		`{"auth": {"sso": {"google": {"provision": {}}}}}`:                                     "no provider",
		`{"tenancy": true, "auth": {"sso": {"pocketid": {"provision": {}}}}}`:                  `set "space": "platform"`,
		`{"tenancy": true, "auth": {"sso": {"pocketid": {"provision": {"space": "tenant"}}}}}`: "carries no tenant",
		`{"auth": {"sso": {"pocketid": {"provision": {"space": "alfa"}}}}}`:                    "carries no tenant",
		`{"auth": {"sso": {"pocketid": {"errorRedirect": "//evil.example"}}}}`:                 "errorRedirect",
		`{"auth": {"sso": {"pocketid": {"errorRedirect": "https://evil.example/x"}}}}`:         "errorRedirect",
		`{"auth": {"sso": {"pocketid": {"errorRedirect": "atleta/entrar"}}}}`:                  "errorRedirect",
		`{"auth": {"sso": {"pocketid": {"errorRedirect": "/\\evil.example"}}}}`:                "errorRedirect",
	} {
		write(body)
		if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}

	// a site with tenancy creates the person in the platform space (#179);
	// without tenancy the platform is the only space, so naming it is fine
	for _, body := range []string{
		`{"tenancy": true, "auth": {"sso": {"pocketid": {"provision": {"space": "platform", "roles": ["Buyer"]}}}}}`,
		`{"auth": {"sso": {"pocketid": {"provision": {"space": "platform"}}}}}`,
		`{"auth": {"sso": {"pocketid": {"provision": {}}}}}`,
	} {
		write(body)
		if f, _, err := Load(dir); err != nil || f.Auth.SSO["pocketid"].Provision == nil {
			t.Errorf("%s: %v", body, err)
		}
	}

	write(`{"auth": {"sso": {"pocketid": {"errorRedirect": "/atleta/entrar?x=1"}}}}`)
	if f, _, err := Load(dir); err != nil || f.Auth.SSO["pocketid"].ErrorRedirect != "/atleta/entrar?x=1" {
		t.Errorf("errorRedirect: %v", err)
	}

	write(`{"auth": {"sso": {"pocketid": {"missingGroups": "empty", "groupRoles": {"erp-sm": ["System Manager"], "erp-vendas": ["Gestor", "Vendas"]}}}}}`)
	f, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f.Auth.SSO["pocketid"].Provision != nil {
		t.Error("provision is off unless declared")
	}
	if (SSOProvision{}).Type() != "Website User" || (SSOProvision{UserType: "System User"}).Type() != "System User" {
		t.Error("provision.userType defaults to Website User")
	}
	if !f.Auth.SSO["pocketid"].MissingGroupsAreNone() || (SSOPolicy{MissingGroups: "keep"}).MissingGroupsAreNone() || (SSOPolicy{}).MissingGroupsAreNone() {
		t.Error("missingGroups: only \"empty\" reads a missing claim as no groups")
	}
	if strings.Join(f.OIDC[0].Scopes, " ") != "openid email profile groups" {
		t.Errorf("the groups scope was not asked for: %v", f.OIDC[0].Scopes)
	}
	pol := f.Auth.SSO["pocketid"]
	if r := pol.RolesFor([]string{"erp-vendas", "x"}); len(r) != 2 || !r["Gestor"] || !r["Vendas"] {
		t.Errorf("RolesFor: %v", r)
	}
	// a group is due only when every one of its roles is held
	if g := pol.GroupsFor(map[string]bool{"Gestor": true, "System Manager": true}); len(g) != 1 || !g["erp-sm"] {
		t.Errorf("GroupsFor: %v", g)
	}
}

func TestLoadValidatesEmailCode(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, Name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for body, want := range map[string]string{
		`{"auth": {"emailCode": {"enabled": true, "ttlMinutes": 61}}}`:                                "ttlMinutes",
		`{"auth": {"emailCode": {"enabled": true, "ttlMinutes": -1}}}`:                                "ttlMinutes",
		`{"auth": {"emailCode": {"enabled": true, "length": 4}}}`:                                     "length",
		`{"auth": {"emailCode": {"enabled": true, "length": 11}}}`:                                    "length",
		`{"auth": {"emailCode": {"enabled": true, "provision": {"roles": ["System Manager"]}}}}`:      "cannot be given to everyone",
		`{"auth": {"emailCode": {"enabled": true, "provision": {"userType": "Guest"}}}}`:              "provision.userType",
		`{"tenancy": true, "auth": {"emailCode": {"enabled": true, "provision": {}}}}`:                `set "space": "platform"`,
		`{"tenancy": true, "auth": {"emailCode": {"enabled": true, "provision": {"space": "alfa"}}}}`: "carries no tenant",
		`{"auth": {"passwordLogin": false, "emailCode": {"enabled": false}}}`:                         "passwordLogin",
	} {
		write(body)
		if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}

	write(`{"auth": {"emailCode": {"enabled": true}}}`)
	f, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ec := f.Auth.EmailCode
	if ec.TTL() != 10*time.Minute || ec.CodeLength() != 6 || ec.MailTemplate() != "core.login_code" || ec.Provision != nil {
		t.Errorf("defaults: %+v", ec)
	}

	// a code by e-mail is a way in for everyone, so password sign-in may be off
	write(`{"tenancy": true, "auth": {"passwordLogin": false, "emailCode": {"enabled": true, "ttlMinutes": 15, "length": 8,
		"template": "zap.login_code", "provision": {"space": "platform", "roles": ["Buyer"]}}}}`)
	if f, _, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	ec = f.Auth.EmailCode
	if ec.TTL() != 15*time.Minute || ec.CodeLength() != 8 || ec.MailTemplate() != "zap.login_code" || ec.Provision.Roles[0] != "Buyer" {
		t.Errorf("read: %+v", ec)
	}
}
