package emailmcp

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/dergeberl/email-mcp/internal/config"
)

func TestResolveCapabilities(t *testing.T) {
	base := config.Config{}

	headers := http.Header{}
	caps, err := ResolveCapabilities(base, headers)
	if err != nil || caps.Move || caps.Delete {
		t.Fatalf("unexpected defaults: %+v, %v", caps, err)
	}

	// Request headers cannot enable operations disabled by the environment.
	headers.Set(headerAllowDelete, "true")
	headers.Set(headerAllowMove, "yes")
	caps, err = ResolveCapabilities(base, headers)
	if err != nil || caps.Move || caps.Delete {
		t.Fatalf("environment ceiling must not be bypassed: %+v, %v", caps, err)
	}

	base.AllowMove = true
	base.AllowDelete = true
	headers.Set(headerAllowDelete, "off")
	caps, err = ResolveCapabilities(base, headers)
	if err != nil || !caps.Move || caps.Delete {
		t.Fatalf("headers should disable enabled operations: %+v, %v", caps, err)
	}

	headers.Set(headerAllowDelete, "maybe")
	if _, err := ResolveCapabilities(base, headers); err == nil {
		t.Fatal("invalid header value should fail")
	}

	headers = http.Header{}
	headers.Add(headerAllowMove, "true")
	headers.Add(headerAllowMove, "false")
	if _, err := ResolveCapabilities(base, headers); err == nil {
		t.Fatal("duplicate capability header should fail")
	}
}

func TestSanitizeContextHeader(t *testing.T) {
	got := sanitizeContextHeader("  Work\n\t mailbox   ", maxContextLabelLen)
	if got != "Work mailbox" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("ä", 20)
	if got := sanitizeContextHeader(long, 5); got != "äääää" {
		t.Fatalf("truncate got %q", got)
	}
}

func TestValidateHost(t *testing.T) {
	cfg := config.Config{IMAPTimeout: time.Second}
	ctx := context.Background()

	if _, _, err := validateHost(ctx, "127.0.0.1", cfg); err == nil {
		t.Fatal("loopback should be rejected without allowlist")
	}
	if _, _, err := validateHost(ctx, "not a host", cfg); err == nil {
		t.Fatal("invalid hostname should be rejected")
	}
	if _, _, err := validateHost(ctx, "64:ff9b::7f00:1", cfg); err == nil {
		t.Fatal("NAT64 address should be rejected without allowlist")
	}

	cfg.AllowedHosts = map[string]struct{}{"127.0.0.1": {}}
	if allowed, addrs, err := validateHost(ctx, "127.0.0.1", cfg); err != nil || !allowed || len(addrs) != 1 {
		t.Fatalf("allowlisted host failed: allowed=%v addrs=%v err=%v", allowed, addrs, err)
	}
}

func TestIsPublicAddr(t *testing.T) {
	cases := []struct {
		addr   string
		public bool
	}{
		{"8.8.8.8", true},
		{"127.0.0.1", false},
		{"10.1.2.3", false},
		{"172.16.0.1", false},
		{"192.168.1.1", false},
		{"169.254.1.1", false},
		{"100.64.0.1", false},
		{"::1", false},
		{"fc00::1", false},
		{"fe80::1", false},
		{"64:ff9b::7f00:1", false},
		{"64:ff9b:1::1", false},
		{"2002:7f00:1::", false},
		{"100::1", false},
		{"2001::1", false},
		{"2001:4860:4860::8888", true},
	}
	for _, tc := range cases {
		addr := netip.MustParseAddr(tc.addr)
		if got := isPublicAddr(addr); got != tc.public {
			t.Errorf("isPublicAddr(%s) = %v, want %v", tc.addr, got, tc.public)
		}
	}
}

func TestAllUIDSet(t *testing.T) {
	if got := allUIDSet().String(); got != "1:*" {
		t.Fatalf("allUIDSet() = %q", got)
	}
}
