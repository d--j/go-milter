package milter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/d--j/go-milter/internal/wire"
	"github.com/emersion/go-message/textproto"
)

type mockModifier struct {
	version  uint32
	protocol OptProtocol
}

func (m *mockModifier) Get(name MacroName) string {
	return ""
}

func (m *mockModifier) GetEx(name MacroName) (value string, ok bool) {
	return "", false
}

func (m *mockModifier) Version() uint32 {
	return m.version
}

func (m *mockModifier) Protocol() OptProtocol {
	return m.protocol
}

func (m *mockModifier) Actions() OptAction {
	return AllClientSupportedActionMasks
}

func (m *mockModifier) MaxDataSize() DataSize {
	return DataSize64K
}

func (m *mockModifier) MilterId() uint64 {
	return 0
}

func (m *mockModifier) AddRecipient(r string, esmtpArgs string) error {
	panic("not implemented")
}

func (m *mockModifier) DeleteRecipient(r string) error {
	panic("not implemented")
}

func (m *mockModifier) ReplaceBodyRawChunk(chunk []byte) error {
	panic("not implemented")
}

func (m *mockModifier) ReplaceBody(r io.Reader) error {
	panic("not implemented")
}

func (m *mockModifier) Quarantine(reason string) error {
	panic("not implemented")
}

func (m *mockModifier) AddHeader(name, value string) error {
	panic("not implemented")
}

func (m *mockModifier) ChangeHeader(index int, name, value string) error {
	panic("not implemented")
}

func (m *mockModifier) InsertHeader(index int, name, value string) error {
	panic("not implemented")
}

func (m *mockModifier) ChangeFrom(value string, esmtpArgs string) error {
	panic("not implemented")
}

func (m *mockModifier) Progress() error {
	panic("not implemented")
}

var _ Modifier = (*mockModifier)(nil)

