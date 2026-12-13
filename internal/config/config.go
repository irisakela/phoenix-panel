// Package config loads Phoenix settings.
//
// Phoenix reads the same .env keys as the Pterodactyl Panel (APP_KEY, APP_URL,
// DB_HOST, DB_PORT, DB_DATABASE, DB_USERNAME, DB_PASSWORD, ...). That lets an
// existing Pterodactyl install be pointed at Phoenix without converting any
// configuration. Phoenix-specific settings use the PHOENIX_ prefix.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
)

// Config is the runtime configuration of the panel.
type Config struct {
	// AppKey is Laravel's APP_KEY, used to decrypt values Pterodactyl stored
	// encrypted (node daemon tokens, database host passwords, TOTP secrets).
	AppKey   string
	AppURL   string
	AppName  string
	Timezone string
	Locale   string
	// ServiceAuthor is APP_SERVICE_AUTHOR, the author of nests and eggs
	// created in the panel.
	ServiceAuthor string

	DB DBConfig

	// Listen is the address the HTTP server binds to.
	Listen string
	// TLS serves Listen over HTTPS when set. It lets Phoenix run without a
	// reverse proxy, which is the simplest setup on Windows.
	TLS TLSConfig

	// Env is APP_ENV. Outside "production" TLS certificates of Wings are not
	// verified, as in Pterodactyl.
	Env string

	// Feature flags from Pterodactyl's config/pterodactyl.php.
	ClientDatabasesEnabled     bool
	ClientDatabasesAllowRandom bool
	// Client allocation settings (PTERODACTYL_CLIENT_ALLOCATIONS_*).
	ClientAllocationsEnabled    bool
	ClientAllocationsRangeStart string
	ClientAllocationsRangeEnd   string
	// Backup settings (config/backups.php).
	BackupThrottleLimit  int
	BackupThrottlePeriod int
	BackupPresignMinutes int
	BackupMaxPartSize    int64
	BackupPruneAge       int
	// ActivityPruneDays is APP_ACTIVITY_PRUNE_DAYS; 0 keeps activity forever.
	ActivityPruneDays                                               int
	S3Region, S3Key, S3Secret, S3Bucket, S3Endpoint, S3StorageClass string
	S3PathStyle, S3Accelerate                                       bool

	// Install notifications (pterodactyl.email).
	SendInstallNotification, SendReinstallNotification bool
	// FilesMaxEditSize is PTERODACTYL_FILES_MAX_EDIT_SIZE.
	FilesMaxEditSize int64
	// PerScheduleTaskLimit is PTERODACTYL_PER_SCHEDULE_TASK_LIMIT.
	PerScheduleTaskLimit int
	// Hashids settings (HASHIDS_SALT, HASHIDS_LENGTH, HASHIDS_ALPHABET).
	HashidsSalt       string
	HashidsLength     int
	HashidsAlphabet   string
	ScheduleTaskLimit int
	ClientRateLimit   int
	// RateLimitStore is where rate limits are counted: "database"
	// (default, shared and kept across restarts) or "memory"
	// (PHOENIX_RATE_LIMIT_STORE).
	RateLimitStore string
	// MetricsToken turns on /metrics; scrapers send it as a bearer token
	// (PHOENIX_METRICS_TOKEN).
	MetricsToken string
	// UpdateDir holds update-request/ and update-status/, which the
	// installer sets up so the admin Updates page can update Phoenix
	// (PHOENIX_UPDATE_DIR, default /var/lib/phoenix).
	UpdateDir            string
	ApplicationRateLimit int
	BackupDriver         string

	// Session settings (config/session.php).
	SessionCookie   string
	SessionLifetime time.Duration
	SessionSecure   bool
	SessionSameSite http.SameSite
	// HSTS sends Strict-Transport-Security when APP_URL is https
	// (PHOENIX_HSTS, default true).
	HSTS bool
	// CSP sends the panel's Content-Security-Policy (PHOENIX_CSP, default
	// true). Turn it off only to debug a browser extension or proxy.
	CSP bool
	// TwoFactorWindow is APP_2FA_WINDOW: how many 30 second steps either
	// side of now a TOTP code is accepted for.
	TwoFactorWindow int64
	// NewServerIdentifiers is PTERODACTYL_USE_SERVER_IDENTIFIERS.
	NewServerIdentifiers bool
	// HideAdminActivity is APP_ACTIVITY_HIDE_ADMIN.
	HideAdminActivity bool
	// ExtensionsDir is PHOENIX_EXTENSIONS_DIR, where installed extensions
	// live. It defaults to an "extensions" folder next to the .env file.
	ExtensionsDir string
	// Demo is the public demo mode (PHOENIX_DEMO, PHOENIX_DEMO_USER and
	// PHOENIX_DEMO_PASSWORD), set up by `phoenix demo:enable`.
	Demo DemoConfig
}

