package emailmcp

import (
	"io"
	"testing"
	"time"
)

type testLiteral struct {
	data []byte
	pos  int
	size int64
}

func (l *testLiteral) Read(p []byte) (int, error) {
	if l.pos >= len(l.data) {
		return 0, io.EOF
	}
	n := copy(p, l.data[l.pos:])
	l.pos += n
	return n, nil
}

func (l *testLiteral) Size() int64 { return l.size }

func TestReadLimitedLiteral(t *testing.T) {
	lit := &testLiteral{data: []byte("hello"), size: 5}
	data, tooLarge, err := readLimitedLiteral(lit, 10)
	if err != nil || tooLarge || string(data) != "hello" {
		t.Fatalf("within limit: data=%q tooLarge=%v err=%v", data, tooLarge, err)
	}

	lit = &testLiteral{data: []byte("0123456789"), size: 10}
	data, tooLarge, err = readLimitedLiteral(lit, 5)
	if err != nil || !tooLarge || data != nil || lit.pos != len(lit.data) {
		t.Fatalf("oversized literal: data=%q tooLarge=%v err=%v pos=%d", data, tooLarge, err, lit.pos)
	}

	lit = &testLiteral{data: []byte("0123456789"), size: 2}
	data, tooLarge, err = readLimitedLiteral(lit, 5)
	if err != nil || !tooLarge || data != nil || lit.pos != len(lit.data) {
		t.Fatalf("lying size literal: data=%q tooLarge=%v err=%v pos=%d", data, tooLarge, err, lit.pos)
	}
}

func TestDeadlineConnDoesNotClearDeadline(t *testing.T) {
	c := deadlineConn{timeout: time.Second}
	if got := c.capDeadline(time.Time{}); got.IsZero() {
		t.Fatal("zero deadline must be capped to a positive timeout")
	}

	past := time.Now().Add(-time.Second)
	if got := c.capDeadline(past); !got.Equal(past) {
		t.Fatalf("earlier deadline changed: got %v, want %v", got, past)
	}

	hard := time.Now().Add(100 * time.Millisecond)
	c.hardDeadline = hard
	if got := c.capDeadline(time.Now().Add(time.Hour)); !got.Equal(hard) {
		t.Fatalf("hard deadline not enforced: got %v, want %v", got, hard)
	}
}

func TestFolderArgAndSameMailbox(t *testing.T) {
	if got, err := folderArg("   "); err != nil || got != "INBOX" {
		t.Fatalf("folderArg blank = %q, %v", got, err)
	}
	if !sameMailbox("inbox", "INBOX") {
		t.Fatal("INBOX comparison should be case-insensitive")
	}
	if sameMailbox("Archive", "archive") {
		t.Fatal("non-INBOX mailbox comparison should be case-sensitive")
	}
}
