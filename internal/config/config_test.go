package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	env := map[string]string{"EMAIL_MCP_AUTH_TOKEN": "secret"}
	getenv := func(name string) string { return env[name] }

	cfg, err := load(getenv)
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	if cfg.Host != "0.0.0.0" || cfg.Port != 8080 {
		t.Fatalf("unexpected listen defaults: %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.MaxBodyChars != 60000 || cfg.MaxMessageBytes != 15*1024*1024 {
		t.Fatalf("unexpected limits: %d %d", cfg.MaxBodyChars, cfg.MaxMessageBytes)
	}
	if cfg.IMAPTimeout != 30*time.Second || cfg.SearchTimeout != 90*time.Second {
		t.Fatalf("unexpected timeouts: %v %v", cfg.IMAPTimeout, cfg.SearchTimeout)
	}
	if cfg.AllowMove || cfg.AllowDelete {
		t.Fatal("move/delete must be disabled by default")
	}
}

func TestLoadOverrides(t *testing.T) {
	env := map[string]string{
		"EMAIL_MCP_AUTH_TOKEN":        "secret",
		"EMAIL_MCP_HOST":              "127.0.0.1",
		"EMAIL_MCP_PORT":              "9090",
		"EMAIL_MCP_MAX_BODY_CHARS":    "1000",
		"EMAIL_MCP_MAX_MESSAGE_BYTES": "2048",
		"EMAIL_MCP_IMAP_TIMEOUT":      "12.5",
		"EMAIL_MCP_SEARCH_TIMEOUT":    "45s",
		"EMAIL_MCP_ALLOWED_HOSTS":     " IMAP.Example.com, mail.internal ",
		"EMAIL_MCP_ALLOW_MOVE":        "true",
		"EMAIL_MCP_ALLOW_DELETE":      "on",
	}
	getenv := func(name string) string { return env[name] }

	cfg, err := load(getenv)
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 9090 {
		t.Fatalf("unexpected listen config: %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.MaxBodyChars != 1000 || cfg.MaxMessageBytes != 2048 {
		t.Fatalf("unexpected limits: %d %d", cfg.MaxBodyChars, cfg.MaxMessageBytes)
	}
	if cfg.IMAPTimeout != 12500*time.Millisecond || cfg.SearchTimeout != 45*time.Second {
		t.Fatalf("unexpected timeouts: %v %v", cfg.IMAPTimeout, cfg.SearchTimeout)
	}
	for _, host := range []string{"imap.example.com", "mail.internal"} {
		if _, ok := cfg.AllowedHosts[host]; !ok {
			t.Errorf("allowed host %q missing", host)
		}
	}
	if !cfg.AllowMove || !cfg.AllowDelete {
		t.Fatal("move/delete should be enabled")
	}
}

func TestLoadValidation(t *testing.T) {
	cases := []map[string]string{
		{},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_PORT": "70000"},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_MAX_BODY_CHARS": "0"},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_IMAP_TIMEOUT": "-1"},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_IMAP_TIMEOUT": "Inf"},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_IMAP_TIMEOUT": "NaN"},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_SEARCH_TIMEOUT": "1e30"},
		{"EMAIL_MCP_AUTH_TOKEN": "x", "EMAIL_MCP_ALLOW_DELETE": "maybe"},
	}
	for _, env := range cases {
		getenv := func(name string) string { return env[name] }
		if _, err := load(getenv); err == nil {
			t.Errorf("expected error for env %v", env)
		}
	}
}
