package milter

import (
	"bytes"
	"encoding/binary"
	"unicode/utf8"

	"github.com/d--j/go-milter/internal/quirks"
	"github.com/d--j/go-milter/internal/wire"
	"github.com/d--j/go-milter/milterutil"
	"golang.org/x/text/transform"
)

// daemonName returns the {daemon_name} macro of this session.
// Stalwart sends its {daemon_name} macro with every connect command, so we know this before we send any reply or
// modification to it.
func (m *serverSession) daemonName() string {
	if m.macros == nil {
		return ""
	}
	daemonName, _ := m.macros.GetMacroEx(MacroDaemonName)
	return daemonName
}

// applyMTAWorkarounds rewrites msg, so that the MTA of this session understands it like Sendmail and Postfix would.
// It returns nil when msg must not be sent at all.
// It never modifies msg in place, since msg might be shared (e.g. the data of a pre-defined [Response]).
func (m *serverSession) applyMTAWorkarounds(msg *wire.Message) *wire.Message {
	if daemonName := m.daemonName(); quirks.IsStalwart(daemonName) {
		return stalwartWorkarounds(msg, m.currentCommand, quirks.StalwartLegacyHeaders(daemonName))
	}
	return msg
}

// stalwartWorkarounds works around bugs in the milter implementation of Stalwart (checked with v1.0.3 and v1.2.2).
// current is the command we are currently replying to.
// legacyHeaders is true for Stalwart versions before v1.1.0 that need header value and index workarounds.
func stalwartWorkarounds(msg *wire.Message, current wire.Code, legacyHeaders bool) *wire.Message {
	switch msg.Code {
	case wire.Code(wire.ActProgress):
		// Stalwart only accepts SMFIR_PROGRESS as reply to body chunks and the end of the message.
		// For all other commands it treats it as an error. Progress is only a keep-alive, so we just do not send it.
		if current != wire.CodeBody && current != wire.CodeEOB {
			return nil
		}
	case wire.Code(wire.ActChangeFrom):
		// Stalwart always expects the ESMTP args string and rejects the frame as invalid without it.
		// libmilter (smfi_chgfrom with args == NULL) and we only send the sender string when there are no args.
		if bytes.Count(msg.Data, []byte{0}) == 1 {
			return &wire.Message{Code: msg.Code, Data: append(bytes.Clone(msg.Data), 0)}
		}
	case wire.Code(wire.ActAddHeader), wire.Code(wire.ActInsertHeader), wire.Code(wire.ActChangeHeader):
		if !legacyHeaders {
			break
		}
		// Milter header values use "\n" line endings and the MTA converts them to "\r\n".
		// Stalwart before v1.1.0 writes the value as-is into the message, so we need to send "\r\n" line endings.
		// SMFIR_INSHEADER and SMFIR_CHGHEADER start with a binary 4-byte index that must stay untouched.
		prefix := 0
		if msg.Code != wire.Code(wire.ActAddHeader) {
			prefix = 4
		}
		if len(msg.Data) < prefix {
			return msg
		}
		// Sendmail and Postfix treat the SMFIR_CHGHEADER index 0 like index 1, Stalwart before v1.1.0 ignores the change.
		zeroIndex := msg.Code == wire.Code(wire.ActChangeHeader) && binary.BigEndian.Uint32(msg.Data) == 0
		hasLF := bytes.IndexByte(msg.Data[prefix:], '\n') > -1
		if zeroIndex || hasLF {
			data := append(bytes.Clone(msg.Data[:prefix]), bytes.ReplaceAll(msg.Data[prefix:], []byte{'\n'}, []byte{'\r', '\n'})...)
			if zeroIndex {
				binary.BigEndian.PutUint32(data, 1)
			}
			return &wire.Message{Code: msg.Code, Data: data}
		}
	case wire.Code(wire.ActReplyCode):
		if data, ok := stalwartReply(msg.Data); ok {
			return &wire.Message{Code: msg.Code, Data: data}
		}
	}
	return msg
}

// stalwartReply rewrites a SMFIR_REPLYCODE payload for Stalwart.
//
// Stalwart takes the first three bytes as the SMTP code, skips the next byte and sends "<code> <rest>" as-is.
// For a multi-line reply ("550-5.7.1 a\r\n550 5.7.1 b") the client would get "550 5.7.1 a" as final reply line
// and the other lines would end up as a bogus reply in the SMTP stream. So we join all lines into a single line
// (see [milterutil.SingleLineSMTPReplyTransformer]).
// Stalwart also does not un-escape "%%" (Sendmail and Postfix do), so we un-escape it.
// The joined reason gets cut at [milterutil.DefaultMaximumLineLength] bytes.
func stalwartReply(data []byte) ([]byte, bool) {
	text := bytes.TrimSuffix(data, []byte{0})
	if bytes.IndexAny(text, "\r\n") == -1 && !bytes.Contains(text, []byte("%%")) {
		return nil, false
	}
	t := transform.Chain(&milterutil.SingleLineSMTPReplyTransformer{}, &milterutil.SkipDoublePercentTransformer{})
	reply, _, err := transform.Bytes(t, text)
	if err != nil {
		return nil, false
	}
	// reply is "<code> <reason>"
	if len(reply) > 4+milterutil.DefaultMaximumLineLength {
		cut := 4 + milterutil.DefaultMaximumLineLength
		for cut > 4 && !utf8.RuneStart(reply[cut]) {
			cut--
		}
		reply = reply[:cut]
	}
	return append(reply, 0), true
}
