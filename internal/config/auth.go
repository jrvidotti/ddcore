package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// AuthPolicy is the site's access policy: how long a session lasts, how many
// guesses a login gets, how long a recovery link stays good.
//
// It lives in ddcore.json and not in the environment because it is a decision
// the site makes once and keeps everywhere — staging should lock an account
// out exactly like production does, or the rehearsal is not a rehearsal.
// Secrets and per-deployment addresses go the other way, into .env.
type AuthPolicy struct {
	SessionDays       int `json:"sessionDays"`
	APIKeyDays        int `json:"apiKeyDays"` // 0 = an API key never expires
	MinPasswordLength int `json:"minPasswordLength"`
	MaxLoginAttempts  int `json:"maxLoginAttempts"`
	LockoutMinutes    int `json:"lockoutMinutes"`
	ResetMinutes      int `json:"resetMinutes"`
	InviteHours       int `json:"inviteHours"`
	// SecureCookie forces the Secure flag on the session cookie. Nil means
	// "decide per request" — on when the request arrived over TLS or the site
	// URL is https — because a hardcoded true breaks `ddcore dev` over http
	// and a hardcoded false is a production mistake nobody notices.
	SecureCookie *bool `json:"secureCookie"`
	// SelfServiceAPIKeys lets a user mint and revoke their own API keys. Nil
	// means allowed.
	SelfServiceAPIKeys *bool `json:"selfServiceApiKeys"`
	// PasswordLogin lets people sign in with a password. Nil means allowed.
	// Turning it off leaves single sign-on as the only way in for everyone
	// except Admin, who keeps a password so that an outage at the
	// identity provider is not also an outage of the site's administration.
	PasswordLogin *bool `json:"passwordLogin,omitempty"`
	// SSO is per-provider policy, keyed by the provider id in
	// DDCORE_OIDC_PROVIDERS. The providers themselves are configured in the
	// environment; what their groups mean on this site is decided here.
	SSO map[string]SSOPolicy `json:"sso,omitempty"`
	// EmailCode is sign-in with a one-time code mailed to the address
	// (#180): it signs in the person, like a password or single sign-on.
	EmailCode EmailCodePolicy `json:"emailCode,omitempty"`
}

// EmailCodePolicy is sign-in with a one-time code sent by e-mail.
type EmailCodePolicy struct {
	Enabled bool `json:"enabled,omitempty"`
	// TTLMinutes is how long a code is good for; 0 means 10.
	TTLMinutes int `json:"ttlMinutes,omitempty"`
	// Length is the number of digits; 0 means 6.
	Length int `json:"length,omitempty"`
	// Template names the mail template the code is sent with; empty means
	// core.login_code. An app's own must be sensitive: it mails a credential.
	Template string `json:"template,omitempty"`
	// Provision, when set, creates the account when a code comes back for
	// an address nobody on the site has.
	Provision *SSOProvision `json:"provision,omitempty"`
}

// Defaults and bounds of a sign-in code.
const (
	EmailCodeTemplate = "core.login_code"
	// A code is tried at most this many times before it is spent.
	EmailCodeTries = 5
)

// TTL is how long a code is good for.
func (p EmailCodePolicy) TTL() time.Duration {
	if p.TTLMinutes == 0 {
		return 10 * time.Minute
	}
	return time.Duration(p.TTLMinutes) * time.Minute
}

// CodeLength is the number of digits a code has.
func (p EmailCodePolicy) CodeLength() int {
	if p.Length == 0 {
		return 6
	}
	return p.Length
}

// MailTemplate is the template a code is mailed with.
func (p EmailCodePolicy) MailTemplate() string {
	if p.Template == "" {
		return EmailCodeTemplate
	}
	return p.Template
}

// SSOPolicy says what a provider's groups mean on this site.
type SSOPolicy struct {
	// GroupsClaim names the claim holding the groups; empty means "groups".
	GroupsClaim string `json:"groupsClaim,omitempty"`
	// GroupRoles maps a group to the roles it grants. The roles named here
	// are *managed*: a sign-in sets them from the groups, a save of the User
	// pushes them back as groups. Every other role is left alone.
	GroupRoles map[string][]string `json:"groupRoles,omitempty"`
	// MissingGroups says what a sign-in without the groups claim means:
	// "keep" (the default) leaves the mapped roles as they were, "empty" reads
	// it as being in no group and takes every mapped role away. The second is
	// for a provider that leaves an empty claim out of the token (#166).
	MissingGroups string `json:"missingGroups,omitempty"`
	// Provision, when set, creates the User on a first sign-in that finds no
	// account, instead of refusing it with no_account (#168). Only for an
	// address the provider vouches for.
	Provision *SSOProvision `json:"provision,omitempty"`
	// ErrorRedirect is the page a failed sign-in lands on when the page that
	// started it is not known (the state expired or never existed), with
	// ?sso_error=<code> appended. A path on this site; empty means /login
	// (#171).
	ErrorRedirect string `json:"errorRedirect,omitempty"`
}