func TestNoOpMilter(t *testing.T) {
	t.Parallel()
	asset := func(resp *Response, err error, act wire.ActionCode) {
		t.Helper()
		if resp.Response().Code != wire.Code(act) {
			t.Fatalf("NoOpMilter response is not %c: %+v", act, resp)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	assetContinue := func(resp *Response, err error) {
		t.Helper()
		asset(resp, err, wire.ActContinue)
	}
	assetAccept := func(resp *Response, err error) {
		t.Helper()
		asset(resp, err, wire.ActAccept)
	}
	m := NoOpMilter{}
	mod := &mockModifier{version: 2, protocol: 0}
	assetContinue(m.Connect("", "", 0, "", mod))
	assetContinue(m.Helo("", mod))
	assetContinue(m.MailFrom("", "", mod))
	assetContinue(m.RcptTo("", "", mod))
	assetContinue(m.Unknown("", mod))
	assetContinue(m.Data(mod))
	assetContinue(m.Header("", "", mod))
	assetContinue(m.Headers(mod))
	assetContinue(m.BodyChunk(nil, mod))
	assetAccept(m.EndOfMessage(mod))
	m.Cleanup(mod)
}

func TestNoOpMilterV6(t *testing.T) {
	t.Parallel()
	asset := func(resp *Response, err error, act wire.ActionCode) {
		t.Helper()
		if resp.Response().Code != wire.Code(act) {
			t.Fatalf("NoOpMilter response is not %c: %+v", act, resp)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	assetContinue := func(resp *Response, err error) {
		t.Helper()
		asset(resp, err, wire.ActContinue)
	}
	assetSkip := func(resp *Response, err error) {
		t.Helper()
		asset(resp, err, wire.ActSkip)
	}
	assetAccept := func(resp *Response, err error) {
		t.Helper()
		asset(resp, err, wire.ActAccept)
	}
	m := NoOpMilter{}
	mod := &mockModifier{version: 6, protocol: OptSkip}
	assetContinue(m.Connect("", "", 0, "", mod))
	assetContinue(m.Helo("", mod))
	assetContinue(m.MailFrom("", "", mod))
	assetSkip(m.RcptTo("", "", mod))
	assetContinue(m.Unknown("", mod))
	assetContinue(m.Data(mod))
	assetSkip(m.Header("", "", mod))
	assetContinue(m.Headers(mod))
	assetSkip(m.BodyChunk(nil, mod))
	assetAccept(m.EndOfMessage(mod))
	m.Cleanup(mod)
}

func TestServer_NoOpMilter(t *testing.T) {
	t.Parallel()
	assert := func(act *Action, err error, expectedCode ActionType) {
		t.Helper()
		if err != nil {
			t.Fatalf("got err: %v", err)
		}
		if act == nil {
			t.Fatal("act is nil")
		}
		if act.Type != expectedCode {
			t.Fatalf("got action: %+v expected action code %c", act, expectedCode)
		}
	}
	assertContinue := func(act *Action, err error) {
		t.Helper()
		assert(act, err, ActionContinue)
	}
	assertEnd := func(mActions []ModifyAction, act *Action, err error) {
		t.Helper()
		assert(act, err, ActionAccept)
		if len(mActions) > 0 {
			t.Fatalf("milter returned ModifyActions: %+v", mActions)
		}
	}
	macros := NewMacroBag()
	w := newServerClient(t, macros, []Option{WithMilter(func() Milter {
		return NoOpMilter{}
	})}, nil)
	t.Cleanup(w.Cleanup)
	macros.Set(MacroMTAFQDN, "localhost.local")
	macros.Set(MacroTlsVersion, "TLS1.3")
	macros.Set(MacroAuthType, "plain")
	macros.Set(MacroRcptMailer, "smtp")
	macros.Set(MacroQueueId, "123")
	assertContinue(w.session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"))
	assertContinue(w.session.Helo("localhost"))
	assertContinue(w.session.Mail("", ""))
	assertContinue(w.session.Rcpt("", ""))
	assertContinue(w.session.Rcpt("", ""))
	if err := w.session.Abort(nil); err != nil {
		t.Fatal(err)
	}
	if err := w.session.Abort(nil); err != nil {
		t.Fatal(err)
	}
	assertContinue(w.session.Mail("", ""))
	assertContinue(w.session.Rcpt("", ""))
	assertContinue(w.session.Rcpt("", ""))
	hdrs := textproto.Header{}
	hdrs.Add("From", "Mailer Daemon <>")
	assertContinue(w.session.Header(hdrs))
	assertEnd(w.session.BodyReadFrom(bytes.NewReader([]byte("test\ntest\n"))))

	if err := w.session.Reset(nil); err != nil {
		t.Fatal(err)
	}

	assertContinue(w.session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"))
	assertContinue(w.session.Helo("localhost"))
	assertContinue(w.session.Mail("", ""))
	assertContinue(w.session.Rcpt("", ""))
	assertContinue(w.session.DataStart())
	assertContinue(w.session.HeaderField("From", "<>", nil))
	assertContinue(w.session.HeaderField("To", "<>", nil))
	assertContinue(w.session.HeaderEnd())
	assertContinue(w.session.BodyChunk([]byte("test\n")))
	assertContinue(w.session.BodyChunk([]byte("test\n")))
	assertEnd(w.session.End())
	if err := w.server.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestServer_Shutdown(t *testing.T) {
	t.Parallel()
	type args struct {
		mod func(wrap *serverClientWrap)
		ctx func() (context.Context, context.CancelFunc)
	}
	oneSecCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), time.Second)
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{"active", args{func(wrap *serverClientWrap) {
			// newServerClient opens a session
		}, oneSecCtx}, true},
		{"idle", args{func(wrap *serverClientWrap) {
			_ = wrap.session.Close()
			time.Sleep(time.Millisecond * 100)
		}, oneSecCtx}, false},
		{"graceful", args{func(w *serverClientWrap) {
			w.bgDone = make(chan struct{})
			go func() {
				defer close(w.bgDone)
				if _, err := w.session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"); err != nil {
					return
				}
				if _, err := w.session.Helo("localhost"); err != nil {
					return
				}
				if _, err := w.session.Mail("", ""); err != nil {
					return
				}
				if _, err := w.session.Rcpt("", ""); err != nil {
					return
				}
				if _, err := w.session.DataStart(); err != nil {
					return
				}
				if _, err := w.session.HeaderField("From", "<>", nil); err != nil {
					return
				}
				if _, err := w.session.HeaderField("To", "<>", nil); err != nil {
					return
				}
				if _, err := w.session.HeaderEnd(); err != nil {
					return
				}
				if _, err := w.session.BodyChunk([]byte("test\n")); err != nil {
					return
				}
				if _, _, err := w.session.End(); err != nil {
					return
				}
				if err := w.session.Close(); err != nil {
					return
				}
			}()
		}, oneSecCtx}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newServerClient(t, NewMacroBag(), []Option{WithMilter(func() Milter {
				return NoOpMilter{}
			})}, nil)
			t.Cleanup(w.Cleanup)
			tt.args.mod(&w)
			ctx, cancel := tt.args.ctx()
			defer cancel()
			if err := w.server.Shutdown(ctx); (err != nil) != tt.wantErr {
				t.Errorf("Shutdown() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

type dummyDialer struct {
}

func (d *dummyDialer) Dial(network, address string) (net.Conn, error) {
	return nil, nil
}

func TestNewServerPanic(t *testing.T) {
	type args struct {
		opts []Option
	}
	tests := []struct {
		name string
		args args
	}{
		{"missing milter function", args{opts: []Option{WithDynamicMilter(nil)}}},
		{"wrong version", args{opts: []Option{WithMilter(nil), WithMaximumVersion(99)}}},
		{"with dialer", args{opts: []Option{WithMilter(nil), WithDialer(&dummyDialer{})}}},
		{"with offered max data", args{opts: []Option{WithMilter(nil), WithOfferedMaxData(DataSize1M)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil {
					t.Errorf("NewServer() did not panic")
				}
			}()
			NewServer(tt.args.opts...)
		})
	}
}

func TestServer_MilterCount(t *testing.T) {
	s := &Server{}
	s.milterCount.Store(1)
	if got := s.MilterCount(); got != 1 {
		t.Errorf("MilterCount() = %d, want %d", got, 1)
	}
}

type stagePanicMilter struct {
	NoOpMilter
	panicAt string
}

func (m *stagePanicMilter) NewConnection(mod Modifier) error {
	if m.panicAt == "NewConnection" {
		panic("panic in NewConnection")
	}
	return nil
}

func (m *stagePanicMilter) Connect(host string, family string, port uint16, addr string, mod Modifier) (*Response, error) {
	if m.panicAt == "Connect" {
		panic("panic in Connect")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) Helo(name string, mod Modifier) (*Response, error) {
	if m.panicAt == "Helo" {
		panic("panic in Helo")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) MailFrom(from string, esmtpArgs string, mod Modifier) (*Response, error) {
	if m.panicAt == "MailFrom" {
		panic("panic in MailFrom")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) RcptTo(rcptTo string, esmtpArgs string, mod Modifier) (*Response, error) {
	if m.panicAt == "RcptTo" {
		panic("panic in RcptTo")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) Header(name string, value string, mod Modifier) (*Response, error) {
	if m.panicAt == "Header" {
		panic("panic in Header")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) Headers(mod Modifier) (*Response, error) {
	if m.panicAt == "Headers" {
		panic("panic in Headers")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) BodyChunk(chunk []byte, mod Modifier) (*Response, error) {
	if m.panicAt == "BodyChunk" {
		panic("panic in BodyChunk")
	}
	return RespContinue, nil
}

func (m *stagePanicMilter) EndOfMessage(mod Modifier) (*Response, error) {
	if m.panicAt == "EndOfMessage" {
		panic("panic in EndOfMessage")
	}
	return RespAccept, nil
}

func (m *stagePanicMilter) Abort(mod Modifier) error {
	if m.panicAt == "Abort" {
		panic("panic in Abort")
	}
	return nil
}

func (m *stagePanicMilter) Cleanup(mod Modifier) {
	if m.panicAt == "Cleanup" {
		panic("panic in Cleanup")
	}
}

func TestServer_PanicRecovery(t *testing.T) {
	stages := []string{
		"newMilter",
		"NewConnection",
		"Connect",
		"Helo",
		"MailFrom",
		"RcptTo",
		"Header",
		"Headers",
		"BodyChunk",
		"EndOfMessage",
		"Abort",
		"Cleanup",
	}

	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			currentPanic := stage
			warningChan := make(chan string, 10)
			origLogWarning := LogWarning
			LogWarning = func(format string, v ...any) {
				warningChan <- fmt.Sprintf(format, v...)
			}
			defer func() {
				LogWarning = origLogWarning
			}()

			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()

			server := NewServer(
				WithDynamicMilter(func(version uint32, action OptAction, protocol OptProtocol, maxData DataSize) Milter {
					if currentPanic == "newMilter" {
						panic("panic in newMilter")
					}
					return &stagePanicMilter{panicAt: currentPanic}
				}),
			)

			go func() {
				_ = server.Serve(ln)
			}()
			defer server.Close()

			client := NewClient("tcp", ln.Addr().String())
			session, err := client.Session(nil)
			if err == nil {
				runSession := func() error {
					if _, err := session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"); err != nil {
						return err
					}
					if _, err := session.Helo("localhost"); err != nil {
						return err
					}
					if _, err := session.Mail("sender@example.com", ""); err != nil {
						return err
					}
					if _, err := session.Rcpt("rcpt@example.com", ""); err != nil {
						return err
					}
					if stage == "Abort" {
						return session.Abort(nil)
					}
					if _, err := session.DataStart(); err != nil {
						return err
					}
					if _, err := session.HeaderField("Subject", "Test", nil); err != nil {
						return err
					}
					if _, err := session.HeaderEnd(); err != nil {
						return err
					}
					if _, _, err := session.BodyReadFrom(bytes.NewReader([]byte("test\n"))); err != nil {
						return err
					}
					return session.Close()
				}
				_ = runSession()
			}

			var warningMsg string
			select {
			case warningMsg = <-warningChan:
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for panic warning log")
			}

			if !strings.Contains(warningMsg, "panic in milter session") {
				t.Fatalf("expected panic warning log, got %q", warningMsg)
			}

			// Verify server is still functional: new session succeeds
			currentPanic = ""
			session2, err := client.Session(nil)
			if err != nil {
				t.Fatalf("new session after panic failed to connect: %v", err)
			}
			if _, err := session2.Conn("localhost", FamilyInet, 2525, "127.0.0.1"); err != nil {
				t.Fatalf("session2 Conn failed: %v", err)
			}
			if _, err := session2.Helo("localhost"); err != nil {
				t.Fatalf("session2 Helo failed: %v", err)
			}
			if _, err := session2.Mail("sender@example.com", ""); err != nil {
				t.Fatalf("session2 Mail failed: %v", err)
			}
			if _, err := session2.Rcpt("rcpt@example.com", ""); err != nil {
				t.Fatalf("session2 Rcpt failed: %v", err)
			}
			if _, err := session2.DataStart(); err != nil {
				t.Fatalf("session2 DataStart failed: %v", err)
			}
			if _, err := session2.HeaderField("Subject", "Test", nil); err != nil {
				t.Fatalf("session2 HeaderField failed: %v", err)
			}
			if _, err := session2.HeaderEnd(); err != nil {
				t.Fatalf("session2 HeaderEnd failed: %v", err)
			}
			if _, _, err := session2.BodyReadFrom(bytes.NewReader([]byte("test\n"))); err != nil {
				t.Fatalf("session2 BodyReadFrom failed: %v", err)
			}
			if err := session2.Close(); err != nil {
				t.Fatalf("session2 Close failed: %v", err)
			}

			// Verify shutdown succeeds gracefully
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil {
				t.Fatalf("server.Shutdown failed after recovered panic: %v", err)
			}
		})
	}
}

func TestServer_OnPanicCallback(t *testing.T) {
	warningChan := make(chan string, 10)
	origLogWarning := LogWarning
	LogWarning = func(format string, v ...any) {
		warningChan <- fmt.Sprintf(format, v...)
	}
	defer func() {
		LogWarning = origLogWarning
	}()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	panicChan := make(chan any, 1)
	server := NewServer(
		WithMilter(func() Milter {
			return &stagePanicMilter{panicAt: "Helo"}
		}),
		WithOnPanic(func(v any) {
			panicChan <- v
		}),
	)
	go func() {
		_ = server.Serve(ln)
	}()
	defer server.Close()

	client := NewClient("tcp", ln.Addr().String())
	session, err := client.Session(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	_, _ = session.Helo("localhost")
	_ = session.Close()

	select {
	case v := <-panicChan:
		if v != "panic in Helo" {
			t.Fatalf("onPanicCallback got %v, want %q", v, "panic in Helo")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for onPanicCallback")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("server.Shutdown failed after recovered panic: %v", err)
	}

	LogWarning = origLogWarning
	close(warningChan)
	for msg := range warningChan {
		if strings.Contains(msg, "panic") {
			t.Fatalf("LogWarning should not be called when onPanicCallback is set, got %q", msg)
		}
	}
}

// scriptedListener returns the errors in errs from Accept, then real connections of ln.
type scriptedListener struct {
	net.Listener
	mu      sync.Mutex
	errs    []error
	accepts int
}

func (l *scriptedListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	l.accepts++
	if len(l.errs) > 0 {
		err := l.errs[0]
		l.errs = l.errs[1:]
		l.mu.Unlock()
		return nil, err
	}
	l.mu.Unlock()
	return l.Listener.Accept()
}

func (l *scriptedListener) acceptCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.accepts
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServer_Serve_temporaryAcceptError(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tempErr := &net.OpError{Op: "accept", Net: "tcp", Err: syscall.EMFILE}
	sl := &scriptedListener{Listener: ln, errs: []error{tempErr, tempErr}}
	s := NewServer(WithMilter(func() Milter { return NoOpMilter{} }))
	served := make(chan error, 1)
	go func() { served <- s.Serve(sl) }()
	// after two temporary errors, Serve keeps going and calls Accept a third time
	waitFor(t, "third Accept call", func() bool { return sl.acceptCount() >= 3 })
	select {
	case err := <-served:
		t.Fatalf("Serve() returned %v after a temporary error", err)
	default:
	}
	// and it still serves connections
	session, err := NewClient("tcp", ln.Addr().String()).Session(NewMacroBag())
	if err != nil {
		t.Fatal(err)
	}
	_ = session.Close()
	_ = s.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve() = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() did not return after Close")
	}
}

func TestServer_Serve_permanentAcceptError(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	permErr := errors.New("permanent")
	sl := &scriptedListener{Listener: ln, errs: []error{permErr}}
	s := NewServer(WithMilter(func() Milter { return NoOpMilter{} }))
	defer s.Close()
	if err := s.Serve(sl); !errors.Is(err, permErr) {
		t.Fatalf("Serve() = %v, want %v", err, permErr)
	}
}

func TestServer_MaxSessions(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sl := &scriptedListener{Listener: ln}
	s := NewServer(WithMilter(func() Milter { return NoOpMilter{} }), WithMaxSessions(1))
	defer s.Close()
	go func() { _ = s.Serve(sl) }()

	first, err := NewClient("tcp", ln.Addr().String()).Session(NewMacroBag())
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first Accept", func() bool { return sl.acceptCount() >= 1 })
	// the second connection succeeds (it is in the listen backlog) but the server does not accept it
	second, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	time.Sleep(100 * time.Millisecond)
	if got := sl.acceptCount(); got != 1 {
		t.Fatalf("server called Accept %d times while the session limit was reached, want 1", got)
	}
	// when the first session ends, the server accepts the next connection
	_ = first.Close()
	waitFor(t, "second Accept", func() bool { return sl.acceptCount() >= 2 })
}

func TestNewServer_defaultLimits(t *testing.T) {
	t.Parallel()
	noop := WithMilter(func() Milter { return NoOpMilter{} })
	s := NewServer(noop)
	if s.options.readTimeout != DefaultServerReadTimeout {
		t.Errorf("readTimeout = %v, want %v", s.options.readTimeout, DefaultServerReadTimeout)
	}
	if cap(s.sessionSlots) != DefaultServerMaxSessions {
		t.Errorf("session slots = %d, want %d", cap(s.sessionSlots), DefaultServerMaxSessions)
	}
	s = NewServer(noop, WithReadTimeout(0), WithMaxSessions(0))
	if s.options.readTimeout != 0 {
		t.Errorf("readTimeout = %v, want 0", s.options.readTimeout)
	}
	if s.sessionSlots != nil {
		t.Errorf("session slots = %d, want no limit", cap(s.sessionSlots))
	}
}

func TestServer_idleSessionTimesOut(t *testing.T) {
	t.Parallel()
	w := newServerClient(t, NewMacroBag(), []Option{
		WithMilter(func() Milter { return NoOpMilter{} }),
		WithReadTimeout(100 * time.Millisecond),
	}, nil)
	t.Cleanup(w.Cleanup)
	// the session is negotiated, now the MTA stays idle for longer than the read-timeout
	time.Sleep(300 * time.Millisecond)
	if _, err := w.session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"); err == nil {
		t.Fatal("expected the server to close the idle session")
	}
}

func TestServer_activeSessionDoesNotTimeOut(t *testing.T) {
	t.Parallel()
	w := newServerClient(t, NewMacroBag(), []Option{
		WithMilter(func() Milter { return NoOpMilter{} }),
		WithReadTimeout(time.Second),
	}, nil)
	t.Cleanup(w.Cleanup)
	time.Sleep(300 * time.Millisecond)
	if _, err := w.session.Conn("localhost", FamilyInet, 2525, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
}

func Test_nextAcceptDelay(t *testing.T) {
	t.Parallel()
	var got []time.Duration
	delay := time.Duration(0)
	for range 10 {
		delay = nextAcceptDelay(delay)
		got = append(got, delay)
	}
	want := []time.Duration{5, 10, 20, 40, 80, 160, 320, 640, 1000, 1000}
	for i := range want {
		want[i] *= time.Millisecond
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("nextAcceptDelay() = %v, want %v", got, want)
	}
}

// alwaysFailingListener returns err from every Accept call.
type alwaysFailingListener struct {
	net.Listener
	err     error
	accepts chan struct{}
}

func (l *alwaysFailingListener) Accept() (net.Conn, error) {
	select {
	case l.accepts <- struct{}{}:
	default:
	}
	return nil, l.err
}

func TestServer_Serve_closeDuringAcceptBackOff(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fl := &alwaysFailingListener{Listener: ln, err: &net.OpError{Op: "accept", Net: "tcp", Err: syscall.EMFILE}, accepts: make(chan struct{}, 1)}
	s := NewServer(WithMilter(func() Milter { return NoOpMilter{} }), WithMaxSessions(0))
	served := make(chan error, 1)
	go func() { served <- s.Serve(fl) }()
	// after the third Accept call, Serve waits 20ms before it calls Accept again
	<-fl.accepts
	<-fl.accepts
	<-fl.accepts
	_ = s.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve() = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() did not return after Close")
	}
}
