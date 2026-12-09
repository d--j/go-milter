package milter

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/d--j/go-milter/internal/wire"
)

// fuzzPackets splits data into milter packets: one byte command code, a two-byte big endian length and that many
// bytes of packet data (fewer when data ends early).
func fuzzPackets(data []byte) []*wire.Message {
	var msgs []*wire.Message
	for len(data) >= 3 {
		code := wire.Code(data[0])
		n := min(int(binary.BigEndian.Uint16(data[1:3])), len(data)-3)
		msgs = append(msgs, &wire.Message{Code: code, Data: bytes.Clone(data[3 : 3+n])})
		data = data[3+n:]
	}
	return msgs
}

// fuzzPacket is the inverse of fuzzPackets, for building the seed corpus.
func fuzzPacket(code wire.Code, data string) []byte {
	return append([]byte{byte(code), byte(len(data) >> 8), byte(len(data))}, data...)
}

func fuzzPacketStream(packets ...[]byte) []byte {
	return bytes.Join(packets, nil)
}

// checkingMilter checks that processMsg only hands well-formed values to the backend.
type checkingMilter struct {
	NoOpMilter
	t *testing.T
}

func (c checkingMilter) noNul(what, s string) {
	c.t.Helper()
	if strings.IndexByte(s, 0) >= 0 {
		c.t.Fatalf("%s contains NUL byte: %q", what, s)
	}
}

func (c checkingMilter) Connect(host string, family string, port uint16, addr string, m Modifier) (*Response, error) {
	c.noNul("connect host", host)
	c.noNul("connect addr", addr)
	switch family {
	case "unknown":
		if port != 0 || addr != "" {
			c.t.Fatalf("connect family unknown with port %d and addr %q", port, addr)
		}
	case "unix":
	case "tcp4":
		if ip := net.ParseIP(addr); ip == nil || ip.To4() == nil {
			c.t.Fatalf("connect family tcp4 with addr %q", addr)
		}
	case "tcp6":
		if ip := net.ParseIP(addr); ip == nil || ip.String() != addr {
			c.t.Fatalf("connect family tcp6 with non-canonical addr %q", addr)
		}
	default:
		c.t.Fatalf("connect with unexpected family %q", family)
	}
	return c.NoOpMilter.Connect(host, family, port, addr, m)
}

func (c checkingMilter) Helo(name string, m Modifier) (*Response, error) {
	c.noNul("helo", name)
	return c.NoOpMilter.Helo(name, m)
}

func (c checkingMilter) MailFrom(from string, esmtpArgs string, m Modifier) (*Response, error) {
	c.noNul("mail from", from)
	c.noNul("mail args", esmtpArgs)
	return c.NoOpMilter.MailFrom(from, esmtpArgs, m)
}

func (c checkingMilter) RcptTo(rcptTo string, esmtpArgs string, m Modifier) (*Response, error) {
	c.noNul("rcpt to", rcptTo)
	c.noNul("rcpt args", esmtpArgs)
	return c.NoOpMilter.RcptTo(rcptTo, esmtpArgs, m)
}

func (c checkingMilter) Header(name string, value string, m Modifier) (*Response, error) {
	c.noNul("header name", name)
	c.noNul("header value", value)
	return c.NoOpMilter.Header(name, value, m)
}

func (c checkingMilter) Unknown(cmd string, m Modifier) (*Response, error) {
	c.noNul("unknown cmd", cmd)
	return c.NoOpMilter.Unknown(cmd, m)
}

func (c checkingMilter) EndOfMessage(m Modifier) (*Response, error) {
	// read some macros, they must not contain NUL bytes
	for _, name := range []MacroName{MacroQueueId, MacroAuthAuthen, MacroDaemonName, MacroIfAddr} {
		c.noNul("macro "+name, m.Get(name))
	}
	return c.NoOpMilter.EndOfMessage(m)
}