// SSOProvision is what a User created on a first sign-in is made of.
type SSOProvision struct {
	// UserType is "Website User" (the default) or "System User".
	UserType string `json:"userType,omitempty"`
	// Roles are given to the new User. Never Admin, Guest, All or System
	// Manager: anyone the provider knows could otherwise make themselves one.
	Roles []string `json:"roles,omitempty"`
	// Space is where the User is created: "platform", the only value. A
	// sign-in carries no tenant, so on a site with tenancy the person is
	// created in the platform space and tenants add their own rows later
	// (#179); the site must say so. Without tenancy it may be left out.
	Space string `json:"space,omitempty"`
}

// SpacePlatform is the one space a sign-in may create a person in.
const SpacePlatform = "platform"

// Type is the user type a provisioned User gets.
func (p SSOProvision) Type() string {
	if p.UserType == "" {
		return "Website User"
	}
	return p.UserType
}

// What a missing groups claim means.
const (
	MissingGroupsKeep  = "keep"
	MissingGroupsEmpty = "empty"
)

// MissingGroupsAreNone reports whether a sign-in without the groups claim is
// read as a sign-in with no groups.
func (p SSOPolicy) MissingGroupsAreNone() bool { return p.MissingGroups == MissingGroupsEmpty }

// Claim is the claim the groups are read from.
func (p SSOPolicy) Claim() string {
	if p.GroupsClaim == "" {
		return "groups"
	}
	return p.GroupsClaim
}

// ManagedRoles is every role some group maps to.
func (p SSOPolicy) ManagedRoles() map[string]bool {
	out := map[string]bool{}
	for _, roles := range p.GroupRoles {
		for _, r := range roles {
			out[r] = true
		}
	}
	return out
}

// RolesFor is the set of managed roles the given groups grant.
func (p SSOPolicy) RolesFor(groups []string) map[string]bool {
	out := map[string]bool{}
	for _, g := range groups {
		for _, r := range p.GroupRoles[g] {
			out[r] = true
		}
	}
	return out
}

// GroupsFor is the set of mapped groups a User holding these roles belongs
// in: a group whose roles the User has every one of.
func (p SSOPolicy) GroupsFor(roles map[string]bool) map[string]bool {
	out := map[string]bool{}
	for g, rs := range p.GroupRoles {
		all := len(rs) > 0
		for _, r := range rs {
			all = all && roles[r]
		}
		if all {
			out[g] = true
		}
	}
	return out
}

// DefaultAuth is the policy a site gets when it says nothing.
func DefaultAuth() AuthPolicy {
	return AuthPolicy{
		SessionDays: 30, APIKeyDays: 0, MinPasswordLength: 8,
		MaxLoginAttempts: 5, LockoutMinutes: 15, ResetMinutes: 60, InviteHours: 72,
	}
}

func (a AuthPolicy) SessionTTL() time.Duration { return time.Duration(a.SessionDays) * 24 * time.Hour }
func (a AuthPolicy) LockoutWindow() time.Duration {
	return time.Duration(a.LockoutMinutes) * time.Minute
}
func (a AuthPolicy) ResetTTL() time.Duration  { return time.Duration(a.ResetMinutes) * time.Minute }
func (a AuthPolicy) InviteTTL() time.Duration { return time.Duration(a.InviteHours) * time.Hour }

// APIKeyTTL is zero when keys do not expire.
func (a AuthPolicy) APIKeyTTL() time.Duration {
	return time.Duration(a.APIKeyDays) * 24 * time.Hour
}

func (a AuthPolicy) AllowSelfServiceAPIKeys() bool {
	return a.SelfServiceAPIKeys == nil || *a.SelfServiceAPIKeys
}

func (a AuthPolicy) AllowPasswordLogin() bool {
	return a.PasswordLogin == nil || *a.PasswordLogin
}

