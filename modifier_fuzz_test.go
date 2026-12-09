package milter

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/d--j/go-milter/internal/wire"
	"github.com/d--j/go-milter/milterutil"
)

func FuzzParseAction(f *testing.F) {
	for _, c := range []wire.ActionCode{wire.ActAccept, wire.ActContinue, wire.ActDiscard, wire.ActReject, wire.ActTempFail, wire.ActSkip, wire.ActProgress} {
		f.Add(byte(c), []byte{})
	}
	f.Add(byte(wire.ActReplyCode), []byte("550 5.7.1 rejected\x00"))
	f.Add(byte(wire.ActReplyCode), []byte("451-4.7.1 first\r\n451 4.7.1 second\x00"))
	f.Add(byte(wire.ActReplyCode), []byte("250 ok\x00"))
	f.Add(byte(wire.ActReplyCode), []byte("550\x00"))
	f.Add(byte(wire.ActReplyCode), []byte("550 a\x00b\x00"))
	f.Add(byte(wire.ActReplyCode), []byte("550 no NUL"))
	f.Add(byte('z'), []byte{})
	f.Fuzz(func(t *testing.T, code byte, data []byte) {
		act, err := parseAction(&wire.Message{Code: wire.Code(code), Data: data})
		if err != nil {
			if act != nil {
				t.Fatalf("parseAction() = %v, %v", act, err)
			}
			return
		}
		_ = act.String()
		switch act.Type {
		case ActionAccept, ActionContinue, ActionDiscard, ActionReject, ActionTempFail, ActionSkip:
			if wire.ActionCode(code) == wire.ActReplyCode {
				t.Fatalf("parseAction(%c) = %v", code, act)
			}
		case ActionRejectWithCode:
			if wire.ActionCode(code) != wire.ActReplyCode {
				t.Fatalf("parseAction(%c) = %v", code, act)
			}
			if act.SMTPCode < 400 || act.SMTPCode > 599 {
				t.Fatalf("parseAction(%q) SMTP code %d", data, act.SMTPCode)
			}
			if !strings.HasPrefix(act.SMTPReply, strconv.Itoa(int(act.SMTPCode))) {
				t.Fatalf("parseAction(%q) SMTP reply %q does not start with code %d", data, act.SMTPReply, act.SMTPCode)
			}
			if strings.IndexByte(act.SMTPReply, 0) >= 0 || strings.HasSuffix(act.SMTPReply, "\n") || strings.HasSuffix(act.SMTPReply, "\r") {
				t.Fatalf("parseAction(%q) SMTP reply %q", data, act.SMTPReply)
			}
		default:
			t.Fatalf("parseAction(%c) unexpected type %d", code, act.Type)
		}
	})
}

// FuzzRejectWithCodeAndReason_parseAction checks that the client part of this library understands every reply
// the server part can send.
func FuzzRejectWithCodeAndReason_parseAction(f *testing.F) {
	f.Add(uint16(550), "rejected")
	f.Add(uint16(550), "5.7.1 rejected")
	f.Add(uint16(451), "4.7.1 line one\r\nline two\n4.7.1 line three")
	f.Add(uint16(500), "100% sure")
	f.Add(uint16(599), "")
	f.Add(uint16(250), "ok")
	f.Fuzz(func(t *testing.T, code uint16, reason string) {
		resp, err := RejectWithCodeAndReason(code, reason)
		if err != nil {
			return
		}
		_ = resp.String()
		msg := resp.Response()
		act, err := parseAction(msg)
		if err != nil {
			t.Fatalf("parseAction(RejectWithCodeAndReason(%d, %q) = %q) error %v", code, reason, msg.Data, err)
		}
		if act.Type != ActionRejectWithCode || act.SMTPCode != code {
			t.Fatalf("parseAction(RejectWithCodeAndReason(%d, %q)) = %v", code, reason, act)
		}
		if want := strings.TrimRight(string(msg.Data[:len(msg.Data)-1]), "\r\n"); act.SMTPReply != want {
			t.Fatalf("parseAction(RejectWithCodeAndReason(%d, %q)) reply %q, want %q", code, reason, act.SMTPReply, want)
		}
	})
}