var knownCommandCodes = []wire.Code{
	wire.CodeOptNeg, wire.CodeMacro, wire.CodeConn, wire.CodeQuit, wire.CodeHelo, wire.CodeMail, wire.CodeRcpt,
	wire.CodeHeader, wire.CodeEOH, wire.CodeBody, wire.CodeEOB, wire.CodeAbort, wire.CodeData, wire.CodeQuitNewConn,
	wire.CodeUnknown,
}

func FuzzServerSession_processMsg(f *testing.F) {
	f.Add(uint8(6), uint32(0), fuzzPacketStream(
		fuzzPacket(wire.CodeMacro, "C{daemon_name}\x00Postfix\x00j\x00mx.example.com\x00"),
		fuzzPacket(wire.CodeConn, "client.example.com\x004\x00\x19127.0.0.1\x00"),
		fuzzPacket(wire.CodeHelo, "client.example.com\x00"),
		fuzzPacket(wire.CodeMacro, "Mi\x00ABC\x00{auth_authen}\x00user\x00"),
		fuzzPacket(wire.CodeMail, "<from@example.com>\x00SIZE=100\x00BODY=8BITMIME\x00"),
		fuzzPacket(wire.CodeRcpt, "<to@example.com>\x00NOTIFY=NEVER\x00"),
		fuzzPacket(wire.CodeData, ""),
		fuzzPacket(wire.CodeHeader, "Subject\x00 test\x00"),
		fuzzPacket(wire.CodeEOH, ""),
		fuzzPacket(wire.CodeBody, "body\r\n"),
		fuzzPacket(wire.CodeEOB, ""),
		fuzzPacket(wire.CodeAbort, ""),
		fuzzPacket(wire.CodeQuitNewConn, ""),
		fuzzPacket(wire.CodeQuit, ""),
	))
	f.Add(uint8(6), uint32(OptSkip), fuzzPacketStream(
		fuzzPacket(wire.CodeConn, "host\x006\x00\x19IPv6:[::1]\x00"),
		fuzzPacket(wire.CodeConn, "host\x006\x00\x19IPv6:2001:DB8::1\x00"),
		fuzzPacket(wire.CodeConn, "host\x00L\x00\x00/var/run/sock\x00"),
		fuzzPacket(wire.CodeConn, "host\x00U"),
		fuzzPacket(wire.CodeUnknown, "XCMD\x00"),
		fuzzPacket(wire.CodeRcpt, "<to@example.com>\x00"),
		fuzzPacket(wire.CodeHeader, "To\x00<>\x00"),
		fuzzPacket(wire.CodeBody, ""),
	))
	// malformed packets: one per seed, since the callback stops at the first error (like a real session does)
	for _, p := range [][]byte{
		fuzzPacket(wire.CodeConn, "host"),
		fuzzPacket(wire.CodeConn, "host\x00"),
		fuzzPacket(wire.CodeConn, "host\x004\x00"),
		fuzzPacket(wire.CodeMail, "<from>"),
		fuzzPacket(wire.CodeRcpt, "<to>"),
		fuzzPacket(wire.CodeHeader, "To"),
		fuzzPacket(wire.CodeMacro, "X"),
		fuzzPacket(wire.CodeMacro, "C\x00\x00\x00"),
		fuzzPacket(wire.CodeOptNeg, ""),
		fuzzPacket('z', ""),
	} {
		f.Add(uint8(2), uint32(0), p)
	}
	f.Fuzz(func(t *testing.T, version uint8, protocol uint32, data []byte) {
		backend := checkingMilter{t: t}
		s := NewServer(WithMilter(func() Milter { return backend }))
		m := &serverSession{
			server:   s,
			version:  fuzzVersion(version),
			actions:  ^OptAction(0),
			protocol: OptProtocol(protocol),
			macros:   newMacroStages(),
		}
		m.modifier = newModifier(m, modifierStateReadOnly)
		for _, msg := range fuzzPackets(data) {
			code := msg.Code
			m.currentCommand = code
			resp, err := m.processMsg(backend, msg)
			known := bytes.IndexByte(wireCodesToBytes(knownCommandCodes), byte(code)) >= 0
			if errors.Is(err, errCloseSession) != !known {
				t.Fatalf("processMsg(%c) error %v, known command %v", code, err, known)
			}
			if err != nil {
				// a real session closes the connection on errors
				return
			}
			switch code {
			case wire.CodeMacro, wire.CodeQuit, wire.CodeQuitNewConn, wire.CodeAbort:
				if resp != nil {
					t.Fatalf("processMsg(%c) returned response %v for a command without reply", code, resp)
				}
			}
		}
	})
}

