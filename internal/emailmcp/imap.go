package emailmcp

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dergeberl/email-mcp/internal/config"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
)

var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// nonPublicIPv6Prefixes contains IPv6 ranges that must not be reached through a
// user-supplied IMAP host. This includes transition/translation prefixes that
// can embed or route to IPv4 addresses.
var nonPublicIPv6Prefixes = []netip.Prefix{
	netip.MustParsePrefix("::/96"),          // unspecified, loopback, IPv4-compatible
	netip.MustParsePrefix("::ffff:0:0/96"),  // IPv4-mapped
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"), // local-use NAT64
	netip.MustParsePrefix("100::/64"),       // discard-only
	netip.MustParsePrefix("2001::/32"),      // Teredo
	netip.MustParsePrefix("2001:db8::/32"),  // documentation
	netip.MustParsePrefix("2002::/16"),      // 6to4
	netip.MustParsePrefix("fc00::/7"),       // unique-local
	netip.MustParsePrefix("fe80::/10"),      // link-local
	netip.MustParsePrefix("fec0::/10"),      // site-local
	netip.MustParsePrefix("ff00::/8"),       // multicast
}

type credentials struct {
	host      string
	port      int
	user      string
	password  string
	addresses []netip.Addr
}

func resolveCredentials(ctx context.Context, headers http.Header, cfg config.Config) (credentials, error) {
	host, err := requireHeader(headers, headerIMAPHost)
	if err != nil {
		return credentials{}, err
	}
	portRaw, err := requireHeader(headers, headerIMAPPort)
	if err != nil {
		return credentials{}, err
	}
	port, err := strconv.Atoi(portRaw)
	if err != nil {
		return credentials{}, toolErrorf("IMAP port must be a number, usually 993 or 143")
	}
	if port != 143 && port != 993 {
		return credentials{}, toolErrorf("IMAP port must be 143 (STARTTLS) or 993 (SSL/TLS)")
	}

	_, addresses, err := validateHost(ctx, host, cfg)
	if err != nil {
		return credentials{}, err
	}

	user, err := requireHeader(headers, headerIMAPUser)
	if err != nil {
		return credentials{}, err
	}
	password, err := requirePassword(headers)
	if err != nil {
		return credentials{}, err
	}
	return credentials{
		host:      host,
		port:      port,
		user:      user,
		password:  password,
		addresses: addresses,
	}, nil
}

func validateHost(ctx context.Context, host string, cfg config.Config) (bool, []netip.Addr, error) {
	host = strings.TrimSpace(host)
	if _, err := netip.ParseAddr(host); err != nil {
		if len(host) > 253 || !hostnamePattern.MatchString(host) {
			return false, nil, toolErrorf("Invalid %s", headerIMAPHost)
		}
	}

	_, allowed := cfg.AllowedHosts[strings.ToLower(host)]
	if len(cfg.AllowedHosts) > 0 && !allowed {
		return false, nil, toolErrorf("IMAP host %q is not allowed", host)
	}

	ctx, cancel := context.WithTimeout(ctx, cfg.IMAPTimeout)
	defer cancel()

	var addresses []netip.Addr
	if addr, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{addr}
	} else {
		resolved, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(resolved) == 0 {
			return false, nil, toolErrorf("Could not resolve IMAP host %q", host)
		}
		addresses = resolved
	}

	seen := make(map[netip.Addr]struct{}, len(addresses))
	unique := make([]netip.Addr, 0, len(addresses))
	for _, addr := range addresses {
		addr = addr.Unmap().WithZone("")
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		if !allowed && !isPublicAddr(addr) {
			return false, nil, toolErrorf("IMAP host %q resolves to a disallowed address", host)
		}
		unique = append(unique, addr)
	}
	if len(unique) == 0 {
		return false, nil, toolErrorf("Could not resolve IMAP host %q", host)
	}
	return allowed, unique, nil
}

func isPublicAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	if addr.Is4() {
		ip4 := addr.As4()
		return isPublicIPv4(ip4)
	}
	if addr.Is6() {
		ip6 := addr.As16()
		// Unmap IPv4-mapped addresses that remain after earlier handling.
		if addr.Is4In6() {
			return isPublicIPv4([4]byte{ip6[12], ip6[13], ip6[14], ip6[15]})
		}
		return isPublicIPv6(ip6)
	}
	return false
}

