// Package config loads Requests's configuration from config.yaml and
// REQUESTS_* environment variables.
package config

// Config holds all application configuration.
// Values are loaded from config.yaml and can be overridden by
// REQUESTS_* environment variables (e.g. REQUESTS_SERVER_PORT=8686).
type Config struct {
	Server   ServerConfig   `mapstructure:"server"`
	Database DatabaseConfig `mapstructure:"database"`
	Log      LogConfig      `mapstructure:"log"`
	Auth     AuthConfig     `mapstructure:"auth"`
	Plex     PlexConfig     `mapstructure:"plex"`
	Pulse    PulseConfig    `mapstructure:"pulse"`

	// ConfigFile is the path of the config file that was loaded, if any.
	// Empty when running on defaults/env vars only.
	ConfigFile string `mapstructure:"-"`
}

// ServerConfig controls the HTTP server.
type ServerConfig struct {
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
	// TrustedProxies are reverse proxies in front of Requests, as IPs or
	// CIDRs. A request from one of them must carry X-Forwarded-For (or a
	// similar header) naming the real client; without it, the client is
	// treated as remote.
	TrustedProxies []string `mapstructure:"trusted_proxies"`
	// AllowedHosts are extra host names that count as the local network
	// for first setup. IP addresses, localhost, single-label names
	// (http://nas:8686) and .local/.lan/.home.arpa/.internal names always
	// do.
	AllowedHosts []string `mapstructure:"allowed_hosts"`
}

// DatabaseConfig configures the SQLite database.
type DatabaseConfig struct {
	// Path is the SQLite database file location.
	Path string `mapstructure:"path"`
}

// LogConfig controls log output format and verbosity.
type LogConfig struct {
	// Level is one of: debug, info, warn, error. Default: info.
	Level string `mapstructure:"level"`
	// Format is one of: json, text. Default: json.
	Format string `mapstructure:"format"`
}

// AuthConfig holds the key for scripts. People sign in with Plex; there
// is no username or password here.
type AuthConfig struct {
	// APIKey authenticates scripts and other services (X-Api-Key). It
	// acts as an admin.
	APIKey Secret `mapstructure:"api_key"`
}

// PlexConfig says which Plex server's people may sign in.
type PlexConfig struct {
	// Server is the name of the Plex server to use, needed only when the
	// owner's account has more than one. It is read at first setup and
	// ignored after.
	Server string `mapstructure:"server"`
}

// PulseConfig holds optional Beacon Pulse integration settings.
type PulseConfig struct {
	URL    string `mapstructure:"url"`
	APIKey Secret `mapstructure:"api_key"`
	// APIKeyFile points at a file (typically /run/secrets/*) containing
	// Pulse's API key. When non-empty, its contents replace APIKey at
	// load time.
	APIKeyFile string `mapstructure:"api_key_file"`
}