// DemoConfig is the public demo mode: a shared read-only account whose
// sign-in details are shown on the login page.
type DemoConfig struct {
	Enabled  bool
	Username string
	// Password is shown on the login page; it is the demo account's real
	// password, so it is public by design.
	Password string
}

// TLSConfig holds the built-in HTTPS settings.
type TLSConfig struct {
	// CertFile and KeyFile are PHOENIX_TLS_CERT and PHOENIX_TLS_KEY: a PEM
	// certificate (with its chain) and private key.
	CertFile, KeyFile string
	// ACME is PHOENIX_TLS_ACME: get and renew a Let's Encrypt certificate
	// for the host of APP_URL automatically.
	ACME bool
	// ACMEEmail is PHOENIX_ACME_EMAIL, the contact address for Let's Encrypt.
	ACMEEmail string
	// ACMECacheDir is PHOENIX_ACME_CACHE, where certificates are stored.
	ACMECacheDir string
	// ACMEDirectory is PHOENIX_ACME_DIRECTORY, the ACME server URL (empty
	// for Let's Encrypt production).
	ACMEDirectory string
	// RedirectListen is PHOENIX_HTTP_LISTEN: an address that serves ACME
	// HTTP-01 challenges and redirects everything else to HTTPS, e.g. ":80".
	RedirectListen string
}

// Enabled reports whether Phoenix serves HTTPS itself.
func (t TLSConfig) Enabled() bool { return t.ACME || t.CertFile != "" }

// DBConfig holds MySQL/MariaDB connection settings.
type DBConfig struct {
	Host     string
	Port     int
	Database string
	Username string
	Password string
	Socket   string
	// Timezone is APP_TIMEZONE: Laravel writes timestamps in this zone.
	Timezone string
}