func FuzzParseModifyAct(f *testing.F) {
	f.Add(byte(wire.ActAddRcpt), []byte("<a@example.com>\x00"))
	f.Add(byte(wire.ActAddRcptPar), []byte("<a@example.com>\x00NOTIFY=NEVER\x00"))
	f.Add(byte(wire.ActAddRcptPar), []byte("<a@example.com>\x00"))
	f.Add(byte(wire.ActDelRcpt), []byte("<a@example.com>\x00"))
	f.Add(byte(wire.ActQuarantine), []byte("reason\x00"))
	f.Add(byte(wire.ActReplBody), []byte("body\r\n"))
	f.Add(byte(wire.ActChangeFrom), []byte("<a@example.com>\x00SIZE=1\x00"))
	f.Add(byte(wire.ActChangeFrom), []byte("<a@example.com>\x00"))
	f.Add(byte(wire.ActAddHeader), []byte("X-Test\x00value\x00"))
	f.Add(byte(wire.ActChangeHeader), []byte("\x00\x00\x00\x00X-Test\x00value\x00"))
	f.Add(byte(wire.ActInsertHeader), []byte("\x00\x00\x00\x02X-Test\x00\x00"))
	f.Add(byte(wire.ActInsertHeader), []byte("\x00\x00"))
	f.Add(byte('z'), []byte{})
	f.Fuzz(func(t *testing.T, code byte, data []byte) {
		orig := bytes.Clone(data)
		act, err := parseModifyAct(&wire.Message{Code: wire.Code(code), Data: data})
		if !bytes.Equal(orig, data) {
			t.Fatalf("parseModifyAct() changed its input %q to %q", orig, data)
		}
		if err != nil {
			if act != nil {
				t.Fatalf("parseModifyAct() = %v, %v", act, err)
			}
			return
		}
		_ = act.String()
		for _, s := range []string{act.Rcpt, act.RcptArgs, act.From, act.FromArgs, act.HeaderName, act.HeaderValue, act.Reason} {
			if strings.IndexByte(s, 0) >= 0 {
				t.Fatalf("parseModifyAct(%c, %q) = %+v has NUL byte in a string field", code, data, act)
			}
		}
		wantType := map[wire.ModifyActCode]ModifyActionType{
			wire.ActAddRcpt:      ActionAddRcpt,
			wire.ActAddRcptPar:   ActionAddRcpt,
			wire.ActDelRcpt:      ActionDelRcpt,
			wire.ActQuarantine:   ActionQuarantine,
			wire.ActReplBody:     ActionReplaceBody,
			wire.ActChangeFrom:   ActionChangeFrom,
			wire.ActAddHeader:    ActionAddHeader,
			wire.ActChangeHeader: ActionChangeHeader,
			wire.ActInsertHeader: ActionInsertHeader,
		}[wire.ModifyActCode(code)]
		if act.Type != wantType {
			t.Fatalf("parseModifyAct(%c, %q) type %d, want %d", code, data, act.Type, wantType)
		}
		if act.Type == ActionChangeHeader && act.HeaderIndex == 0 {
			t.Fatalf("parseModifyAct(%c, %q) change header with index 0", code, data)
		}
		if act.Type == ActionReplaceBody && !bytes.Equal(act.Body, data) {
			t.Fatalf("parseModifyAct(%c, %q) body %q", code, data, act.Body)
		}
	})
}

