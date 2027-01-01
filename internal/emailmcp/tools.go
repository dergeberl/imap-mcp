package emailmcp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/dergeberl/email-mcp/internal/config"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
	mailparser "github.com/emersion/go-message/mail"
)

type listMailboxesInput struct{}

type searchMessagesInput struct {
	Folder    string `json:"folder,omitempty" jsonschema:"Mailbox folder path. Defaults to INBOX."`
	Query     string `json:"query,omitempty" jsonschema:"Free-text search across headers and body."`
	From      string `json:"from,omitempty" jsonschema:"Match From header."`
	To        string `json:"to,omitempty" jsonschema:"Match To header."`
	Subject   string `json:"subject,omitempty" jsonschema:"Match Subject header."`
	Since     string `json:"since,omitempty" jsonschema:"Only messages on/after this date (YYYY-MM-DD)."`
	Before    string `json:"before,omitempty" jsonschema:"Only messages before this date (YYYY-MM-DD)."`
	Unseen    bool   `json:"unseen,omitempty" jsonschema:"Only unseen messages."`
	BeforeUID *int64 `json:"before_uid,omitempty" jsonschema:"Only return messages with a UID lower than this value. Pass the smallest uid from the previous page to fetch the next page."`
	Limit     *int   `json:"limit,omitempty" jsonschema:"Maximum number of messages to return (max 50)."`
}

type getMessageInput struct {
	Folder string `json:"folder,omitempty" jsonschema:"Mailbox folder path. Defaults to INBOX."`
	UID    int64  `json:"uid" jsonschema:"Message UID from search_messages."`
}

type createDraftInput struct {
	To         string `json:"to" jsonschema:"Recipient address(es), comma-separated."`
	Cc         string `json:"cc,omitempty" jsonschema:"Cc address(es), comma-separated."`
	Bcc        string `json:"bcc,omitempty" jsonschema:"Bcc address(es), comma-separated."`
	Subject    string `json:"subject" jsonschema:"Subject line."`
	Body       string `json:"body" jsonschema:"Plain-text message body."`
	InReplyTo  string `json:"in_reply_to,omitempty" jsonschema:"Optional Message-ID this draft replies to."`
	References string `json:"references,omitempty" jsonschema:"Optional References header value for threading."`
}

type moveMessageInput struct {
	Folder      string `json:"folder,omitempty" jsonschema:"Source mailbox folder path. Defaults to INBOX."`
	UID         int64  `json:"uid" jsonschema:"Message UID to move."`
	Destination string `json:"destination" jsonschema:"Destination mailbox folder path."`
}

type deleteMessageInput struct {
	Folder string `json:"folder,omitempty" jsonschema:"Mailbox folder path. Defaults to INBOX."`
	UID    int64  `json:"uid" jsonschema:"Message UID to delete."`
}

// MailboxFields is embedded in tool outputs so every result identifies the
// configured mailbox when LibreChat supplies a label or account header.
type MailboxFields struct {
	MailboxLabel string `json:"mailbox_label,omitempty"`
	MailboxUser  string `json:"mailbox_user,omitempty"`
}

func (f *MailboxFields) set(ctx mailboxContext) {
	f.MailboxLabel = ctx.Label
	f.MailboxUser = ctx.User
}

type folderInfo struct {
	Name  string   `json:"name"`
	Flags []string `json:"flags"`
}

type listMailboxesOutput struct {
	MailboxFields
	FolderCount int          `json:"folder_count"`
	Folders     []folderInfo `json:"folders"`
}

