package emailmcp

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/dergeberl/email-mcp/internal/config"
)

const (
	headerToken        = "X-Email-MCP-Token"
	headerAllowMove    = "X-Email-MCP-Allow-Move"
	headerAllowDelete  = "X-Email-MCP-Allow-Delete"
	headerIMAPHost     = "X-IMAP-Host"
	headerIMAPPort     = "X-IMAP-Port"
	headerIMAPUser     = "X-IMAP-User"
	headerIMAPPassword = "X-IMAP-Password"
	headerIMAPLabel    = "X-IMAP-Label"
	maxContextLabelLen = 100
	maxContextUserLen  = 254
)

// Capabilities describes whether destructive mail operations are available for
// a request. Environment configuration sets a hard ceiling; request headers
// may only disable enabled operations.
type Capabilities struct {
	Move   bool
	Delete bool
}

// ResolveCapabilities applies per-request header overrides to the configured
// defaults. Environment configuration is a hard ceiling: request headers can
// disable an operation enabled in the environment, but cannot enable one that
// is disabled there.
func ResolveCapabilities(cfg config.Config, headers http.Header) (Capabilities, error) {
	caps := Capabilities{Move: cfg.AllowMove, Delete: cfg.AllowDelete}

	value, present, err := boolHeader(headers, headerAllowMove)
	if err != nil {
		return Capabilities{}, err
	}
	if present && !value {
		caps.Move = false
	}

	value, present, err = boolHeader(headers, headerAllowDelete)
	if err != nil {
		return Capabilities{}, err
	}
	if present && !value {
		caps.Delete = false
	}

	return caps, nil
}

func boolHeader(headers http.Header, name string) (bool, bool, error) {
	values := headers.Values(name)
	if len(values) == 0 {
		return false, false, nil
	}
	if len(values) != 1 {
		return false, false, fmt.Errorf("%s must be specified once", name)
	}
	value, err := config.ParseBool(values[0])
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", name, err)
	}
	return value, true, nil
}

type mailboxContext struct {
	Label string
	User  string
}

func mailboxContextFromHeaders(headers http.Header) mailboxContext {
	return mailboxContext{
		Label: sanitizeContextHeader(headers.Get(headerIMAPLabel), maxContextLabelLen),
		User:  sanitizeContextHeader(headers.Get(headerIMAPUser), maxContextUserLen),
	}
}

func sanitizeContextHeader(value string, maxRunes int) string {
	if value == "" {
		return ""
	}
	var b strings.Builder
	space := false
	for _, r := range value {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}
	cleaned := strings.TrimSpace(b.String())
	if maxRunes > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxRunes {
			cleaned = string(runes[:maxRunes])
		}
	}
	return cleaned
}

func (c mailboxContext) descriptionText() string {
	parts := make([]string, 0, 2)
	if c.Label != "" {
		parts = append(parts, "label "+strconv.Quote(c.Label))
	}
	if c.User != "" {
		parts = append(parts, "account "+strconv.Quote(c.User))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Configured mailbox: " + strings.Join(parts, ", ") + "."
}

func requireHeader(headers http.Header, name string) (string, error) {
	value := headers.Get(name)
	if strings.TrimSpace(value) == "" {
		return "", toolErrorf("Missing %s. Configure your IMAP credentials in LibreChat MCP Settings -> Email.", name)
	}
	value = strings.TrimSpace(value)
	if containsInvalidHeaderChars(value) {
		return "", toolErrorf("Invalid %s", name)
	}
	return value, nil
}

func requirePassword(headers http.Header) (string, error) {
	value := headers.Get(headerIMAPPassword)
	if value == "" {
		return "", toolErrorf("Missing %s. Configure your IMAP credentials in LibreChat MCP Settings -> Email.", headerIMAPPassword)
	}
	if containsInvalidHeaderChars(value) {
		return "", toolErrorf("Invalid %s", headerIMAPPassword)
	}
	return value, nil
}

func containsInvalidHeaderChars(value string) bool {
	return strings.ContainsAny(value, "\r\n\x00")
}

func validateHeaderValue(value, field string) error {
	for _, r := range value {
		if (r < 32 && r != '\t') || r == 127 {
			return invalidParamsf("%s must not contain control characters", field)
		}
	}
	return nil
}
