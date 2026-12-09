package mailfilter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/d--j/go-milter"
	"github.com/d--j/go-milter/internal/body"
	"github.com/d--j/go-milter/internal/header"
	"github.com/d--j/go-milter/internal/quirks"
	"github.com/d--j/go-milter/internal/rcptto"
	"github.com/d--j/go-milter/mailfilter/addr"
	header2 "github.com/d--j/go-milter/mailfilter/header"
)

type MTA struct {
	Version string // value of [milter.MacroMTAVersion] macro
	FQDN    string // value of [milter.MacroMTAFQDN] macro
	Daemon  string // value of [milter.MacroDaemonName] macro
}

// IsSendmail returns true when [MTA.Version] looks like a Sendmail version number
func (m *MTA) IsSendmail() bool {
	return quirks.IsSendmail(m.Version)
}

// IsStalwart returns true when [MTA.Daemon] is the daemon name of the Stalwart mail server
func (m *MTA) IsStalwart() bool {
	return quirks.IsStalwart(m.Daemon)
}

type Connect struct {
	Host   string // The host name the MTA figured out for the remote client.
	Family string // "unknown", "unix", "tcp4" or "tcp6"
	Port   uint16 // If Family is "tcp4" or "tcp6", the remote TCP port of the client connecting to the MTA
	Addr   string // If Family "unix", the path to the unix socket. If "tcp4" or "tcp6", the IPv4 or IPv6 address of the remote client connecting to the MTA
	IfName string // The Name of the network interface the MTA connection was accepted at. Might be empty.
	IfAddr string // The IP address of the network interface the MTA connection was accepted at. Might be empty.
}

type Helo struct {
	Name        string // The HELO/EHLO hostname the client provided
	TlsVersion  string // TLSv1.3, TLSv1.2, ... or empty when no STARTTLS was used. Might even be empty when STARTTLS was used (when the MTA does not support the corresponding macro – almost all do).
	Cipher      string // The Cipher that the client and MTA negotiated.
	CipherBits  string // The bits of the cipher used. E.g., 256. Might be "RSA equivalent" bits for e.g., elliptic curve ciphers.
	CertSubject string // If MutualTLS was used for the connection between the client and MTA, this holds the subject of the validated client certificate.
	CertIssuer  string // If MutualTLS was used for the connection between the client and MTA, this holds the subject of the issuer of the client certificate (CA or Sub-CA).
}

// transaction can be used to examine the data of the current mail transaction and
// also send changes to the message back to the MTA.
type transaction struct {
	mta                 MTA
	connect             Connect
	helo                Helo
	mailFrom            addr.MailFrom
	origMailFrom        addr.MailFrom
	rcptTos             []*addr.RcptTo
	origRcptTos         []*addr.RcptTo
	headers             *header.Header
	origHeaders         *header.Header
	enforceHeaderOrder  bool
	body                *body.Body
	bodyReplacement     io.Reader
	bufferedReplacement *body.Body
	queueId             string
	hasDecision         bool
	decision            Decision
	decisionErr         error
	quarantineReason    *string
	bodyOpt             bodyOption
}

func (t *transaction) MTA() *MTA {
	return &t.mta
}

func (t *transaction) Connect() *Connect {
	return &t.connect
}

func (t *transaction) Helo() *Helo {
	return &t.helo
}

func (t *transaction) QueueId() string {
	return t.queueId
}

func (t *transaction) cleanup() {
	t.headers = nil
	t.origHeaders = nil
	t.rcptTos = nil
	t.origRcptTos = nil
	t.quarantineReason = nil
	t.closeReplacementBody()
	if t.body != nil {
		_ = t.body.Close()
		t.body = nil
	}
}

func (t *transaction) response() *milter.Response {
	return decisionToResponse(t.decision)
}

