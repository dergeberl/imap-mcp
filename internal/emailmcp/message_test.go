package emailmcp

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/emersion/go-message"
	mailparser "github.com/emersion/go-message/mail"
)

func TestHTMLToText(t *testing.T) {
	input := `<html><head><title>hidden</title><style>p{}</style></head>` +
		`<body><p>Hello <b>world</b></p><script>evil()</script><div>Second<br>line</div></body></html>`
	got := htmlToText(input)
	want := "Hello world\n\nSecond\nline"
	if got != want {
		t.Fatalf("htmlToText() = %q, want %q", got, want)
	}
}

func TestHTMLToTextDeeplyNested(t *testing.T) {
	input := strings.Repeat("<div>", 200) + "deep" + strings.Repeat("</div>", 200)
	if got := htmlToText(input); got != "deep" {
		t.Fatalf("htmlToText() = %q", got)
	}
	// Very deep input may exceed x/net/html's parser limits, but must not
	// recurse in our own walker or panic.
	deep := strings.Repeat("<div>", 20000) + "deep" + strings.Repeat("</div>", 20000)
	if got := htmlToText(deep); got == "" {
		t.Fatal("htmlToText() returned empty output for deeply nested input")
	}
}

func TestTruncateRunes(t *testing.T) {
	got, truncated := truncateRunes("äöü", 2)
	if got != "äö" || !truncated {
		t.Fatalf("got %q truncated=%v", got, truncated)
	}
	got, truncated = truncateRunes("abc", 5)
	if got != "abc" || truncated {
		t.Fatalf("got %q truncated=%v", got, truncated)
	}
}

func TestParseMessageBody(t *testing.T) {
	raw := []byte("From: Alice <alice@example.com>\r\n" +
		"To: Bob <bob@example.com>\r\n" +
		"Subject: =?utf-8?B?R3LDvMOfZQ==?=\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=boundary\r\n\r\n" +
		"--boundary\r\n" +
		"Content-Type: multipart/alternative; boundary=alt\r\n\r\n" +
		"--alt\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Plain body\r\n" +
		"--alt\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		"<p>HTML body</p>\r\n" +
		"--alt--\r\n" +
		"--boundary\r\n" +
		"Content-Type: application/octet-stream; name=file.bin\r\n" +
		"Content-Disposition: attachment; filename=file.bin\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		"aGVsbG8=\r\n" +
		"--boundary--\r\n")

	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("message.Read: %v", err)
	}
	if got := messageHeaderText(entity.Header, "Subject"); got != "Grüße" {
		t.Fatalf("subject = %q", got)
	}

	body, truncated, attachments, err := parseMessageBody(raw, 1000)
	if err != nil {
		t.Fatalf("parseMessageBody: %v", err)
	}
	if body != "Plain body" || truncated {
		t.Fatalf("body = %q truncated=%v", body, truncated)
	}
	if len(attachments) != 1 {
		t.Fatalf("attachments = %+v", attachments)
	}
	if attachments[0].Filename != "file.bin" || attachments[0].Size != 5 || attachments[0].ContentType != "application/octet-stream" {
		t.Fatalf("attachment = %+v", attachments[0])
	}
}

func TestHTMLFallbackBody(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Only <b>HTML</b></p>")
	body, _, _, err := parseMessageBody(raw, 1000)
	if err != nil {
		t.Fatalf("parseMessageBody: %v", err)
	}
	if body != "Only HTML" {
		t.Fatalf("body = %q", body)
	}
}

func TestBuildDraftMessage(t *testing.T) {
	to, err := parseAddressListStrict("Bob <bob@example.com>", "to")
	if err != nil {
		t.Fatalf("parse to: %v", err)
	}
	raw, err := buildDraftMessage(
		"Alice <alice@example.com>",
		to,
		nil,
		nil,
		"Grüße",
		"Hello body",
		"<in-reply@example.com>",
		"<ref1@example.com> <ref2@example.com>",
	)
	if err != nil {
		t.Fatalf("buildDraftMessage: %v", err)
	}

	reader, err := mailparser.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("CreateReader: %v", err)
	}
	if got, _ := reader.Header.Text("Subject"); got != "Grüße" {
		t.Fatalf("subject = %q", got)
	}
	if got := reader.Header.Get("To"); !strings.Contains(got, "bob@example.com") {
		t.Fatalf("To = %q", got)
	}
	if got := reader.Header.Get("From"); !strings.Contains(got, "alice@example.com") {
		t.Fatalf("From = %q", got)
	}
	if got := reader.Header.Get("In-Reply-To"); got != "<in-reply@example.com>" {
		t.Fatalf("In-Reply-To = %q", got)
	}
	if got := reader.Header.Get("Message-Id"); !strings.Contains(got, "@example.com>") {
		t.Fatalf("Message-Id = %q", got)
	}
	part, err := reader.NextPart()
	if err != nil {
		t.Fatalf("NextPart: %v", err)
	}
	body, err := io.ReadAll(part.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "Hello body" {
		t.Fatalf("body = %q", body)
	}
}

func TestParseAddressListStrict(t *testing.T) {
	if _, err := parseAddressListStrict("not-an-address", "to"); err == nil {
		t.Fatal("expected invalid address error")
	}
	if _, err := parseAddressListStrict("a@example.com\nBcc: evil@example.com", "to"); err == nil {
		t.Fatal("expected control character error")
	}
}