func isPublicIPv4(ip [4]byte) bool {
	// Deny special-purpose ranges that must not be reached through a
	// user-supplied IMAP host.
	switch {
	case ip[0] == 0:
		return false
	case ip[0] == 10:
		return false
	case ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127:
		return false
	case ip[0] == 127:
		return false
	case ip[0] == 169 && ip[1] == 254:
		return false
	case ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31:
		return false
	case ip[0] == 192 && ip[1] == 0 && ip[2] == 0:
		return false
	case ip[0] == 192 && ip[1] == 0 && ip[2] == 2:
		return false
	case ip[0] == 192 && ip[1] == 168:
		return false
	case ip[0] == 198 && (ip[1] == 18 || ip[1] == 19):
		return false
	case ip[0] == 198 && ip[1] == 51 && ip[2] == 100:
		return false
	case ip[0] == 203 && ip[1] == 0 && ip[2] == 113:
		return false
	case ip[0] >= 224:
		return false
	}
	return true
}

func isPublicIPv6(ip [16]byte) bool {
	addr := netip.AddrFrom16(ip)
	for _, prefix := range nonPublicIPv6Prefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// deadlineConn caps read and write deadlines so the IMAP timeout also applies
// to individual protocol reads and writes, not only the TCP connection.
type deadlineConn struct {
	net.Conn
	timeout      time.Duration
	hardDeadline time.Time
}

func (c deadlineConn) capDeadline(t time.Time) time.Time {
	limit := c.hardDeadline
	if c.timeout > 0 {
		soft := time.Now().Add(c.timeout)
		if limit.IsZero() || soft.Before(limit) {
			limit = soft
		}
	}
	if limit.IsZero() {
		return t
	}
	if t.IsZero() || t.After(limit) {
		return limit
	}
	return t
}

func (c deadlineConn) SetDeadline(t time.Time) error {
	return c.Conn.SetDeadline(c.capDeadline(t))
}

func (c deadlineConn) SetReadDeadline(t time.Time) error {
	return c.Conn.SetReadDeadline(c.capDeadline(t))
}

func (c deadlineConn) SetWriteDeadline(t time.Time) error {
	return c.Conn.SetWriteDeadline(c.capDeadline(t))
}

func connectIMAP(ctx context.Context, headers http.Header, cfg config.Config) (*imapclient.Client, func(), error) {
	creds, err := resolveCredentials(ctx, headers, cfg)
	if err != nil {
		return nil, nil, err
	}

	tlsConfig := &tls.Config{
		ServerName: creds.host,
		MinVersion: tls.VersionTLS12,
	}
	options := &imapclient.Options{
		TLSConfig: tlsConfig,
		WordDecoder: &mime.WordDecoder{
			CharsetReader: charset.Reader,
		},
	}

	hardDeadline, _ := ctx.Deadline()
	dialer := &net.Dialer{Timeout: cfg.IMAPTimeout}
	var conn net.Conn
	var lastErr error
	for _, addr := range creds.addresses {
		if err := ctx.Err(); err != nil {
			lastErr = err
			break
		}
		dialCtx, cancel := context.WithTimeout(ctx, cfg.IMAPTimeout)
		target := net.JoinHostPort(addr.String(), strconv.Itoa(creds.port))
		raw, err := dialer.DialContext(dialCtx, "tcp", target)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		dialConn := deadlineConn{Conn: raw, timeout: cfg.IMAPTimeout, hardDeadline: hardDeadline}
		if err := dialConn.SetDeadline(time.Now().Add(cfg.IMAPTimeout)); err != nil {
			_ = raw.Close()
			lastErr = err
			continue
		}
		conn = dialConn
		break
	}
	if conn == nil {
		if lastErr == nil {
			lastErr = fmt.Errorf("no IMAP addresses available")
		}
		return nil, nil, toolErrorf("Could not connect to IMAP server %s:%d: %v", creds.host, creds.port, lastErr)
	}

	var client *imapclient.Client
	if creds.port == 143 {
		client, err = imapclient.NewStartTLS(conn, options)
		if err != nil {
			_ = conn.Close()
			return nil, nil, toolErrorf("Could not connect to IMAP server %s:%d: %v", creds.host, creds.port, err)
		}
	} else {
		tlsConn := tls.Client(conn, tlsConfig)
		handshakeCtx, cancel := context.WithTimeout(ctx, cfg.IMAPTimeout)
		err = tlsConn.HandshakeContext(handshakeCtx)
		cancel()
		if err != nil {
			_ = tlsConn.Close()
			return nil, nil, toolErrorf("Could not connect to IMAP server %s:%d: %v", creds.host, creds.port, err)
		}
		client = imapclient.New(tlsConn, options)
	}

	if err := client.WaitGreeting(); err != nil {
		closeClient(client)
		return nil, nil, toolErrorf("IMAP connection/login failed: %v", err)
	}
	if err := client.Login(creds.user, creds.password).Wait(); err != nil {
		closeClient(client)
		return nil, nil, toolErrorf("IMAP connection/login failed: %v", err)
	}

	stop := context.AfterFunc(ctx, func() {
		_ = client.Close()
	})
	return client, func() { stop() }, nil
}

func closeClient(client *imapclient.Client) {
	if client == nil {
		return
	}
	_ = client.Logout().Wait()
	_ = client.Close()
}

func logout(client *imapclient.Client, stop func()) {
	if stop != nil {
		stop()
	}
	closeClient(client)
}

// readLimitedLiteral buffers at most limit bytes from an IMAP literal. If the
// literal is larger than limit, it is drained without being buffered.
func readLimitedLiteral(lit imap.LiteralReader, limit int64) (data []byte, tooLarge bool, err error) {
	if lit == nil {
		return nil, false, nil
	}
	drain := func() {
		_, _ = io.Copy(io.Discard, lit)
	}
	if lit.Size() > limit {
		drain()
		return nil, true, nil
	}
	readLimit := limit + 1
	if limit == math.MaxInt64 {
		readLimit = limit
	}
	b, err := io.ReadAll(io.LimitReader(lit, readLimit))
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) > limit {
		drain()
		return nil, true, nil
	}
	return b, false, nil
}