func (t *transaction) makeDecision(ctx context.Context, decide DecisionModificationFunc) {
	if t.hasDecision {
		panic("calling makeDecision on a transaction that already has made a decision")
	}
	// make copies of data that user can change
	t.mailFrom = *t.origMailFrom.Copy()
	t.rcptTos = make([]*addr.RcptTo, len(t.origRcptTos))
	for i, r := range t.origRcptTos {
		t.rcptTos[i] = r.Copy()
	}
	if t.origHeaders != nil {
		t.headers = t.origHeaders.Copy()
	} else {
		t.origHeaders = &header.Header{}
		t.headers = &header.Header{}
	}
	// call the decider
	d, err := decide(ctx, t)
	// save decision
	t.hasDecision = true
	// if QuarantineResponse was used, replace it with Accept and record the reason,
	// so we can later send a quarantine modification action
	if qR, ok := d.(*quarantineResponse); ok {
		t.quarantineReason = &qR.reason
		d = Accept
	}
	t.decision = d
	t.decisionErr = err
}

// hasModifications checks quickly if there are any modifications - it does not compute them
func (t *transaction) hasModifications() bool {
	if !t.hasDecision {
		return false
	}
	// if we reject the message, we do not need to check for modifications
	if t.decision != Accept {
		return false
	}
	if t.quarantineReason != nil {
		return true
	}
	if t.origMailFrom.Addr != t.mailFrom.Addr || t.origMailFrom.Args != t.mailFrom.Args {
		return true
	}
	if t.bodyReplacement != nil {
		return true
	}
	if len(t.origRcptTos) != len(t.rcptTos) {
		return true
	}
	for i, r := range t.origRcptTos { // might give false positives because order does not matter
		if r.Addr != t.rcptTos[i].Addr || r.Args != t.rcptTos[i].Args {
			return true
		}
	}
	origFields := t.origHeaders.Fields()
	changedFields := t.headers.Fields()
	if origFields.Len() != changedFields.Len() {
		return true
	}
	for origFields.Next() && changedFields.Next() {
		// deleting a header with an empty value does not change its raw bytes, so also compare the deleted flag
		if !bytes.Equal(origFields.Raw(), changedFields.Raw()) || origFields.IsDeleted() != changedFields.IsDeleted() {
			return true
		}
	}
	return false
}

