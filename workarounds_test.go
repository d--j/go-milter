package milter

import (
	"errors"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/d--j/go-milter/internal/wire"
	"github.com/d--j/go-milter/milterutil"
)

func TestStalwartWorkarounds_libmilterHeaders(t *testing.T) {
	t.Parallel()
	// Stalwart v1.1.0 and later handle header modifications like libmilter, so they get sent unchanged
	for _, in := range []*wire.Message{
		msg(wire.Code(wire.ActAddHeader), []byte("X-A\x00a\n\tb\x00")),
		msg(wire.Code(wire.ActInsertHeader), []byte("\x00\x00\x00\nX-A\x00a\n b\x00")),
		msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x00To\x00<a>,\n <b>\x00")),
	} {
		if got := stalwartWorkarounds(in, wire.CodeEOB, false); got != in {
			t.Errorf("stalwartWorkarounds(%v) = %v, want it unchanged", in, got)
		}
	}
	// the other workarounds still apply
	in := msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00"))
	want := msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00\x00"))
	if got := stalwartWorkarounds(in, wire.CodeEOB, false); !reflect.DeepEqual(got, want) {
		t.Errorf("stalwartWorkarounds(%v) = %v, want %v", in, got, want)
	}
}

func TestServerSession_applyMTAWorkarounds_version(t *testing.T) {
	t.Parallel()
	in := msg(wire.Code(wire.ActAddHeader), []byte("X-A\x00a\n\tb\x00"))
	tests := []struct {
		daemon  string
		rewrite bool
	}{
		{"", false},
		{"smtpd", false},
		{"Stalwart v1.0.3", true},
		{"Stalwart v1.2.2", false},
	}
	for _, tt := range tests {
		m := &serverSession{macros: newMacroStages(), currentCommand: wire.CodeEOB}
		m.macros.SetMacro(StageConnect, MacroDaemonName, tt.daemon)
		if got := m.applyMTAWorkarounds(in); (got != in) != tt.rewrite {
			t.Errorf("applyMTAWorkarounds() with %q rewrote the message: %v, want %v", tt.daemon, got != in, tt.rewrite)
		}
	}
}