func validateMailbox(value, field string) error {
	if containsInvalidHeaderChars(value) {
		return invalidParamsf("%s contains invalid control characters", field)
	}
	return nil
}

func selectFolder(client *imapclient.Client, folder string, readOnly bool) error {
	if err := validateMailbox(folder, "folder"); err != nil {
		return err
	}
	var options *imap.SelectOptions
	if readOnly {
		options = &imap.SelectOptions{ReadOnly: true}
	}
	if _, err := client.Select(folder, options).Wait(); err != nil {
		return toolErrorf("Could not open folder %q: %v", folder, err)
	}
	return nil
}

func listFolderData(client *imapclient.Client) ([]*imap.ListData, error) {
	folders, err := client.List("", "*", nil).Collect()
	if err != nil {
		return nil, toolErrorf("Could not list mailboxes: %v", err)
	}
	if folders == nil {
		folders = []*imap.ListData{}
	}
	return folders, nil
}

func findDraftsFolder(client *imapclient.Client) (string, error) {
	folders, err := listFolderData(client)
	if err != nil {
		return "", err
	}
	for _, folder := range folders {
		for _, attr := range folder.Attrs {
			if strings.EqualFold(string(attr), string(imap.MailboxAttrDrafts)) {
				return folder.Mailbox, nil
			}
		}
	}
	for _, folder := range folders {
		switch strings.ToLower(folder.Mailbox) {
		case "drafts", "inbox.drafts", "draft":
			return folder.Mailbox, nil
		}
	}
	return "", toolErrorf("Could not find a Drafts folder in the IMAP account")
}

func messageExists(client *imapclient.Client, uid uint32) (bool, error) {
	messages, err := client.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{UID: true}).Collect()
	if err != nil {
		return false, toolErrorf("Could not fetch message %d: %v", uid, err)
	}
	for _, message := range messages {
		if message.UID == imap.UID(uid) {
			return true, nil
		}
	}
	return false, nil
}

func flagsToStrings(flags []imap.Flag) []string {
	out := make([]string, 0, len(flags))
	for _, flag := range flags {
		out = append(out, string(flag))
	}
	return out
}