// FuzzModifier_parseModifyAct checks that the client part of this library reads every modification action
// the server part sends the way the milter author wanted it (after the documented sanitizing).
// It also checks that the Stalwart workarounds do not change the meaning of the modification actions.
func FuzzModifier_parseModifyAct(f *testing.F) {
	f.Add(uint8(0), int64(0), "a@example.com", "", uint8(6), uint32(OptAddRcpt|OptAddRcptWithArgs))
	f.Add(uint8(0), int64(0), "<a@example.com>", "NOTIFY=NEVER", uint8(6), uint32(OptAddRcptWithArgs))
	f.Add(uint8(0), int64(0), "a\x00b", "X\x00Y", uint8(6), uint32(OptAddRcptWithArgs))
	f.Add(uint8(1), int64(0), "a\r\nb@example.com", "", uint8(6), uint32(OptRemoveRcpt))
	f.Add(uint8(2), int64(0), "quarantine\nreason", "", uint8(6), uint32(OptQuarantine))
	f.Add(uint8(3), int64(0), "X-Test", "value\n\nline two\x00", uint8(6), uint32(OptAddHeader))
	f.Add(uint8(4), int64(0), "X-Test", "", uint8(6), uint32(OptChangeHeader))
	f.Add(uint8(4), int64(3), "X-Test", "\tv", uint8(6), uint32(OptChangeHeader))
	f.Add(uint8(5), int64(0), "X-Test", "v\r\n v", uint8(6), uint32(OptAddHeader))
	f.Add(uint8(6), int64(0), "from@example.com", "SIZE=10", uint8(6), uint32(OptChangeFrom))
	f.Add(uint8(6), int64(0), "<>", "", uint8(6), uint32(OptChangeFrom))
	f.Add(uint8(7), int64(0), "new body\r\n", "", uint8(6), uint32(OptChangeBody))
	f.Fuzz(func(t *testing.T, op uint8, index int64, a, b string, version uint8, actions uint32) {
		var sent []*wire.Message
		m := &modifier{
			macros:      NewMacroBag(),
			state:       modifierStateReadWrite,
			writePacket: func(msg *wire.Message) error { sent = append(sent, msg); return nil },
			version:     fuzzVersion(version),
			actions:     OptAction(actions),
			// the higher bits of op select the negotiated max data size
			maxDataSize: []DataSize{DataSize64K, DataSize256K, DataSize1M}[int(op>>3)%3],
		}
		if int64(int(index)) != index {
			// int is 32 bits wide on this platform: ChangeHeader and InsertHeader would get a truncated index
			return
		}
		var err error
		want := ModifyAction{}
		switch op % 8 {
		case 0:
			err = m.AddRecipient(a, b)
			want = ModifyAction{Type: ActionAddRcpt, Rcpt: AddAngle(milterutil.NewlineToSpace(a)), RcptArgs: milterutil.NewlineToSpace(b)}
		case 1:
			err = m.DeleteRecipient(a)
			want = ModifyAction{Type: ActionDelRcpt, Rcpt: AddAngle(milterutil.NewlineToSpace(a))}
		case 2:
			err = m.Quarantine(a)
			want = ModifyAction{Type: ActionQuarantine, Reason: milterutil.NewlineToSpace(a)}
		case 3:
			err = m.AddHeader(a, b)
			want = ModifyAction{Type: ActionAddHeader, HeaderName: a, HeaderValue: milterutil.FoldHeaderValue(b)}
		case 4:
			err = m.ChangeHeader(int(index), a, b)
			want = ModifyAction{Type: ActionChangeHeader, HeaderIndex: uint32(max(index, 1)), HeaderName: a, HeaderValue: milterutil.FoldHeaderValue(b)}
		case 5:
			err = m.InsertHeader(int(index), a, b)
			want = ModifyAction{Type: ActionInsertHeader, HeaderIndex: uint32(index), HeaderName: a, HeaderValue: milterutil.FoldHeaderValue(b)}
		case 6:
			err = m.ChangeFrom(a, b)
			want = ModifyAction{Type: ActionChangeFrom, From: AddAngle(milterutil.NewlineToSpace(a)), FromArgs: milterutil.NewlineToSpace(b)}
		case 7:
			err = m.ReplaceBodyRawChunk([]byte(a))
			want = ModifyAction{Type: ActionReplaceBody, Body: []byte(a)}
		}
		if err != nil {
			if len(sent) != 0 {
				t.Fatalf("op %d returned error %v but sent %v", op%8, err, sent)
			}
			return
		}
		if len(sent) != 1 {
			t.Fatalf("op %d sent %d packets", op%8, len(sent))
		}
		check := func(what string, msg *wire.Message, want ModifyAction) {
			t.Helper()
			got, err := parseModifyAct(msg)
			if err != nil {
				t.Fatalf("%s: parseModifyAct(%c, %q) error %v", what, msg.Code, msg.Data, err)
			}
			if got.Type != want.Type || got.Rcpt != want.Rcpt || got.RcptArgs != want.RcptArgs || got.From != want.From ||
				got.FromArgs != want.FromArgs || !bytes.Equal(got.Body, want.Body) || got.HeaderIndex != want.HeaderIndex ||
				got.HeaderName != want.HeaderName || got.HeaderValue != want.HeaderValue || got.Reason != want.Reason {
				t.Fatalf("%s: parseModifyAct(%c, %q) = %+v, want %+v", what, msg.Code, msg.Data, got, want)
			}
		}
		check("direct", sent[0], want)

		// Stalwart workarounds
		for _, legacy := range []bool{false, true} {
			msg := stalwartWorkarounds(sent[0], wire.CodeEOB, legacy)
			if msg == nil {
				t.Fatalf("stalwartWorkarounds(%c, legacy=%v) dropped the packet", sent[0].Code, legacy)
			}
			stalwartWant := want
			if legacy {
				stalwartWant.HeaderValue = strings.ReplaceAll(want.HeaderValue, "\n", "\r\n")
			}
			check("stalwart", msg, stalwartWant)
		}
	})
}