func TestStalwartWorkarounds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		current wire.Code // wire.CodeEOB when zero
		msg     *wire.Message
		want    *wire.Message
	}{
		{"chgfrom without args", 0, msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00")), msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00\x00"))},
		{"chgfrom with args", 0, msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00SIZE=1\x00")), msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00SIZE=1\x00"))},
		{"add header folded", 0, msg(wire.Code(wire.ActAddHeader), []byte("X-A\x00a\n\tb\x00")), msg(wire.Code(wire.ActAddHeader), []byte("X-A\x00a\r\n\tb\x00"))},
		{"add header", 0, msg(wire.Code(wire.ActAddHeader), []byte("X-A\x00a\x00")), msg(wire.Code(wire.ActAddHeader), []byte("X-A\x00a\x00"))},
		// index 10 is a '\n' byte, it must not get changed
		{"insert header folded index 10", 0, msg(wire.Code(wire.ActInsertHeader), []byte("\x00\x00\x00\nX-A\x00a\n b\x00")), msg(wire.Code(wire.ActInsertHeader), []byte("\x00\x00\x00\nX-A\x00a\r\n b\x00"))},
		{"insert header index 10", 0, msg(wire.Code(wire.ActInsertHeader), []byte("\x00\x00\x00\nX-A\x00a\x00")), msg(wire.Code(wire.ActInsertHeader), []byte("\x00\x00\x00\nX-A\x00a\x00"))},
		{"change header folded", 0, msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x01To\x00<a>,\n <b>\x00")), msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x01To\x00<a>,\r\n <b>\x00"))},
		{"single line reply", 0, msg(wire.Code(wire.ActReplyCode), []byte("550 5.7.1 No\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 5.7.1 No\x00"))},
		{"single line reply with percent", 0, msg(wire.Code(wire.ActReplyCode), []byte("550 5.7.1 100%% No\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 5.7.1 100% No\x00"))},
		{"multi line reply", 0, msg(wire.Code(wire.ActReplyCode), []byte("550-5.7.1 We do not like you\r\n550 5.7.1 very much, please go away\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 5.7.1 We do not like you very much, please go away\x00"))},
		{"multi line reply without enhanced code", 0, msg(wire.Code(wire.ActReplyCode), []byte("550-We do not\r\n550-like you\r\n550 50%% of the time\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 We do not like you 50% of the time\x00"))},
		{"other code", 0, msg(wire.Code(wire.ActAccept), nil), msg(wire.Code(wire.ActAccept), nil)},
		{"change header index 0", 0, msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x00To\x00<a>\x00")), msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x01To\x00<a>\x00"))},
		{"change header index 0 folded", 0, msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x00To\x00<a>,\n <b>\x00")), msg(wire.Code(wire.ActChangeHeader), []byte("\x00\x00\x00\x01To\x00<a>,\r\n <b>\x00"))},
		{"progress at body", wire.CodeBody, msg(wire.Code(wire.ActProgress), nil), msg(wire.Code(wire.ActProgress), nil)},
		{"progress at end of body", wire.CodeEOB, msg(wire.Code(wire.ActProgress), nil), msg(wire.Code(wire.ActProgress), nil)},
		{"progress at mail from", wire.CodeMail, msg(wire.Code(wire.ActProgress), nil), nil},
		{"progress at rcpt to", wire.CodeRcpt, msg(wire.Code(wire.ActProgress), nil), nil},
		// 4.7.1 is not an enhanced code for a 5xx reply, FormatResponse does not repeat it
		{"multi line reply with LF", 0, msg(wire.Code(wire.ActReplyCode), []byte("550-a\n550 b\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 a b\x00"))},
		{"multi line reply with CR", 0, msg(wire.Code(wire.ActReplyCode), []byte("550-a\r550 b\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 a b\x00"))},
		{"multi line reply with wrong class", 0, msg(wire.Code(wire.ActReplyCode), []byte("550-4.7.1 a\r\n550 4.7.1 b\x00")), msg(wire.Code(wire.ActReplyCode), []byte("550 4.7.1 a 4.7.1 b\x00"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			orig := append([]byte(nil), tt.msg.Data...)
			current := tt.current
			if current == 0 {
				current = wire.CodeEOB
			}
			got := stalwartWorkarounds(tt.msg, current, true)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("stalwartWorkarounds() = %v, want %v", got, tt.want)
			}
			if !reflect.DeepEqual(orig, tt.msg.Data) && !(len(orig) == 0 && len(tt.msg.Data) == 0) {
				t.Errorf("stalwartWorkarounds() modified its input: %q", tt.msg.Data)
			}
		})
	}
}

func TestServerSession_applyMTAWorkarounds(t *testing.T) {
	t.Parallel()
	chgFrom := msg(wire.Code(wire.ActChangeFrom), []byte("<a@example.com>\x00"))
	tests := []struct {
		name   string
		daemon string
		want   []byte
	}{
		{"no daemon name", "", []byte("<a@example.com>\x00")},
		{"postfix", "smtpd", []byte("<a@example.com>\x00")},
		{"stalwart", "Stalwart v1.0.3", []byte("<a@example.com>\x00\x00")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &serverSession{macros: newMacroStages()}
			if tt.daemon != "" {
				m.macros.SetMacro(StageConnect, MacroDaemonName, tt.daemon)
			}
			if got := m.applyMTAWorkarounds(chgFrom); !reflect.DeepEqual(got.Data, tt.want) {
				t.Errorf("applyMTAWorkarounds() = %q, want %q", got.Data, tt.want)
			}
		})
	}
	if got := (&serverSession{}).applyMTAWorkarounds(chgFrom); got != chgFrom {
		t.Errorf("applyMTAWorkarounds() without macros = %v, want unchanged", got)
	}
}