// Load reads configuration from the given .env file (if it exists) and the
// process environment. Real environment variables win over the file.
func Load(envFile string) (*Config, error) {
	if envFile != "" {
		if err := loadEnvFile(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("reading %s: %w", envFile, err)
		}
	}

	port, err := strconv.Atoi(get("DB_PORT", "3306"))
	if err != nil {
		return nil, fmt.Errorf("DB_PORT must be a number: %w", err)
	}

	cfg := &Config{
		AppKey:        os.Getenv("APP_KEY"),
		AppURL:        strings.TrimRight(get("APP_URL", "http://localhost"), "/"),
		AppName:       get("APP_NAME", "Phoenix"),
		Timezone:      get("APP_TIMEZONE", "UTC"),
		Locale:        get("APP_LOCALE", "en"),
		ServiceAuthor: get("APP_SERVICE_AUTHOR", "unknown@unknown.com"),
		DB: DBConfig{
			Host:     get("DB_HOST", "127.0.0.1"),
			Port:     port,
			Database: get("DB_DATABASE", "panel"),
			Username: get("DB_USERNAME", "pterodactyl"),
			Password: os.Getenv("DB_PASSWORD"),
			Socket:   os.Getenv("DB_SOCKET"),
		},
		Listen:                     get("PHOENIX_LISTEN", ":8080"),
		Env:                        get("APP_ENV", "production"),
		ClientDatabasesEnabled:     envBool("PTERODACTYL_CLIENT_DATABASES_ENABLED", true),
		ClientDatabasesAllowRandom: envBool("PTERODACTYL_CLIENT_DATABASES_ALLOW_RANDOM", true),
		ScheduleTaskLimit:          envInt("PTERODACTYL_PER_SCHEDULE_TASK_LIMIT", 10),
		ClientRateLimit:            envInt("APP_API_CLIENT_RATELIMIT", 256),
		ApplicationRateLimit:       envInt("APP_API_APPLICATION_RATELIMIT", 256),
		BackupDriver:               get("APP_BACKUP_DRIVER", "wings"),
	}
	cfg.DB.Timezone = cfg.Timezone
	cfg.TLS = TLSConfig{
		CertFile:       os.Getenv("PHOENIX_TLS_CERT"),
		KeyFile:        os.Getenv("PHOENIX_TLS_KEY"),
		ACME:           envBool("PHOENIX_TLS_ACME", false),
		ACMEEmail:      os.Getenv("PHOENIX_ACME_EMAIL"),
		ACMECacheDir:   os.Getenv("PHOENIX_ACME_CACHE"),
		ACMEDirectory:  os.Getenv("PHOENIX_ACME_DIRECTORY"),
		RedirectListen: os.Getenv("PHOENIX_HTTP_LISTEN"),
	}
	if cfg.TLS.ACME && cfg.TLS.ACMECacheDir == "" {
		// Next to the .env file, which the service can always read.
		dir := "."
		if envFile != "" {
			dir = filepath.Dir(envFile)
		}
		cfg.TLS.ACMECacheDir = filepath.Join(dir, "certs")
	}
	cfg.ExtensionsDir = os.Getenv("PHOENIX_EXTENSIONS_DIR")
	if cfg.ExtensionsDir == "" {
		dir := "."
		if envFile != "" {
			dir = filepath.Dir(envFile)
		}
		cfg.ExtensionsDir = filepath.Join(dir, "extensions")
	}
	if (cfg.TLS.CertFile == "") != (cfg.TLS.KeyFile == "") {
		return nil, errors.New("PHOENIX_TLS_CERT and PHOENIX_TLS_KEY must be set together")
	}
	if cfg.TLS.ACME && cfg.TLS.CertFile != "" {
		return nil, errors.New("set either PHOENIX_TLS_ACME or PHOENIX_TLS_CERT/PHOENIX_TLS_KEY, not both")
	}
	// With built-in HTTPS, Listen only speaks TLS, so an http:// APP_URL
	// would hand out links and a Wings remote: that cannot work.
	if cfg.TLS.Enabled() {
		cfg.AppURL = withHTTPS(cfg.AppURL)
	}
	cfg.SessionCookie = get("SESSION_COOKIE", slug(get("APP_NAME", "pterodactyl"))+"_session")
	cfg.SessionLifetime = time.Duration(envInt("SESSION_LIFETIME", 720)) * time.Minute
	cfg.SessionSecure = envBool("SESSION_SECURE_COOKIE", strings.HasPrefix(cfg.AppURL, "https://"))
	switch strings.ToLower(get("SESSION_SAME_SITE", "lax")) {
	case "strict":
		cfg.SessionSameSite = http.SameSiteStrictMode
	case "none":
		cfg.SessionSameSite = http.SameSiteNoneMode
	default:
		cfg.SessionSameSite = http.SameSiteLaxMode
	}
	cfg.RateLimitStore = strings.ToLower(get("PHOENIX_RATE_LIMIT_STORE", "database"))
	cfg.MetricsToken = strings.TrimSpace(get("PHOENIX_METRICS_TOKEN", ""))
	cfg.UpdateDir = get("PHOENIX_UPDATE_DIR", "/var/lib/phoenix")
	cfg.HSTS = envBool("PHOENIX_HSTS", true)
	cfg.CSP = envBool("PHOENIX_CSP", true)
	cfg.TwoFactorWindow = int64(envInt("APP_2FA_WINDOW", 4))
	cfg.NewServerIdentifiers = envBool("PTERODACTYL_USE_SERVER_IDENTIFIERS", false)
	cfg.HideAdminActivity = envBool("APP_ACTIVITY_HIDE_ADMIN", false)
	cfg.ClientAllocationsEnabled = envBool("PTERODACTYL_CLIENT_ALLOCATIONS_ENABLED", false)
	cfg.ClientAllocationsRangeStart = os.Getenv("PTERODACTYL_CLIENT_ALLOCATIONS_RANGE_START")
	cfg.ClientAllocationsRangeEnd = os.Getenv("PTERODACTYL_CLIENT_ALLOCATIONS_RANGE_END")
	cfg.SendInstallNotification = envBool("PTERODACTYL_SEND_INSTALL_NOTIFICATION", true)
	cfg.SendReinstallNotification = envBool("PTERODACTYL_SEND_REINSTALL_NOTIFICATION", true)
	cfg.BackupThrottleLimit = envInt("BACKUP_THROTTLE_LIMIT", 2)
	cfg.BackupThrottlePeriod = envInt("BACKUP_THROTTLE_PERIOD", 600)
	cfg.BackupPresignMinutes = envInt("BACKUP_PRESIGNED_URL_LIFESPAN", 60)
	cfg.BackupMaxPartSize = int64(envInt("BACKUP_MAX_PART_SIZE", 5*1024*1024*1024))
	cfg.BackupPruneAge = envInt("BACKUP_PRUNE_AGE", 360)
	cfg.ActivityPruneDays = envInt("APP_ACTIVITY_PRUNE_DAYS", 90)
	cfg.S3Region = os.Getenv("AWS_DEFAULT_REGION")
	cfg.S3Key = os.Getenv("AWS_ACCESS_KEY_ID")
	cfg.S3Secret = os.Getenv("AWS_SECRET_ACCESS_KEY")
	cfg.S3Bucket = os.Getenv("AWS_BACKUPS_BUCKET")
	cfg.S3Endpoint = os.Getenv("AWS_ENDPOINT")
	cfg.S3StorageClass = os.Getenv("AWS_BACKUPS_STORAGE_CLASS")
	cfg.S3PathStyle = envBool("AWS_USE_PATH_STYLE_ENDPOINT", false)
	cfg.S3Accelerate = envBool("AWS_BACKUPS_USE_ACCELERATE", false)
	cfg.FilesMaxEditSize = int64(envInt("PTERODACTYL_FILES_MAX_EDIT_SIZE", 4*1024*1024))
	cfg.PerScheduleTaskLimit = envInt("PTERODACTYL_PER_SCHEDULE_TASK_LIMIT", 10)
	cfg.HashidsSalt = os.Getenv("HASHIDS_SALT")
	cfg.HashidsLength = envInt("HASHIDS_LENGTH", 8)
	cfg.HashidsAlphabet = os.Getenv("HASHIDS_ALPHABET")
	cfg.Demo = DemoConfig{
		Enabled:  envBool("PHOENIX_DEMO", false),
		Username: os.Getenv("PHOENIX_DEMO_USER"),
		Password: os.Getenv("PHOENIX_DEMO_PASSWORD"),
	}

	if _, err := url.Parse(cfg.AppURL); err != nil {
		return nil, fmt.Errorf("APP_URL is not a valid URL: %w", err)
	}
	return cfg, nil
}

