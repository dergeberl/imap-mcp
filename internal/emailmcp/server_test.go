package emailmcp

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dergeberl/email-mcp/internal/config"
)

func newTestServer(t *testing.T, cfg config.Config) *httptest.Server {
	t.Helper()
	if cfg.AuthToken == "" {
		cfg.AuthToken = "test-token"
	}
	if cfg.MaxBodyChars == 0 {
		cfg.MaxBodyChars = 60000
	}
	if cfg.MaxMessageBytes == 0 {
		cfg.MaxMessageBytes = 15 * 1024 * 1024
	}
	if cfg.IMAPTimeout == 0 {
		cfg.IMAPTimeout = time.Second
	}
	if cfg.SearchTimeout == 0 {
		cfg.SearchTimeout = time.Second
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(New(cfg, logger).Handler())
	t.Cleanup(server.Close)
	return server
}

func postRPC(t *testing.T, server *httptest.Server, token string, extra http.Header, payload any) (*http.Response, []byte) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+"/mcp", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set(headerToken, token)
	}
	for key, values := range extra {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func listTools(t *testing.T, server *httptest.Server, token string, extra http.Header) []string {
	t.Helper()
	resp, body := postRPC(t, server, token, extra, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
		"params":  map[string]any{},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list status %d: %s", resp.StatusCode, body)
	}
	var result struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode tools/list: %v: %s", err, body)
	}
	names := make([]string, 0, len(result.Result.Tools))
	for _, tool := range result.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func hasTool(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func TestHealthAndMethodHandling(t *testing.T) {
	server := newTestServer(t, config.Config{})

	resp, err := http.Get(server.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("missing Cache-Control header")
	}

	resp, err = http.Get(server.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d", resp.StatusCode)
	}
	if resp.Header.Get("Allow") != "POST" {
		t.Fatalf("GET /mcp Allow = %q", resp.Header.Get("Allow"))
	}
}

func TestAuthAndHeaderValidation(t *testing.T) {
	server := newTestServer(t, config.Config{})
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}

	resp, body := postRPC(t, server, "", nil, payload)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d: %s", resp.StatusCode, body)
	}
	resp, body = postRPC(t, server, "wrong", nil, payload)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d: %s", resp.StatusCode, body)
	}

	headers := http.Header{}
	headers.Set(headerAllowDelete, "maybe")
	resp, body = postRPC(t, server, "test-token", headers, payload)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid header status = %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "Invalid capability header") {
		t.Fatalf("invalid header body = %s", body)
	}
}

func TestCapabilityToolGating(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		server := newTestServer(t, config.Config{})
		names := listTools(t, server, "test-token", nil)
		if len(names) != 4 || hasTool(names, "move_message") || hasTool(names, "delete_message") {
			t.Fatalf("unexpected tools: %v", names)
		}
	})

	t.Run("headers cannot enable env-disabled tools", func(t *testing.T) {
		server := newTestServer(t, config.Config{})
		headers := http.Header{}
		headers.Set(headerAllowMove, "true")
		headers.Set(headerAllowDelete, "true")
		names := listTools(t, server, "test-token", headers)
		if len(names) != 4 || hasTool(names, "delete_message") || hasTool(names, "move_message") {
			t.Fatalf("unexpected tools: %v", names)
		}
	})

	t.Run("header disables env enabled operations", func(t *testing.T) {
		server := newTestServer(t, config.Config{AllowMove: true, AllowDelete: true})
		headers := http.Header{}
		headers.Set(headerAllowDelete, "false")
		names := listTools(t, server, "test-token", headers)
		if !hasTool(names, "move_message") || hasTool(names, "delete_message") {
			t.Fatalf("unexpected tools: %v", names)
		}
	})
}

func TestMailboxContextInDescriptions(t *testing.T) {
	server := newTestServer(t, config.Config{})
	headers := http.Header{}
	headers.Set(headerIMAPLabel, "Work")
	headers.Set(headerIMAPUser, "me@example.com")

	_, body := postRPC(t, server, "test-token", headers, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
		"params":  map[string]any{},
	})
	if !strings.Contains(string(body), `Configured mailbox: label \"Work\", account \"me@example.com\".`) {
		t.Fatalf("mailbox context missing from tools/list: %s", body)
	}
}

func TestToolValidationDoesNotConnect(t *testing.T) {
	server := newTestServer(t, config.Config{AllowDelete: true})
	resp, body := postRPC(t, server, "test-token", nil, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "delete_message",
			"arguments": map[string]any{"uid": 1, "folder": "IN\r\nBOX"},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	var rpcErr struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcErr); err != nil {
		t.Fatalf("decode: %v: %s", err, body)
	}
	if rpcErr.Error.Code != -32602 || !strings.Contains(rpcErr.Error.Message, "invalid control characters") {
		t.Fatalf("unexpected response: %s", body)
	}

	// Without the capability header the tool must not exist.
	_, body = postRPC(t, server, "test-token", http.Header{headerAllowDelete: []string{"false"}}, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "delete_message",
			"arguments": map[string]any{"uid": 1},
		},
	})
	if !strings.Contains(string(body), "unknown tool") {
		t.Fatalf("disabled tool should be unknown: %s", body)
	}
}