func TestStalwartReply_LongReason(t *testing.T) {
	t.Parallel()
	words := strings.Repeat("abcdefghij", 200)
	resp, err := milterutil.FormatResponse(550, "5.7.1 "+words)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(resp, "\r\n") < 2 {
		t.Fatalf("expected FormatResponse to split the reply: %q", resp)
	}
	got, ok := stalwartReply([]byte(resp + "\x00"))
	if !ok {
		t.Fatal("stalwartReply() did not rewrite the reply")
	}
	text := strings.TrimSuffix(string(got), "\x00")
	if len(text) > 4+milterutil.DefaultMaximumLineLength {
		t.Errorf("stalwartReply() reply is %d bytes long", len(text))
	}
	if want := "550 5.7.1 " + words; !strings.HasPrefix(want, text) {
		t.Errorf("stalwartReply() = %q, want a prefix of %q", text, want)
	}
}

// failingConn fails every write, to detect that nothing gets written.
type failingConn struct {
	net.Conn
	writes int
}

func (c *failingConn) Write(_ []byte) (int, error) {
	c.writes++
	return 0, errors.New("write")
}

func (c *failingConn) SetWriteDeadline(_ time.Time) error {
	return nil
}

func TestServerSession_writePacket_dropsProgressForStalwart(t *testing.T) {
	t.Parallel()
	conn := &failingConn{}
	m := &serverSession{server: NewServer(WithMilter(func() Milter { return NoOpMilter{} })), conn: conn, macros: newMacroStages(), currentCommand: wire.CodeMail}
	m.macros.SetMacro(StageConnect, MacroDaemonName, "Stalwart v1.0.3")
	if err := m.writePacket(msg(wire.Code(wire.ActProgress), nil)); err != nil {
		t.Fatalf("writePacket() = %v, want nil", err)
	}
	if conn.writes != 0 {
		t.Fatalf("writePacket() wrote %d times, want 0", conn.writes)
	}
	// other packets still get written
	if err := m.writePacket(msg(wire.Code(wire.ActContinue), nil)); err == nil || conn.writes == 0 {
		t.Fatalf("writePacket() = %v with %d writes, want a write error", err, conn.writes)
	}
}

func TestStalwartWorkarounds_shortHeaderData(t *testing.T) {
	t.Parallel()
	for _, code := range []wire.Code{wire.Code(wire.ActInsertHeader), wire.Code(wire.ActChangeHeader)} {
		in := msg(code, []byte("\x00\x00"))
		if got := stalwartWorkarounds(in, wire.CodeEOB, true); got != in {
			t.Errorf("stalwartWorkarounds(%c with 2 bytes) = %v, want it unchanged", code, got)
		}
	}
}

func TestStalwartReply(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		in     string
		want   string
		wantOk bool
	}{
		{"single line", "550 5.7.1 No\x00", "", false},
		{"invalid code with percent", "55x 100%%\x00", "", false},
		{"invalid code multi line", "abc-x\r\nabc y\x00", "", false},
		{"multi line", "550-5.7.1 a\r\n550 5.7.1 b\x00", "550 5.7.1 a b\x00", true},
	}
	for _, tt := range tests {
		got, ok := stalwartReply([]byte(tt.in))
		if ok != tt.wantOk || string(got) != tt.want {
			t.Errorf("stalwartReply(%q) = %q, %v, want %q, %v", tt.in, got, ok, tt.want, tt.wantOk)
		}
	}
}

func TestStalwartReply_LongReasonCutAtRuneStart(t *testing.T) {
	t.Parallel()
	words := strings.Repeat("€", 1000) // 3 bytes per rune
	resp, err := milterutil.FormatResponse(550, "5.7.1 "+words)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := stalwartReply([]byte(resp + "\x00"))
	if !ok {
		t.Fatal("stalwartReply() did not rewrite the reply")
	}
	text := strings.TrimSuffix(string(got), "\x00")
	if len(text) > 4+milterutil.DefaultMaximumLineLength {
		t.Errorf("stalwartReply() reply is %d bytes long", len(text))
	}
	if !utf8.ValidString(text) {
		t.Errorf("stalwartReply() cut a rune: %q", text[len(text)-5:])
	}
	if want := "550 5.7.1 " + words; !strings.HasPrefix(want, text) {
		t.Errorf("stalwartReply() = %q…, want a prefix of %q…", text[:20], want[:20])
	}
}
