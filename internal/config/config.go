// Package config loads the email MCP server configuration from the environment.
package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHost           = "0.0.0.0"
	defaultPort           = 8080
	defaultMaxBodyChars   = 60000
	defaultMaxMessageSize = 15 * 1024 * 1024
	defaultIMAPTimeout    = 30 * time.Second
	defaultSearchTimeout  = 90 * time.Second
)

// Config contains the process-wide server configuration. Per-request mail
// credentials and capability overrides are read from HTTP headers instead.
type Config struct {
	Host            string
	Port            int
	AuthToken       string
	MaxBodyChars    int
	MaxMessageBytes int64
	IMAPTimeout     time.Duration
	SearchTimeout   time.Duration
	AllowedHosts    map[string]struct{}
	AllowMove       bool
	AllowDelete     bool
}

// Load reads configuration from environment variables.
func Load() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Host:            getenv("EMAIL_MCP_HOST"),
		Port:            defaultPort,
		AuthToken:       getenv("EMAIL_MCP_AUTH_TOKEN"),
		MaxBodyChars:    defaultMaxBodyChars,
		MaxMessageBytes: defaultMaxMessageSize,
		IMAPTimeout:     defaultIMAPTimeout,
		SearchTimeout:   defaultSearchTimeout,
		AllowedHosts:    make(map[string]struct{}),
	}

	if cfg.Host == "" {
		cfg.Host = defaultHost
	}
	if cfg.AuthToken == "" {
		return Config{}, fmt.Errorf("EMAIL_MCP_AUTH_TOKEN must be set")
	}

	if v := strings.TrimSpace(getenv("EMAIL_MCP_PORT")); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, fmt.Errorf("EMAIL_MCP_PORT must be a port between 1 and 65535")
		}
		cfg.Port = port
	}

	if v := strings.TrimSpace(getenv("EMAIL_MCP_MAX_BODY_CHARS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("EMAIL_MCP_MAX_BODY_CHARS must be a positive integer")
		}
		cfg.MaxBodyChars = n
	}

	if v := strings.TrimSpace(getenv("EMAIL_MCP_MAX_MESSAGE_BYTES")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("EMAIL_MCP_MAX_MESSAGE_BYTES must be a positive integer")
		}
		cfg.MaxMessageBytes = n
	}

	var err error
	if cfg.IMAPTimeout, err = durationEnv(getenv, "EMAIL_MCP_IMAP_TIMEOUT", defaultIMAPTimeout); err != nil {
		return Config{}, err
	}
	if cfg.SearchTimeout, err = durationEnv(getenv, "EMAIL_MCP_SEARCH_TIMEOUT", defaultSearchTimeout); err != nil {
		return Config{}, err
	}

	for _, host := range strings.Split(getenv("EMAIL_MCP_ALLOWED_HOSTS"), ",") {
		host = strings.ToLower(strings.TrimSpace(host))
		if host != "" {
			cfg.AllowedHosts[host] = struct{}{}
		}
	}

	if cfg.AllowMove, err = boolEnv(getenv, "EMAIL_MCP_ALLOW_MOVE"); err != nil {
		return Config{}, err
	}
	if cfg.AllowDelete, err = boolEnv(getenv, "EMAIL_MCP_ALLOW_DELETE"); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// ParseBool parses common truthy and falsy values. It is also used for the
// per-request capability override headers.
func ParseBool(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", value)
	}
}

func boolEnv(getenv func(string) string, name string) (bool, error) {
	raw := getenv(name)
	if strings.TrimSpace(raw) == "" {
		return false, nil
	}
	v, err := ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

func durationEnv(getenv func(string) string, name string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("%s must be positive", name)
		}
		return d, nil
	}
	// Accept a plain number of seconds for compatibility with the previous
	// Python implementation.
	seconds, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 ||
		seconds > float64(math.MaxInt64)/float64(time.Second) {
		return 0, fmt.Errorf("%s must be a positive duration or number of seconds", name)
	}
	d := time.Duration(seconds * float64(time.Second))
	if d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration or number of seconds", name)
	}
	return d, nil
}
