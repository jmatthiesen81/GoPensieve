package config

import (
	"strings"
	"testing"
)

// envMap returns a getenv with a valid PRIVACY_URL unless the map sets one.
func envMap(m map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := m[k]; ok {
			return v
		}
		if k == "PRIVACY_URL" {
			return "https://ideas.netinventors.test/privacy"
		}
		return ""
	}
}

func TestDefaults(t *testing.T) {
	c, err := load(envMap(nil))
	if err != nil {
		t.Fatalf("defaults must be valid: %v", err)
	}
	if c.RegistrationMode != RegistrationDisabled || c.MFARequired != MFAAdmins || c.DefaultLocale != "en" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.DBPath != "/data/database.sqlite" || c.GitPath != "/data/workspaces" {
		t.Fatalf("paths not derived from DATA_DIR: %s %s", c.DBPath, c.GitPath)
	}
}

func TestPublicModeRequiresMailAndMFA(t *testing.T) {
	_, err := load(envMap(map[string]string{"REGISTRATION_MODE": "public", "MFA_REQUIRED": "none"}))
	if err == nil {
		t.Fatal("public mode without SMTP and MFA must be rejected")
	}
	for _, want := range []string{"mail configuration", "MFA_REQUIRED"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	_, err = load(envMap(map[string]string{
		"REGISTRATION_MODE": "public", "SMTP_HOST": "mail.example.org", "SMTP_FROM": "noreply@example.org",
		"APP_BASE_URL": "https://ideas.example.org", "IMPRINT_URL": "https://ideas.netinventors.test/imprint",
	}))
	if err != nil {
		t.Fatalf("valid public config rejected: %v", err)
	}
}

func TestRejectsInvalidValues(t *testing.T) {
	cases := map[string]map[string]string{
		"locale":    {"APP_DEFAULT_LOCALE": "fr"},
		"http":      {"APP_BASE_URL": "http://ideas.example.org"},
		"relative":  {"APP_BASE_URL": "/ideas"},
		"mode":      {"REGISTRATION_MODE": "open"},
		"mfa":       {"MFA_REQUIRED": "sometimes"},
		"int":       {"SMTP_PORT": "abc"},
		"bool":      {"WORKSPACE_CREATION_ENABLED": "maybe"},
		"remote":    {"GIT_REMOTE_ENABLED": "true"},
		"log level": {"LOG_LEVEL": "loud"},
		"file>set":  {"MAX_FILE_BYTES": "6000000", "MAX_CHANGESET_BYTES": "5000000"},
		"zero":      {"MAX_PARALLEL_WRITES": "0"},
		"negative":  {"IMPORT_MAX_BYTES": "-1"},
		"public without rate limit": {"REGISTRATION_MODE": "public", "SMTP_HOST": "mail.netinventors.test", "SMTP_FROM": "a@netinventors.test",
			"IMPRINT_URL": "https://netinventors.test/imprint", "RATE_LIMIT_WRITES_PER_MINUTE": "0"},
	}
	for name, env := range cases {
		if _, err := load(envMap(env)); err == nil {
			t.Errorf("%s: invalid value accepted", name)
		}
	}
}

func TestLegalLinks(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"missing privacy":     {"PRIVACY_URL": ""},
		"relative privacy":    {"PRIVACY_URL": "/privacy"},
		"http privacy":        {"PRIVACY_URL": "http://ideas.netinventors.test/privacy"},
		"placeholder":         {"PRIVACY_URL": "https://www.example.org/privacy"},
		"public w/o imprint":  {"REGISTRATION_MODE": "public", "SMTP_HOST": "m.test", "SMTP_FROM": "a@b.test"},
		"bad imprint":         {"IMPRINT_URL": "javascript:alert(1)"},
		"bad trusted proxies": {"TRUSTED_PROXIES": "10.0.0.0/33"},
	} {
		if _, err := load(envMap(env)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	c, err := load(envMap(map[string]string{"PRIVACY_URL": "http://localhost:9000/privacy", "TRUSTED_PROXIES": "172.16.0.0/12, 10.1.2.3"}))
	if err != nil || len(c.TrustedProxies) != 2 || c.TrustedProxies[1].String() != "10.1.2.3/32" {
		t.Fatalf("got %+v %v", c, err)
	}
}