func (t *transaction) sendModifications(m milter.Modifier) error {
	defer func() {
		t.closeReplacementBody()
	}()
	// if we reject the message, we do not need to send modifications
	// they are useless since we do not keep the message anyway
	if t.decision != Accept {
		return nil
	}
	if t.origMailFrom.Addr != t.mailFrom.Addr || t.origMailFrom.Args != t.mailFrom.Args {
		if err := m.ChangeFrom(t.mailFrom.Addr, t.mailFrom.Args); err != nil {
			return err
		}
	}
	deletions, additions := rcptto.Diff(t.origRcptTos, t.rcptTos)
	for _, r := range deletions {
		if err := m.DeleteRecipient(r.Addr); err != nil {
			return err
		}
	}
	for _, r := range additions {
		if err := m.AddRecipient(r.Addr, r.Args); err != nil {
			return err
		}
	}
	changeInsertOps, addOps := header.DiffOrRecreate(t.enforceHeaderOrder, t.origHeaders, t.headers)
	legacyStalwart := quirks.StalwartLegacyHeaders(t.mta.Daemon)
	if legacyStalwart && !t.enforceHeaderOrder && hasInsertOps(changeInsertOps, addOps) {
		// Stalwart before v1.1.0 cannot insert a header at an arbitrary position: SMFIR_ADDHEADER and
		// SMFIR_INSHEADER with a header name that is not already in the message put the header at the top.
		// But it can delete headers and insert at the top. So we delete the headers above the last inserted header
		// and re-add them together with the new headers.
		recreateOps, recreateAddOps := header.RecreatePrefix(t.origHeaders, t.headers)
		// Re-sending original headers fails when the MTA gave us header fields that we cannot send back
		// (go-milter rejects invalid header names, Stalwart before v1.1.0 rejects header values that are not UTF-8).
		// Then we rather insert the new headers at the wrong position than to fail the whole message.
		if canResendHeaders(recreateOps) && canResendHeaders(recreateAddOps) {
			changeInsertOps, addOps = recreateOps, recreateAddOps
		}
	}
	// The insert indexes of header.Diff skip the Received header that Sendmail and Postfix put at the top without
	// sending it to the milter. Stalwart adds its Received header outside the header list it sends us and applies
	// SMFIR_INSHEADER to exactly that list (v1.1.0 and later), so there is nothing to skip.
	insertOffset := 0
	if t.mta.IsStalwart() && !legacyStalwart {
		insertOffset = -1
	}
	// apply change/insert operations in reverse for the indexes to be correct
	for i := len(changeInsertOps) - 1; i > -1; i-- {
		op := changeInsertOps[i]
		if op.Kind == header.KindInsert {
			if err := m.InsertHeader(op.Index+insertOffset, op.Name, op.Value); err != nil {
				return err
			}
		} else {
			if err := m.ChangeHeader(op.Index, op.Name, op.Value); err != nil {
				return err
			}
		}
	}
	if legacyStalwart {
		// Index 0 always inserts at the top in Stalwart before v1.1.0, so we insert the headers in reverse order.
		for i := len(addOps) - 1; i > -1; i-- {
			if err := m.InsertHeader(0, addOps[i].Name, addOps[i].Value); err != nil {
				return err
			}
		}
		addOps = nil
	}
	for _, op := range addOps {
		// Sendmail has headers in its envelope headers list that it does not send to the milter.
		// But they *do* count to the insert index?! So for sendmail we cannot really add a header at a specific position.
		// (Other than beginning, that is index 0).
		// We add the arbitrary number 100 to the index so that we skip any "hidden" sendmail headers when we
		// want to insert at the end of the header list.
		// We do not use m.AddHeader since that also is not guaranteed to add the header at the end…
		if err := m.InsertHeader(op.Index+len(changeInsertOps)+100, op.Name, op.Value); err != nil {
			return err
		}
	}
	if t.bufferedReplacement != nil {
		// the filter might have read (parts of) Data(), so rewind the buffer before sending it
		if _, err := t.bufferedReplacement.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := m.ReplaceBody(t.bufferedReplacement); err != nil {
			return err
		}
	} else if t.bodyReplacement != nil {
		if err := m.ReplaceBody(t.bodyReplacement); err != nil {
			return err
		}
	}
	if t.quarantineReason != nil {
		if err := m.Quarantine(*t.quarantineReason); err != nil {
			return err
		}
	}
	return nil
}

func (t *transaction) addHeader(key string, raw []byte) {
	if t.origHeaders == nil {
		t.origHeaders = &header.Header{}
	}
	t.origHeaders.AddRaw(key, raw)
}

func (t *transaction) addBodyChunk(chunk []byte) (err error) {
	if t.body == nil {
		t.body = body.New(t.bodyOpt.MaxMem, t.bodyOpt.MaxSize)
	}
	_, err = t.body.Write(chunk)
	if errors.Is(err, body.ErrBodyTooLarge) {
		if t.bodyOpt.MaxAction == RejectMessageWhenTooBig {
			return err
		}
		err = nil
		if t.bodyOpt.MaxAction == ClearWhenTooBig {
			// close the old body first, so that its temporary file (if any) gets removed
			if cErr := t.body.Close(); cErr != nil {
				milter.LogWarning("error while closing oversized body: %s", cErr)
			}
			t.body = body.New(1024, 0)
		}
		t.body.DisableWriting = true
	}
	return
}

func (t *transaction) MailFrom() *addr.MailFrom {
	return &t.mailFrom
}

func (t *transaction) ChangeMailFrom(from string, esmtpArgs string) {
	t.mailFrom.Addr = from
	t.mailFrom.Args = esmtpArgs
}

func (t *transaction) RcptTos() []*addr.RcptTo {
	return t.rcptTos
}

func (t *transaction) HasRcptTo(rcptTo string) bool {
	return rcptto.Has(t.rcptTos, rcptTo)
}

func (t *transaction) AddRcptTo(rcptTo string, esmtpArgs string) {
	t.rcptTos = rcptto.Add(t.rcptTos, rcptTo, esmtpArgs)
}

func (t *transaction) DelRcptTo(rcptTo string) {
	t.rcptTos = rcptto.Del(t.rcptTos, rcptTo)
}

