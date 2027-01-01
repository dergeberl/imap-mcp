package emailmcp

import (
	"bytes"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message"
	mailparser "github.com/emersion/go-message/mail"
)

func messageHeaderText(h message.Header, key string) string {
	value, err := h.Text(key)
	if err != nil {
		return h.Get(key)
	}
	return value
}

func messageHeaderFromEntity(entity *message.Entity) message.Header {
	if entity == nil {
		return message.Header{}
	}
	return entity.Header
}

type attachmentInfo struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

func parseMessageBody(raw []byte, maxBodyChars int) (body string, truncated bool, attachments []attachmentInfo, err error) {
	entity, readErr := message.Read(bytes.NewReader(raw))
	if entity == nil {
		if readErr != nil {
			return "", false, nil, readErr
		}
		return "", false, []attachmentInfo{}, nil
	}

	var bodyText, bodyHTML *string
	attachments = []attachmentInfo{}

	reader := mailparser.NewReader(entity)
	for {
		part, partErr := reader.NextPart()
		if partErr == io.EOF {
			break
		}
		if part == nil {
			if partErr != nil {
				break
			}
			continue
		}

		header := partHeader(part.Header)
		contentType, params, _ := header.ContentType()
		disposition, dispParams, _ := header.ContentDisposition()

		filename := dispParams["filename"]
		if filename == "" {
			filename = params["name"]
		}
		if disposition == "attachment" || filename != "" {
			if filename == "" {
				filename = "(unnamed)"
			}
			size, _ := io.Copy(io.Discard, part.Body)
			attachments = append(attachments, attachmentInfo{
				Filename:    filename,
				ContentType: contentType,
				Size:        size,
			})
			continue
		}

		switch {
		case contentType == "text/plain" && bodyText == nil:
			value, readErr := io.ReadAll(part.Body)
			if readErr != nil {
				return "", false, nil, readErr
			}
			text := string(value)
			bodyText = &text
		case contentType == "text/html" && bodyHTML == nil:
			value, readErr := io.ReadAll(part.Body)
			if readErr != nil {
				return "", false, nil, readErr
			}
			text := string(value)
			bodyHTML = &text
		default:
			_, _ = io.Copy(io.Discard, part.Body)
		}
	}

	if bodyText != nil {
		body = *bodyText
	}
	if strings.TrimSpace(body) == "" && bodyHTML != nil {
		body = htmlToText(*bodyHTML)
	}

	body, truncated = truncateRunes(body, maxBodyChars)
	return body, truncated, attachments, nil
}

func partHeader(header mailparser.PartHeader) message.Header {
	switch h := header.(type) {
	case *mailparser.InlineHeader:
		return h.Header
	case *mailparser.AttachmentHeader:
		return h.Header
	default:
		return message.Header{}
	}
}

func truncateRunes(value string, maxChars int) (string, bool) {
	if maxChars < 0 {
		return "", len(value) > 0
	}
	if utf8.RuneCountInString(value) <= maxChars {
		return value, false
	}
	count := 0
	for i := range value {
		if count == maxChars {
			return value[:i], true
		}
		count++
	}
	return value, false
}

func messageIDDomain(user string) string {
	addr, err := mailparser.ParseAddress(user)
	if err == nil && addr != nil && addr.Address != "" {
		user = addr.Address
	}
	if at := strings.LastIndex(user, "@"); at >= 0 && at < len(user)-1 {
		domain := user[at+1:]
		if isSafeMessageIDDomain(domain) {
			return domain
		}
	}
	return "localhost"
}

func isSafeMessageIDDomain(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func parseAddressListStrict(value, field string) ([]*mailparser.Address, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	if err := validateHeaderValue(value, field); err != nil {
		return nil, err
	}
	addrs, err := mailparser.ParseAddressList(value)
	if err != nil {
		return nil, invalidParamsf("%s is not a valid address list: %v", field, err)
	}
	valid := make([]*mailparser.Address, 0, len(addrs))
	for _, addr := range addrs {
		address := addr.Address
		if address == "" || !strings.Contains(address, "@") || containsControl(address) {
			return nil, invalidParamsf("Invalid recipient address: %q", address)
		}
		valid = append(valid, addr)
	}
	return valid, nil
}

func containsControl(value string) bool {
	for _, r := range value {
		if r < 32 || r == 127 {
			return true
		}
	}
	return false
}