func (a AuthPolicy) validate() error {
	for _, c := range []struct {
		name string
		v    int
	}{
		{"sessionDays", a.SessionDays},
		{"maxLoginAttempts", a.MaxLoginAttempts},
		{"lockoutMinutes", a.LockoutMinutes},
		{"resetMinutes", a.ResetMinutes},
		{"inviteHours", a.InviteHours},
	} {
		if c.v <= 0 {
			return fmt.Errorf("auth.%s must be greater than zero", c.name)
		}
	}
	if a.APIKeyDays < 0 {
		return fmt.Errorf("auth.apiKeyDays must be zero (never expires) or greater")
	}
	// Below 6 the minimum stops being a policy and starts being a formality;
	// above 128 Argon2 is being asked to hash a document.
	if a.MinPasswordLength < 6 || a.MinPasswordLength > 128 {
		return fmt.Errorf("auth.minPasswordLength must be between 6 and 128")
	}
	if ec := a.EmailCode; ec.TTLMinutes != 0 || ec.Length != 0 {
		// Past an hour a code stops being one-time in any sense that matters;
		// below six digits five guesses a code are too good a bet.
		if ec.TTLMinutes < 0 || ec.TTLMinutes > 60 {
			return fmt.Errorf("auth.emailCode.ttlMinutes must be between 1 and 60")
		}
		if ec.Length != 0 && (ec.Length < 6 || ec.Length > 10) {
			return fmt.Errorf("auth.emailCode.length must be between 6 and 10")
		}
	}
	if err := a.EmailCode.Provision.validate("auth.emailCode.provision"); err != nil {
		return err
	}
	for id, pol := range a.SSO {
		if pol.ErrorRedirect != "" && !sitePath(pol.ErrorRedirect) {
			return fmt.Errorf("auth.sso.%s.errorRedirect: %q is not a path on this site (it must start with a single /)", id, pol.ErrorRedirect)
		}
		switch pol.MissingGroups {
		case "", MissingGroupsKeep, MissingGroupsEmpty:
		default:
			return fmt.Errorf("auth.sso.%s.missingGroups: %q is not %q or %q", id, pol.MissingGroups, MissingGroupsKeep, MissingGroupsEmpty)
		}
		if err := pol.Provision.validate("auth.sso." + id + ".provision"); err != nil {
			return err
		}
		for g, roles := range pol.GroupRoles {
			if strings.TrimSpace(g) == "" {
				return fmt.Errorf("auth.sso.%s.groupRoles: a group name is empty", id)
			}
			if len(roles) == 0 {
				return fmt.Errorf("auth.sso.%s.groupRoles.%s: maps to no role", id, g)
			}
			for _, r := range roles {
				switch strings.ToLower(strings.TrimSpace(r)) {
				case "":
					return fmt.Errorf("auth.sso.%s.groupRoles.%s: a role name is empty", id, g)
				case "admin", "guest", "all":
					// Admin is an account, not a role to hand out; Guest and
					// All are held by everyone already.
					return fmt.Errorf("auth.sso.%s.groupRoles.%s: %q cannot be granted by a group", id, g, r)
				}
			}
		}
	}
	return nil
}

// validate checks a provisioning policy on its own; where it may create the
// person is checked with the rest of the file (validateTenancy).
func (pv *SSOProvision) validate(prefix string) error {
	if pv == nil {
		return nil
	}
	switch pv.UserType {
	case "", "Website User", "System User":
	default:
		return fmt.Errorf("%s.userType: %q is not \"Website User\" or \"System User\"", prefix, pv.UserType)
	}
	for _, r := range pv.Roles {
		switch strings.ToLower(strings.TrimSpace(r)) {
		case "":
			return fmt.Errorf("%s.roles: a role name is empty", prefix)
		case "admin", "guest", "all", "system manager":
			// whoever can sign in would get it
			return fmt.Errorf("%s.roles: %q cannot be given to everyone who signs in", prefix, r)
		}
	}
	return nil
}

// validateSpace checks where a provisioning policy creates the person. A
// sign-in carries no tenant: on a site with tenancy the only place is the
// platform space, and the policy must name it, so nobody reads the setting
// as "in the tenant the person picks".
func (pv *SSOProvision) validateSpace(prefix string, tenancy bool) error {
	if pv == nil {
		return nil
	}
	switch {
	case pv.Space != "" && pv.Space != SpacePlatform:
		return fmt.Errorf("%s.space: %q is not %q (a sign-in carries no tenant to create the person in)", prefix, pv.Space, SpacePlatform)
	case tenancy && pv.Space == "":
		return fmt.Errorf("%s.space: a site with tenancy creates the account in the platform space; set \"space\": %q", prefix, SpacePlatform)
	}
	return nil
}

// sitePath reports whether p is a path on this site: "//host", "/\host" and
// absolute URLs are another site to a browser.
func sitePath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || strings.ContainsAny(p, "\r\n\t") {
		return false
	}
	u, err := url.Parse(p)
	return err == nil && u.Scheme == "" && u.Host == ""
}