func (t *transaction) Headers() header2.Header {
	return t.headers
}

func (t *transaction) HeadersEnforceOrder() {
	if t.mta.IsSendmail() {
		t.enforceHeaderOrder = true
	}
}

func (t *transaction) Body() io.ReadSeeker {
	if t.body == nil {
		return nil
	}
	_, _ = t.body.Seek(0, io.SeekStart)
	return t.body
}

func (t *transaction) ReplaceBody(r io.Reader) {
	t.closeReplacementBody()
	t.bodyReplacement = r
}

func (t *transaction) Data() io.Reader {
	if t.bodyReplacement != nil && t.bufferedReplacement == nil {
		t.bufferedReplacement = body.New(t.bodyOpt.MaxMem, 0)
		_, err := io.Copy(t.bufferedReplacement, t.bodyReplacement)
		if err != nil {
			t.closeBufferedReplacement()
			return io.MultiReader(t.Headers().Reader(), body.ErrReader{Err: err})
		}
	}
	if t.bufferedReplacement != nil {
		_, err := t.bufferedReplacement.Seek(0, io.SeekStart)
		if err != nil {
			return io.MultiReader(t.Headers().Reader(), body.ErrReader{Err: err})
		}
		return io.MultiReader(t.Headers().Reader(), t.bufferedReplacement)
	}
	b := t.Body()
	if b != nil {
		return io.MultiReader(t.Headers().Reader(), b)
	}
	return t.Headers().Reader()
}

func (t *transaction) closeReplacementBody() {
	if t.bodyReplacement != nil {
		if closer, ok := t.bodyReplacement.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				milter.LogWarning("error while closing replacement body: %s", err)
			}
		}
		t.bodyReplacement = nil
	}
	t.closeBufferedReplacement()
}

// closeBufferedReplacement closes the buffered replacement body (removing its temporary file, if any).
func (t *transaction) closeBufferedReplacement() {
	if t.bufferedReplacement != nil {
		if err := t.bufferedReplacement.Close(); err != nil {
			milter.LogWarning("error while closing buffered replacement body: %s", err)
		}
		t.bufferedReplacement = nil
	}
}

func (t *transaction) wantsBodyChunks() bool {
	if t.hasDecision || t.bodyOpt.Skip {
		return false
	}
	if t.body != nil && t.body.DisableWriting {
		return false
	}
	return true
}

var _ Trx = (*transaction)(nil)

// canResendHeaders returns true when all ops have header names that [milter.Modifier] accepts and values that
// Stalwart accepts (it parses header values in milter replies as UTF-8).
// It also returns false for values with a line break that is not followed by SP or HT: the SMTP client controls
// the original values, and sending such a value back as it is would add a header field to the message that the
// filter never saw (the [milter.Modifier] folds those lines, but then the re-sent value is not the original one).
func canResendHeaders(ops []header.Op) bool {
	for _, op := range ops {
		if op.Name == "" || !utf8.ValidString(op.Value) || strings.IndexByte(op.Value, 0) > -1 || hasBareLineBreak(op.Value) {
			return false
		}
		for i := 0; i < len(op.Name); i++ {
			if c := op.Name[i]; c <= ' ' || c >= 0x7f || c == ':' {
				return false
			}
		}
	}
	return true
}

// hasBareLineBreak returns true when value contains a CR, LF or CR LF that is not followed by SP or HT.
func hasBareLineBreak(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c != '\r' && c != '\n' {
			continue
		}
		if c == '\r' && i+1 < len(value) && value[i+1] == '\n' {
			i++
		}
		if i+1 == len(value) || (value[i+1] != ' ' && value[i+1] != '\t') {
			return true
		}
	}
	return false
}

// hasInsertOps returns true when changeInsertOps or addOps add header fields
func hasInsertOps(changeInsertOps []header.Op, addOps []header.Op) bool {
	if len(addOps) > 0 {
		return true
	}
	for _, op := range changeInsertOps {
		if op.Kind == header.KindInsert {
			return true
		}
	}
	return false
}
