// Package config loads and validates the configuration from environment
// variables. Invalid combinations are rejected at startup (docs/en/operations.md).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// RegistrationMode controls self-registration (docs/en/security.md).
type RegistrationMode string

const (
	RegistrationDisabled RegistrationMode = "disabled"
	RegistrationInvite   RegistrationMode = "invite"
	RegistrationPublic   RegistrationMode = "public"
)

// MFARequirement controls who must set up MFA (docs/en/security.md).
type MFARequirement string

const (
	MFANone   MFARequirement = "none"
	MFAAdmins MFARequirement = "admins"
	MFAAll    MFARequirement = "all"
)

// SupportedLocales are the UI languages shipped with release 1.0.
var SupportedLocales = []string{"en", "de"}

// Config is the typed application configuration.
type Config struct {
	BaseURL       *url.URL
	ListenAddr    string
	DataDir       string
	DBPath        string
	GitPath       string
	DefaultLocale string
	LogLevel      slog.Level

	RegistrationMode         RegistrationMode
	MFARequired              MFARequirement
	WorkspaceCreationEnabled bool
	WorkspaceMaxIdeas        int
	WorkspaceMaxStorageBytes int64
	UserMaxTeamWorkspaces    int

	// Limits and quotas (docs/en/operations.md). 0 disables an instance-wide limit.
	MaxFileBytes            int
	MaxChangesetBytes       int
	MaxChangesetFiles       int
	IdeaMaxFiles            int
	InstanceMaxStorageBytes int64
	InstanceMaxUsers        int
	MinFreeDiskBytes        int64
	RateLimitRequestsPerMin int
	RateLimitWritesPerMin   int
	MaxParallelWrites       int
	ImportMaxBytes          int64
	ExportMaxBytes          int64
	ExportMaxJobsPerUser    int
	ExportRetentionHours    int
	DeletionGraceDays       int
	PendingAccountDays      int

	SMTPHost         string
	SMTPPort         int
	SMTPFrom         string
	SMTPUsername     string
	SMTPPasswordFile string
	SMTPPassword     string // read from SMTPPasswordFile, never logged
	SMTPTLS          string // starttls | tls | none (none only for loopback hosts)

	// SecretKeyFile holds the key that encrypts MFA secrets (docs/en/security.md).
	// It is created on first start and must be part of every backup.
	SecretKeyFile string

	// PrivacyURL links to the operator's privacy information; required
	// (docs/en/operations.md). ImprintURL links to the legal notice; required in
	// public mode.
	PrivacyURL string
	ImprintURL string

	// TrustedProxies may set X-Forwarded-For (docs/en/operations.md). Empty: the
	// connection address is the client address.
	TrustedProxies []*net.IPNet

	GitRemoteEnabled bool
}

// SMTPConfigured reports whether mail delivery is configured.
func (c *Config) SMTPConfigured() bool {
	return c.SMTPHost != "" && c.SMTPFrom != ""
}