// fuzzVersion maps a fuzzed byte to a protocol version between 2 and MaxServerProtocolVersion.
// The versions 2 to MaxServerProtocolVersion map to themselves, so seeds can name them directly.
func fuzzVersion(version uint8) uint32 {
	return max(2, uint32(version)%(MaxServerProtocolVersion+1))
}

func wireCodesToBytes(codes []wire.Code) []byte {
	b := make([]byte, len(codes))
	for i, c := range codes {
		b[i] = byte(c)
	}
	return b
}

// readNegotiationMacros parses the macro requests at the end of a SMFIC_OPTNEG response.
func readNegotiationMacros(data []byte) (map[uint32]string, error) {
	out := make(map[uint32]string)
	for len(data) > 0 {
		if len(data) < 5 {
			return nil, errors.New("short macro stage")
		}
		stage := binary.BigEndian.Uint32(data)
		data = data[4:]
		end := bytes.IndexByte(data, 0)
		if end < 0 {
			return nil, errors.New("macro list without NUL terminator")
		}
		out[stage] = string(data[:end])
		data = data[end+1:]
	}
	return out, nil
}

func FuzzServerSession_negotiate(f *testing.F) {
	optNeg := func(version, actions, protocol uint32) []byte {
		return binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, version), actions), protocol)
	}
	f.Add(optNeg(6, uint32(^OptAction(0)), ^uint32(optInternal)), uint32(6), uint32(OptAddHeader), uint32(OptNoConnect), uint32(0), uint8(0), true)
	f.Add(optNeg(2, uint32(OptAddHeader), 0), uint32(6), uint32(OptAddHeader), uint32(0), uint32(0), uint8(1), false)
	f.Add(optNeg(2, uint32(OptAddHeader), 0), uint32(6), uint32(OptAddHeader|OptChangeFrom), uint32(0), uint32(0), uint8(1), false)
	f.Add(optNeg(6, uint32(^OptAction(0)), ^uint32(optInternal)|optMds1M), uint32(2), uint32(0), uint32(OptNoBody), uint32(OptNoBody), uint8(2), true)
	f.Add(optNeg(6, 0, optMds256K), uint32(6), uint32(0), uint32(0), uint32(0), uint8(3), true)
	f.Add(optNeg(7, 0, 0), uint32(6), uint32(0), uint32(0), uint32(0), uint8(0), false)
	f.Add([]byte{0, 0, 0, 6}, uint32(6), uint32(0), uint32(0), uint32(0), uint8(0), false)
	f.Fuzz(func(t *testing.T, data []byte, milterVersion, milterActions, milterProtocol, milterOptionalProtocol uint32, usedMaxDataSel uint8, withMacros bool) {
		var requests macroRequests
		if withMacros {
			requests = macroRequests{{MacroQueueId}, nil, {MacroMailMailer, MacroAuthAuthen}, {}, {MacroRcptMailer}}
		}
		usedMaxData := []DataSize{0, DataSize64K, DataSize256K, DataSize1M}[usedMaxDataSel%4]
		m := &serverSession{macros: newMacroStages()}
		resp, err := m.negotiate(&wire.Message{Code: wire.CodeOptNeg, Data: data}, milterVersion, OptAction(milterActions), OptProtocol(milterProtocol), OptProtocol(milterOptionalProtocol), nil, requests, usedMaxData)
		if err != nil {
			if resp != nil {
				t.Fatalf("negotiate() returned response %v and error %v", resp, err)
			}
			return
		}
		if len(data) < 12 {
			t.Fatalf("negotiate() accepted %d bytes of data", len(data))
		}
		mtaVersion := binary.BigEndian.Uint32(data)
		mtaActions := OptAction(binary.BigEndian.Uint32(data[4:]))
		mtaProtocol := OptProtocol(binary.BigEndian.Uint32(data[8:])) & ^OptProtocol(optInternal)
		if m.version != min(mtaVersion, milterVersion) || m.version < 2 || m.version > MaxServerProtocolVersion {
			t.Fatalf("negotiated version %d, MTA offered %d, milter supports up to %d", m.version, mtaVersion, milterVersion)
		}
		if m.actions & ^mtaActions != 0 || m.actions & ^OptAction(milterActions) != 0 {
			t.Fatalf("negotiated actions %v, MTA offered %v, milter wanted %v", m.actions, mtaActions, OptAction(milterActions))
		}
		if m.protocol & ^mtaProtocol != 0 || m.protocol & ^OptProtocol(milterProtocol) != 0 {
			t.Fatalf("negotiated protocol %v, MTA offered %v, milter wanted %v", m.protocol, mtaProtocol, OptProtocol(milterProtocol))
		}
		switch m.maxDataSize {
		case DataSize64K, DataSize256K, DataSize1M:
		default:
			t.Fatalf("negotiated max data size %d", m.maxDataSize)
		}
		if usedMaxData != 0 && m.maxDataSize != usedMaxData {
			t.Fatalf("negotiated max data size %d, wanted %d", m.maxDataSize, usedMaxData)
		}
		if m.modifier == nil {
			t.Fatal("negotiate() did not set modifier")
		}

		msg := resp.Response()
		if msg.Code != wire.CodeOptNeg || len(msg.Data) < 12 {
			t.Fatalf("negotiate() response %c with %d bytes", msg.Code, len(msg.Data))
		}
		if v := binary.BigEndian.Uint32(msg.Data); v != m.version {
			t.Fatalf("response version %d, negotiated %d", v, m.version)
		}
		if a := OptAction(binary.BigEndian.Uint32(msg.Data[4:])); a != m.actions {
			t.Fatalf("response actions %v, negotiated %v", a, m.actions)
		}
		respProtocol := binary.BigEndian.Uint32(msg.Data[8:])
		if OptProtocol(respProtocol) & ^OptProtocol(optInternal) != m.protocol {
			t.Fatalf("response protocol %v, negotiated %v", OptProtocol(respProtocol), m.protocol)
		}
		if respProtocol&optMds256K != 0 && respProtocol&optMds1M != 0 {
			t.Fatalf("response protocol has both max data size flags: %x", respProtocol)
		}
		macros, err := readNegotiationMacros(msg.Data[12:])
		if err != nil {
			t.Fatalf("negotiate() response has malformed macro requests %q: %v", msg.Data[12:], err)
		}
		if len(macros) > 0 && mtaActions&OptSetMacros == 0 {
			t.Fatalf("negotiate() sent macro requests %v, but MTA does not support it", macros)
		}
		if withMacros && mtaActions&OptSetMacros != 0 {
			want := map[uint32]string{0: MacroQueueId, 2: MacroMailMailer + " " + MacroAuthAuthen, 4: MacroRcptMailer}
			if len(macros) != len(want) {
				t.Fatalf("negotiate() sent macro requests %v, want %v", macros, want)
			}
			for k, v := range want {
				if macros[k] != v {
					t.Fatalf("negotiate() sent macro requests %v, want %v", macros, want)
				}
			}
		}
	})
}