type messageSummary struct {
	UID       uint32   `json:"uid"`
	Subject   string   `json:"subject"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	Cc        string   `json:"cc"`
	Date      string   `json:"date"`
	MessageID string   `json:"message_id"`
	Flags     []string `json:"flags"`
}

type searchMessagesOutput struct {
	MailboxFields
	Folder        string           `json:"folder"`
	TotalMatching int              `json:"total_matching"`
	Remaining     int              `json:"remaining"`
	Returned      int              `json:"returned"`
	Partial       bool             `json:"partial"`
	Messages      []messageSummary `json:"messages"`
}

type getMessageOutput struct {
	MailboxFields
	Folder        string           `json:"folder"`
	UID           uint32           `json:"uid"`
	Subject       string           `json:"subject"`
	From          string           `json:"from"`
	To            string           `json:"to"`
	Cc            string           `json:"cc"`
	Date          string           `json:"date"`
	MessageID     string           `json:"message_id"`
	InReplyTo     string           `json:"in_reply_to"`
	References    string           `json:"references"`
	Flags         []string         `json:"flags"`
	Body          string           `json:"body"`
	BodyTruncated bool             `json:"body_truncated"`
	Attachments   []attachmentInfo `json:"attachments"`
}

type createDraftOutput struct {
	MailboxFields
	Saved   bool    `json:"saved"`
	Folder  string  `json:"folder"`
	UID     *uint32 `json:"uid"`
	Subject string  `json:"subject"`
	To      string  `json:"to"`
}

type moveMessageOutput struct {
	MailboxFields
	Moved       bool   `json:"moved"`
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	Destination string `json:"destination"`
}

type deleteMessageOutput struct {
	MailboxFields
	Deleted bool   `json:"deleted"`
	Folder  string `json:"folder"`
	UID     uint32 `json:"uid"`
}

type service struct {
	cfg config.Config
}

const maxSearchHeaderBytes = 1 << 20

func (s *service) operationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := s.cfg.SearchTimeout
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return context.WithTimeout(ctx, timeout)
}

func (s *service) listMailboxes(ctx context.Context, headers http.Header, mailbox mailboxContext) (any, error) {
	ctx, cancel := s.operationContext(ctx)
	defer cancel()

	conn, stop, err := connectIMAP(ctx, headers, s.cfg)
	if err != nil {
		return nil, err
	}
	defer logout(conn, stop)

	folders, err := listFolderData(conn)
	if err != nil {
		return nil, err
	}
	out := listMailboxesOutput{
		FolderCount: len(folders),
		Folders:     make([]folderInfo, 0, len(folders)),
	}
	out.set(mailbox)
	for _, folder := range folders {
		flags := make([]string, 0, len(folder.Attrs))
		for _, attr := range folder.Attrs {
			flags = append(flags, string(attr))
		}
		out.Folders = append(out.Folders, folderInfo{
			Name:  folder.Mailbox,
			Flags: flags,
		})
	}
	return out, nil
}

func (s *service) searchMessages(ctx context.Context, headers http.Header, mailbox mailboxContext, in searchMessagesInput) (any, error) {
	ctx, cancel := s.operationContext(ctx)
	defer cancel()

	folder, err := folderArg(in.Folder)
	if err != nil {
		return nil, err
	}
	limit := 20
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 1 || limit > 50 {
		return nil, invalidParamsf("limit must be between 1 and 50")
	}
	var beforeUID *uint32
	if in.BeforeUID != nil {
		if *in.BeforeUID < 1 || *in.BeforeUID > math.MaxUint32 {
			return nil, invalidParamsf("before_uid must be between 1 and 4294967295")
		}
		value := uint32(*in.BeforeUID)
		beforeUID = &value
	}

	criteria := &imap.SearchCriteria{
		UID: []imap.UIDSet{allUIDSet()},
	}
	if in.Query != "" {
		criteria.Text = []string{in.Query}
	}
	if in.From != "" {
		criteria.Header = append(criteria.Header, imap.SearchCriteriaHeaderField{Key: "From", Value: in.From})
	}
	if in.To != "" {
		criteria.Header = append(criteria.Header, imap.SearchCriteriaHeaderField{Key: "To", Value: in.To})
	}
	if in.Subject != "" {
		criteria.Header = append(criteria.Header, imap.SearchCriteriaHeaderField{Key: "Subject", Value: in.Subject})
	}
	if in.Since != "" {
		date, err := parseSearchDate(in.Since)
		if err != nil {
			return nil, err
		}
		criteria.Since = date
	}
	if in.Before != "" {
		date, err := parseSearchDate(in.Before)
		if err != nil {
			return nil, err
		}
		criteria.Before = date
	}
	if in.Unseen {
		criteria.NotFlag = []imap.Flag{imap.FlagSeen}
	}

	conn, stop, err := connectIMAP(ctx, headers, s.cfg)
	if err != nil {
		return nil, err
	}
	defer logout(conn, stop)

	if err := selectFolder(conn, folder, true); err != nil {
		return nil, err
	}

	data, err := conn.UIDSearch(criteria, nil).Wait()
	if err != nil {
		return nil, toolErrorf("IMAP search failed: %v", err)
	}
	allUIDs := []uint32{}
	if data != nil {
		uids := data.AllUIDs()
		allUIDs = make([]uint32, 0, len(uids))
		for _, uid := range uids {
			allUIDs = append(allUIDs, uint32(uid))
		}
		sort.Slice(allUIDs, func(i, j int) bool { return allUIDs[i] < allUIDs[j] })
	}
	totalMatching := len(allUIDs)

	var pageUIDs []uint32
	if beforeUID == nil {
		pageUIDs = allUIDs
	} else {
		end := sort.Search(len(allUIDs), func(i int) bool { return allUIDs[i] >= *beforeUID })
		pageUIDs = allUIDs[:end]
	}
	remaining := len(pageUIDs)

	start := len(pageUIDs) - limit
	if start < 0 {
		start = 0
	}
	selected := make([]uint32, 0, len(pageUIDs)-start)
	for i := len(pageUIDs) - 1; i >= start; i-- {
		selected = append(selected, pageUIDs[i])
	}

	headerSection := &imap.FetchItemBodySection{
		Peek:         true,
		Specifier:    imap.PartSpecifierHeader,
		HeaderFields: []string{"From", "To", "Cc", "Subject", "Date", "Message-ID"},
	}
	type headerResult struct {
		header message.Header
		flags  []string
	}
	results := make(map[uint32]headerResult, len(selected))
	if len(selected) > 0 {
		var selectedSet imap.UIDSet
		for _, uid := range selected {
			selectedSet.AddNum(imap.UID(uid))
		}
		cmd := conn.Fetch(selectedSet, &imap.FetchOptions{
			UID:         true,
			Flags:       true,
			BodySection: []*imap.FetchItemBodySection{headerSection},
		})
		var fetchErr error
		for {
			if ctx.Err() != nil {
				break
			}
			data := cmd.Next()
			if data == nil {
				break
			}
			var (
				uid      uint32
				flags    []string
				raw      []byte
				tooLarge bool
			)
			for {
				item := data.Next()
				if item == nil {
					break
				}
				switch it := item.(type) {
				case imapclient.FetchItemDataUID:
					uid = uint32(it.UID)
				case imapclient.FetchItemDataFlags:
					flags = flagsToStrings(it.Flags)
				case imapclient.FetchItemDataBodySection:
					raw, tooLarge, fetchErr = readLimitedLiteral(it.Literal, maxSearchHeaderBytes)
				}
				if fetchErr != nil {
					break
				}
			}
			if fetchErr != nil {
				break
			}
			if uid == 0 || tooLarge || len(raw) == 0 {
				continue
			}
			results[uid] = headerResult{
				header: parseHeaderBytes(raw),
				flags:  flags,
			}
		}
		if closeErr := cmd.Close(); closeErr != nil && fetchErr == nil {
			fetchErr = closeErr
		}
		if fetchErr != nil && ctx.Err() == nil {
			return nil, toolErrorf("Could not fetch message headers: %v", fetchErr)
		}
	}

	messages := make([]messageSummary, 0, len(selected))
	for _, uid := range selected {
		result, ok := results[uid]
		if !ok {
			continue
		}
		messages = append(messages, messageSummary{
			UID:       uid,
			Subject:   messageHeaderText(result.header, "Subject"),
			From:      messageHeaderText(result.header, "From"),
			To:        messageHeaderText(result.header, "To"),
			Cc:        messageHeaderText(result.header, "Cc"),
			Date:      result.header.Get("Date"),
			MessageID: result.header.Get("Message-ID"),
			Flags:     result.flags,
		})
	}

	out := searchMessagesOutput{
		Folder:        folder,
		TotalMatching: totalMatching,
		Remaining:     remaining,
		Returned:      len(messages),
		Partial:       len(messages) < remaining,
		Messages:      messages,
	}
	out.set(mailbox)
	return out, nil
}

func (s *service) getMessage(ctx context.Context, headers http.Header, mailbox mailboxContext, in getMessageInput) (any, error) {
	ctx, cancel := s.operationContext(ctx)
	defer cancel()

	folder, err := folderArg(in.Folder)
	if err != nil {
		return nil, err
	}
	uid, err := uidArg(in.UID)
	if err != nil {
		return nil, err
	}

	conn, stop, err := connectIMAP(ctx, headers, s.cfg)
	if err != nil {
		return nil, err
	}
	defer logout(conn, stop)

	if err := selectFolder(conn, folder, true); err != nil {
		return nil, err
	}

	var (
		found        bool
		flags        []string
		raw          []byte
		tooLarge     bool
		reportedSize int64
		sizeKnown    bool
		fetchErr     error
	)
	uidSet := imap.UIDSetNum(imap.UID(uid))
	section := &imap.FetchItemBodySection{Peek: true}
	cmd := conn.Fetch(uidSet, &imap.FetchOptions{
		UID:         true,
		Flags:       true,
		RFC822Size:  true,
		BodySection: []*imap.FetchItemBodySection{section},
	})
	for {
		if ctx.Err() != nil {
			break
		}
		data := cmd.Next()
		if data == nil {
			break
		}
		var (
			msgUID   uint32
			msgRaw   []byte
			msgLarge bool
		)
		for {
			item := data.Next()
			if item == nil {
				break
			}
			switch it := item.(type) {
			case imapclient.FetchItemDataUID:
				msgUID = uint32(it.UID)
			case imapclient.FetchItemDataFlags:
				flags = flagsToStrings(it.Flags)
			case imapclient.FetchItemDataRFC822Size:
				reportedSize = it.Size
				sizeKnown = true
			case imapclient.FetchItemDataBodySection:
				msgRaw, msgLarge, fetchErr = readLimitedLiteral(it.Literal, s.cfg.MaxMessageBytes)
			}
			if fetchErr != nil {
				break
			}
		}
		if fetchErr != nil {
			break
		}
		if msgUID != 0 && msgUID != uid {
			continue
		}
		found = true
		raw = msgRaw
		tooLarge = msgLarge
		break
	}
	if closeErr := cmd.Close(); closeErr != nil && fetchErr == nil {
		fetchErr = closeErr
	}
	if fetchErr != nil {
		return nil, toolErrorf("Could not fetch message %d: %v", uid, fetchErr)
	}
	if !found {
		return nil, toolErrorf("Message %d not found in %q", uid, folder)
	}
	if tooLarge || int64(len(raw)) > s.cfg.MaxMessageBytes || (sizeKnown && reportedSize > s.cfg.MaxMessageBytes) {
		return nil, toolErrorf("Message is larger than the %d byte limit", s.cfg.MaxMessageBytes)
	}
	if len(raw) == 0 {
		return nil, toolErrorf("Message %d not found in %q", uid, folder)
	}

	entity, readErr := message.Read(bytes.NewReader(raw))
	if entity == nil && readErr != nil {
		return nil, toolErrorf("Could not parse message %d: %v", uid, readErr)
	}
	header := messageHeaderFromEntity(entity)
	body, truncated, attachments, err := parseMessageBody(raw, s.cfg.MaxBodyChars)
	if err != nil {
		return nil, toolErrorf("Could not read message %d: %v", uid, err)
	}

	out := getMessageOutput{
		Folder:        folder,
		UID:           uid,
		Subject:       messageHeaderText(header, "Subject"),
		From:          messageHeaderText(header, "From"),
		To:            messageHeaderText(header, "To"),
		Cc:            messageHeaderText(header, "Cc"),
		Date:          header.Get("Date"),
		MessageID:     header.Get("Message-ID"),
		InReplyTo:     header.Get("In-Reply-To"),
		References:    header.Get("References"),
		Flags:         flags,
		Body:          body,
		BodyTruncated: truncated,
		Attachments:   attachments,
	}
	out.set(mailbox)
	return out, nil
}

func (s *service) createDraft(ctx context.Context, headers http.Header, mailbox mailboxContext, in createDraftInput) (any, error) {
	ctx, cancel := s.operationContext(ctx)
	defer cancel()

	toText := strings.TrimSpace(in.To)
	subject := strings.TrimSpace(in.Subject)
	ccText := strings.TrimSpace(in.Cc)
	bccText := strings.TrimSpace(in.Bcc)
	inReplyTo := strings.TrimSpace(in.InReplyTo)
	references := strings.TrimSpace(in.References)

	if toText == "" {
		return nil, invalidParamsf("to is required")
	}
	if subject == "" {
		return nil, invalidParamsf("subject is required")
	}
	toAddrs, err := parseAddressListStrict(toText, "to")
	if err != nil {
		return nil, err
	}
	ccAddrs, err := parseAddressListStrict(ccText, "cc")
	if err != nil {
		return nil, err
	}
	bccAddrs, err := parseAddressListStrict(bccText, "bcc")
	if err != nil {
		return nil, err
	}
	if len(toAddrs)+len(ccAddrs)+len(bccAddrs) == 0 {
		return nil, invalidParamsf("No valid recipient addresses")
	}
	if err := validateHeaderValue(subject, "subject"); err != nil {
		return nil, err
	}
	if err := validateHeaderValue(inReplyTo, "in_reply_to"); err != nil {
		return nil, err
	}
	if err := validateHeaderValue(references, "references"); err != nil {
		return nil, err
	}

	user, err := requireHeader(headers, headerIMAPUser)
	if err != nil {
		return nil, err
	}
	if containsControl(user) {
		return nil, invalidParamsf("%s contains invalid control characters", headerIMAPUser)
	}
	rawMessage, err := buildDraftMessage(user, toAddrs, ccAddrs, bccAddrs, subject, in.Body, inReplyTo, references)
	if err != nil {
		return nil, toolErrorf("Could not create draft message: %v", err)
	}

	conn, stop, err := connectIMAP(ctx, headers, s.cfg)
	if err != nil {
		return nil, err
	}
	defer logout(conn, stop)

	draftsFolder, err := findDraftsFolder(conn)
	if err != nil {
		return nil, err
	}

	appendCmd := conn.Append(draftsFolder, int64(len(rawMessage)), &imap.AppendOptions{
		Flags: []imap.Flag{imap.FlagDraft, imap.FlagSeen},
		Time:  time.Now(),
	})
	_, writeErr := io.Copy(appendCmd, bytes.NewReader(rawMessage))
	closeErr := appendCmd.Close()
	if writeErr != nil {
		return nil, toolErrorf("Could not save draft to %q: %v", draftsFolder, writeErr)
	}
	if closeErr != nil {
		return nil, toolErrorf("Could not save draft to %q: %v", draftsFolder, closeErr)
	}
	appendData, err := appendCmd.Wait()
	if err != nil {
		return nil, toolErrorf("Could not save draft to %q: %v", draftsFolder, err)
	}

	out := createDraftOutput{
		Saved:   true,
		Folder:  draftsFolder,
		Subject: subject,
		To:      toText,
	}
	if appendData != nil && appendData.UID != 0 {
		uid := uint32(appendData.UID)
		out.UID = &uid
	}
	out.set(mailbox)
	return out, nil
}

func buildDraftMessage(
	user string,
	toAddrs, ccAddrs, bccAddrs []*mailparser.Address,
	subject, body, inReplyTo, references string,
) ([]byte, error) {
	var header message.Header
	h := mailparser.Header{Header: header}

	senderAddr := strings.TrimSpace(user)
	if parsed, err := mailparser.ParseAddress(user); err == nil && parsed != nil && parsed.Address != "" {
		h.SetAddressList("From", []*mailparser.Address{parsed})
		senderAddr = parsed.Address
	} else {
		h.Set("From", user)
	}
	h.SetAddressList("To", toAddrs)
	if len(ccAddrs) > 0 {
		h.SetAddressList("Cc", ccAddrs)
	}
	if len(bccAddrs) > 0 {
		h.SetAddressList("Bcc", bccAddrs)
	}
	h.SetText("Subject", subject)
	h.SetDate(time.Now())
	if err := h.GenerateMessageIDWithHostname(messageIDDomain(senderAddr)); err != nil {
		return nil, fmt.Errorf("generate message id: %w", err)
	}
	if inReplyTo != "" {
		h.Set("In-Reply-To", inReplyTo)
	}
	if references != "" {
		h.Set("References", references)
	}
	h.SetContentType("text/plain", map[string]string{"charset": "utf-8"})

	var buf bytes.Buffer
	writer, err := mailparser.CreateSingleInlineWriter(&buf, h)
	if err != nil {
		return nil, fmt.Errorf("create draft message: %w", err)
	}
	if _, err := io.WriteString(writer, body); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("write draft body: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("finish draft message: %w", err)
	}
	return buf.Bytes(), nil
}

func (s *service) moveMessage(ctx context.Context, headers http.Header, mailbox mailboxContext, in moveMessageInput, caps Capabilities) (any, error) {
	if !caps.Move {
		return nil, toolErrorf("Moving messages is not enabled for this request")
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()

	folder, err := folderArg(in.Folder)
	if err != nil {
		return nil, err
	}
	uid, err := uidArg(in.UID)
	if err != nil {
		return nil, err
	}
	destination := strings.TrimSpace(in.Destination)
	if destination == "" {
		return nil, invalidParamsf("destination is required")
	}
	if err := validateMailbox(destination, "destination"); err != nil {
		return nil, err
	}
	if sameMailbox(destination, folder) {
		return nil, invalidParamsf("destination must differ from folder")
	}

	conn, stop, err := connectIMAP(ctx, headers, s.cfg)
	if err != nil {
		return nil, err
	}
	defer logout(conn, stop)

	if !conn.Caps().Has(imap.CapMove) && !conn.Caps().Has(imap.CapUIDPlus) {
		return nil, toolErrorf("IMAP server does not support safe single-message moves (MOVE or UIDPLUS/UID EXPUNGE)")
	}

	if err := selectFolder(conn, folder, false); err != nil {
		return nil, err
	}
	exists, err := messageExists(conn, uid)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, toolErrorf("Message %d not found in %q", uid, folder)
	}
	if _, err := conn.Move(imap.UIDSetNum(imap.UID(uid)), destination).Wait(); err != nil {
		return nil, toolErrorf("Could not move message %d from %q to %q: %v", uid, folder, destination, err)
	}

	out := moveMessageOutput{
		Moved:       true,
		Folder:      folder,
		UID:         uid,
		Destination: destination,
	}
	out.set(mailbox)
	return out, nil
}

func (s *service) deleteMessage(ctx context.Context, headers http.Header, mailbox mailboxContext, in deleteMessageInput, caps Capabilities) (any, error) {
	if !caps.Delete {
		return nil, toolErrorf("Deleting messages is not enabled for this request")
	}
	ctx, cancel := s.operationContext(ctx)
	defer cancel()

	folder, err := folderArg(in.Folder)
	if err != nil {
		return nil, err
	}
	uid, err := uidArg(in.UID)
	if err != nil {
		return nil, err
	}

	conn, stop, err := connectIMAP(ctx, headers, s.cfg)
	if err != nil {
		return nil, err
	}
	defer logout(conn, stop)

	if !conn.Caps().Has(imap.CapUIDPlus) && !conn.Caps().Has(imap.CapIMAP4rev2) {
		return nil, toolErrorf("IMAP server does not support UID EXPUNGE; refusing to delete a single message safely")
	}

	if err := selectFolder(conn, folder, false); err != nil {
		return nil, err
	}
	exists, err := messageExists(conn, uid)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, toolErrorf("Message %d not found in %q", uid, folder)
	}

	uidSet := imap.UIDSetNum(imap.UID(uid))
	store := conn.Store(uidSet, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagDeleted},
	}, nil)
	if err := store.Close(); err != nil {
		return nil, toolErrorf("Could not mark message %d as deleted: %v", uid, err)
	}

	if expungeErr := conn.UIDExpunge(uidSet).Close(); expungeErr != nil {
		rollbackErr := conn.Store(uidSet, &imap.StoreFlags{
			Op:     imap.StoreFlagsDel,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagDeleted},
		}, nil).Close()
		if rollbackErr != nil {
			return nil, toolErrorf("Could not expunge message %d: %v (also failed to restore \\Deleted flag: %v)", uid, expungeErr, rollbackErr)
		}
		return nil, toolErrorf("Could not expunge message %d: %v", uid, expungeErr)
	}

	out := deleteMessageOutput{
		Deleted: true,
		Folder:  folder,
		UID:     uid,
	}
	out.set(mailbox)
	return out, nil
}

func folderArg(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "INBOX", nil
	}
	if err := validateMailbox(value, "folder"); err != nil {
		return "", err
	}
	return value, nil
}

func sameMailbox(a, b string) bool {
	if strings.EqualFold(a, "INBOX") && strings.EqualFold(b, "INBOX") {
		return true
	}
	return a == b
}

func uidArg(value int64) (uint32, error) {
	if value <= 0 || value > math.MaxUint32 {
		return 0, invalidParamsf("uid must be between 1 and 4294967295")
	}
	return uint32(value), nil
}

func parseSearchDate(value string) (time.Time, error) {
	parsed, err := time.Parse("2006-01-02", strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, invalidParamsf("Dates must use YYYY-MM-DD")
	}
	return time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC), nil
}

func allUIDSet() imap.UIDSet {
	var set imap.UIDSet
	set.AddRange(1, 0)
	return set
}

func parseHeaderBytes(raw []byte) message.Header {
	if len(raw) == 0 {
		return message.Header{}
	}
	entity, _ := message.Read(bytes.NewReader(raw))
	return messageHeaderFromEntity(entity)
}