// Load reads the configuration from the environment and validates it.
func Load() (*Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (*Config, error) {
	env := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	var errs []error
	intVal := func(key string, def int) int {
		raw := env(key, strconv.Itoa(def))
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			errs = append(errs, fmt.Errorf("%s: %q is not a non-negative integer", key, raw))
			return def
		}
		return v
	}
	boolVal := func(key string, def bool) bool {
		raw := env(key, strconv.FormatBool(def))
		v, err := strconv.ParseBool(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %q is not a boolean", key, raw))
			return def
		}
		return v
	}

	c := &Config{
		ListenAddr:       env("APP_LISTEN_ADDR", "0.0.0.0:8080"),
		DataDir:          env("DATA_DIR", "/data"),
		DefaultLocale:    env("APP_DEFAULT_LOCALE", "en"),
		RegistrationMode: RegistrationMode(env("REGISTRATION_MODE", string(RegistrationDisabled))),
		MFARequired:      MFARequirement(env("MFA_REQUIRED", string(MFAAdmins))),
		SMTPHost:         env("SMTP_HOST", ""),
		SMTPFrom:         env("SMTP_FROM", ""),
		SMTPUsername:     env("SMTP_USERNAME", ""),
		SMTPPasswordFile: env("SMTP_PASSWORD_FILE", ""),
		SMTPTLS:          env("SMTP_TLS", "starttls"),
	}
	c.DBPath = env("DB_PATH", filepath.Join(c.DataDir, "database.sqlite"))
	c.SecretKeyFile = env("SECRET_KEY_FILE", filepath.Join(c.DataDir, "keys", "secret.key"))
	c.GitPath = env("GIT_STORAGE_PATH", filepath.Join(c.DataDir, "workspaces"))
	c.WorkspaceCreationEnabled = boolVal("WORKSPACE_CREATION_ENABLED", true)
	c.WorkspaceMaxIdeas = intVal("WORKSPACE_DEFAULT_MAX_IDEAS", 100)
	c.WorkspaceMaxStorageBytes = int64(intVal("WORKSPACE_DEFAULT_MAX_STORAGE_BYTES", 512<<20))
	c.UserMaxTeamWorkspaces = intVal("USER_MAX_TEAM_WORKSPACES", 5)
	c.MaxFileBytes = intVal("MAX_FILE_BYTES", 1<<20)
	c.MaxChangesetBytes = intVal("MAX_CHANGESET_BYTES", 5<<20)
	c.MaxChangesetFiles = intVal("MAX_CHANGESET_FILES", 100)
	c.IdeaMaxFiles = intVal("IDEA_MAX_FILES", 1000)
	c.InstanceMaxStorageBytes = int64(intVal("INSTANCE_MAX_STORAGE_BYTES", 0))
	c.InstanceMaxUsers = intVal("INSTANCE_MAX_USERS", 0)
	c.MinFreeDiskBytes = int64(intVal("MIN_FREE_DISK_BYTES", 512<<20))
	c.RateLimitRequestsPerMin = intVal("RATE_LIMIT_REQUESTS_PER_MINUTE", 300)
	c.RateLimitWritesPerMin = intVal("RATE_LIMIT_WRITES_PER_MINUTE", 60)
	c.MaxParallelWrites = intVal("MAX_PARALLEL_WRITES", 8)
	c.ImportMaxBytes = int64(intVal("IMPORT_MAX_BYTES", 50<<20))
	c.ExportMaxBytes = int64(intVal("EXPORT_MAX_BYTES", 1<<30))
	c.ExportMaxJobsPerUser = intVal("EXPORT_MAX_JOBS_PER_USER", 3)
	c.ExportRetentionHours = intVal("EXPORT_RETENTION_HOURS", 24)
	c.DeletionGraceDays = intVal("DELETION_GRACE_DAYS", 7)
	c.PendingAccountDays = intVal("PENDING_ACCOUNT_DAYS", 7)
	c.SMTPPort = intVal("SMTP_PORT", 587)
	c.GitRemoteEnabled = boolVal("GIT_REMOTE_ENABLED", false)

	raw := env("APP_BASE_URL", "http://localhost:8080")
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
		errs = append(errs, fmt.Errorf("APP_BASE_URL: %q is not an absolute http(s) URL", raw))
	case u.Scheme == "http" && !isLoopback(u.Hostname()):
		errs = append(errs, fmt.Errorf("APP_BASE_URL: plain http is only allowed for loopback hosts, use https"))
	default:
		c.BaseURL = u
	}

	if err := c.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if !IsSupportedLocale(c.DefaultLocale) {
		errs = append(errs, fmt.Errorf("APP_DEFAULT_LOCALE: %q is not one of %s", c.DefaultLocale, strings.Join(SupportedLocales, ", ")))
	}
	switch c.RegistrationMode {
	case RegistrationDisabled, RegistrationInvite, RegistrationPublic:
	default:
		errs = append(errs, fmt.Errorf("REGISTRATION_MODE: %q is not disabled, invite or public", c.RegistrationMode))
	}
	switch c.MFARequired {
	case MFANone, MFAAdmins, MFAAll:
	default:
		errs = append(errs, fmt.Errorf("MFA_REQUIRED: %q is not none, admins or all", c.MFARequired))
	}
	switch c.SMTPTLS {
	case "starttls", "tls":
	case "none":
		if c.SMTPHost != "" && !isLoopback(c.SMTPHost) {
			errs = append(errs, errors.New("SMTP_TLS=none is only allowed for a mail server on localhost"))
		}
	default:
		errs = append(errs, fmt.Errorf("SMTP_TLS: %q is not starttls, tls or none", c.SMTPTLS))
	}
	if c.SMTPPasswordFile != "" {
		b, err := os.ReadFile(c.SMTPPasswordFile)
		if err != nil {
			errs = append(errs, fmt.Errorf("SMTP_PASSWORD_FILE: %w", err))
		} else {
			c.SMTPPassword = strings.TrimRight(string(b), "\r\n")
		}
	}
	c.PrivacyURL = env("PRIVACY_URL", "")
	c.ImprintURL = env("IMPRINT_URL", "")
	if c.PrivacyURL == "" {
		errs = append(errs, errors.New("PRIVACY_URL is required: link to the privacy information of this instance (see docs/en/dotenv.md)"))
	} else if err := checkLegalURL(c.PrivacyURL); err != nil {
		errs = append(errs, fmt.Errorf("PRIVACY_URL: %w", err))
	}
	if c.ImprintURL != "" {
		if err := checkLegalURL(c.ImprintURL); err != nil {
			errs = append(errs, fmt.Errorf("IMPRINT_URL: %w", err))
		}
	} else if c.RegistrationMode == RegistrationPublic {
		errs = append(errs, errors.New("REGISTRATION_MODE=public requires IMPRINT_URL: link to the legal notice of this instance"))
	}
	for _, part := range strings.Split(env("TRUSTED_PROXIES", ""), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if ip := net.ParseIP(part); ip != nil && ip.To4() != nil {
				part += "/32"
			} else {
				part += "/128"
			}
		}
		_, n, err := net.ParseCIDR(part)
		if err != nil {
			errs = append(errs, fmt.Errorf("TRUSTED_PROXIES: %q is not an IP address or CIDR range", part))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, n)
	}
	if c.RegistrationMode == RegistrationPublic {
		if !c.SMTPConfigured() {
			errs = append(errs, errors.New("REGISTRATION_MODE=public requires a working mail configuration (SMTP_HOST, SMTP_FROM)"))
		}
		if c.MFARequired == MFANone {
			errs = append(errs, errors.New("REGISTRATION_MODE=public requires MFA_REQUIRED=admins or all"))
		}
	}
	for _, x := range []struct {
		key string
		v   int64
	}{{"MAX_FILE_BYTES", int64(c.MaxFileBytes)}, {"MAX_CHANGESET_BYTES", int64(c.MaxChangesetBytes)},
		{"MAX_CHANGESET_FILES", int64(c.MaxChangesetFiles)}, {"IDEA_MAX_FILES", int64(c.IdeaMaxFiles)},
		{"MAX_PARALLEL_WRITES", int64(c.MaxParallelWrites)}, {"IMPORT_MAX_BYTES", c.ImportMaxBytes},
		{"EXPORT_MAX_BYTES", c.ExportMaxBytes}, {"EXPORT_MAX_JOBS_PER_USER", int64(c.ExportMaxJobsPerUser)},
		{"EXPORT_RETENTION_HOURS", int64(c.ExportRetentionHours)}, {"PENDING_ACCOUNT_DAYS", int64(c.PendingAccountDays)}} {
		if x.v == 0 {
			errs = append(errs, fmt.Errorf("%s must be greater than 0", x.key))
		}
	}
	if c.MaxFileBytes > c.MaxChangesetBytes {
		errs = append(errs, errors.New("MAX_FILE_BYTES must not be larger than MAX_CHANGESET_BYTES"))
	}
	if c.RegistrationMode == RegistrationPublic && (c.RateLimitRequestsPerMin == 0 || c.RateLimitWritesPerMin == 0) {
		errs = append(errs, errors.New("REGISTRATION_MODE=public requires RATE_LIMIT_REQUESTS_PER_MINUTE and RATE_LIMIT_WRITES_PER_MINUTE greater than 0"))
	}
	if c.GitRemoteEnabled {
		errs = append(errs, errors.New("GIT_REMOTE_ENABLED=true is not supported in this version"))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// IsSupportedLocale reports whether a UI translation exists for code.
func IsSupportedLocale(code string) bool {
	for _, l := range SupportedLocales {
		if l == code {
			return true
		}
	}
	return false
}

// checkLegalURL accepts absolute https URLs (http only for loopback hosts)
// and rejects documentation placeholders.
func checkLegalURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("%q is not an absolute URL", raw)
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return fmt.Errorf("%q must use https", raw)
	}
	h := strings.ToLower(u.Hostname())
	for _, ph := range []string{"example.org", "example.com", "example.net"} {
		if h == ph || strings.HasSuffix(h, "."+ph) {
			return fmt.Errorf("%q is a placeholder; link to your own page", raw)
		}
	}
	return nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