// loadEnvFile sets the variables of a .env file that are not already in the
// environment, like godotenv.Load. It also accepts files saved by Windows
// editors: a UTF-8 byte order mark and CRLF line endings are ignored.
func loadEnvFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	vars, err := godotenv.UnmarshalBytes(b)
	if err != nil {
		return err
	}
	for k, v := range vars {
		if _, ok := os.LookupEnv(k); !ok {
			if err := os.Setenv(k, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// DSN builds a go-sql-driver/mysql connection string. multiStatements is only
// enabled for the migrator, which needs to run whole SQL files.
func (d DBConfig) DSN(multiStatements bool) string {
	c := mysql.NewConfig()
	c.User = d.Username
	c.Passwd = d.Password
	c.DBName = d.Database
	if d.Socket != "" {
		c.Net = "unix"
		c.Addr = d.Socket
	} else {
		c.Net = "tcp"
		c.Addr = fmt.Sprintf("%s:%d", d.Host, d.Port)
	}
	// Pterodactyl stores timestamps in UTC.
	c.ParseTime = true
	c.Loc = time.UTC
	if d.Timezone != "" {
		if loc, err := time.LoadLocation(d.Timezone); err == nil {
			c.Loc = loc
		}
	}
	c.Collation = "utf8mb4_unicode_ci"
	c.MultiStatements = multiStatements
	return c.FormatDSN()
}

func get(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	switch strings.ToLower(v) {
	case "1", "true", "(true)", "on", "yes":
		return true
	}
	return false
}

func envInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return fallback
}

// slug mirrors Str::slug($s, '_') for ASCII names.
func slug(s string) string {
	var b strings.Builder
	sep := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if sep && b.Len() > 0 {
				b.WriteByte('_')
			}
			sep = false
			b.WriteRune(r)
		default:
			sep = true
		}
	}
	return b.String()
}
