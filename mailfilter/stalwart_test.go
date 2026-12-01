package mailfilter

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/d--j/go-milter"
)

type stalwartHeader struct{ name, value string }

// stalwartApplyHeaders simulates how Stalwart (v1.0.3, apply_milter_modifications in
// crates/smtp/src/inbound/milter/message.rs) applies header modifications to the headers of a message.
func stalwartApplyHeaders(headers []stalwartHeader, mods []*milter.ModifyAction) []stalwartHeader {
	type change struct {
		index    int
		name     string
		value    string
		isChange bool
	}
	var changes []change
	needsRewrite := false
	for _, mod := range mods {
		switch mod.Type {
		case milter.ActionAddHeader:
			changes = append(changes, change{0, mod.HeaderName, mod.HeaderValue, false})
		case milter.ActionInsertHeader:
			changes = append(changes, change{int(mod.HeaderIndex), mod.HeaderName, mod.HeaderValue, false})
			needsRewrite = true
		case milter.ActionChangeHeader:
			exists := false
			for _, h := range headers {
				if strings.EqualFold(h.name, mod.HeaderName) {
					exists = true
				}
			}
			if mod.HeaderValue == "" || exists {
				changes = append(changes, change{int(mod.HeaderIndex), mod.HeaderName, mod.HeaderValue, true})
				needsRewrite = true
			} else {
				changes = append(changes, change{0, mod.HeaderName, mod.HeaderValue, false})
			}
		}
	}
	if !needsRewrite {
		// header changes get prepended in order
		result := make([]stalwartHeader, 0, len(changes)+len(headers))
		for _, c := range changes {
			result = append(result, stalwartHeader{c.name, c.value})
		}
		return append(result, headers...)
	}
	result := append([]stalwartHeader(nil), headers...)
	for _, c := range changes {
		if c.isChange {
			count := 0
			for pos, h := range result {
				if strings.EqualFold(h.name, c.name) {
					count++
					if count == c.index {
						if c.value != "" {
							result[pos].value = c.value
						} else {
							result = append(result[:pos], result[pos+1:]...)
						}
						break
					}
				}
			}
		} else {
			headerPos := 0
			if c.index > 0 {
				count := 0
				for pos, h := range result {
					if strings.EqualFold(h.name, c.name) {
						headerPos = pos
						count++
						if count == c.index {
							break
						}
					}
				}
			}
			result = append(result[:headerPos], append([]stalwartHeader{{c.name, c.value}}, result[headerPos:]...)...)
		}
	}
	return result
}

func formatStalwartHeaders(headers []stalwartHeader) string {
	var b strings.Builder
	for _, h := range headers {
		b.WriteString(h.name)
		b.WriteString(":")
		b.WriteString(h.value)
		b.WriteString("\n")
	}
	return b.String()
}

func Test_transaction_sendModifications_Stalwart(t *testing.T) {
	t.Parallel()
	defaultOrig := []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}}
	tests := []struct {
		name     string
		orig     []stalwartHeader // defaultOrig when nil
		decider  DecisionModificationFunc
		want     []stalwartHeader
		wantMods int
	}{
		{"add at end", nil, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().Add("X-ADD1", "Test")
			trx.Headers().Add("X-ADD2", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}, {"X-ADD1", " Test"}, {"X-ADD2", " Test"}}, 14},
		{"insert in middle", nil, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "Subject" {
					f.InsertBefore("X-Middle1", "Test")
					f.InsertBefore("X-Middle2", "Test")
				}
			}
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"X-Middle1", " Test"}, {"X-Middle2", " Test"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}}, 8},
		{"insert repeated name", nil, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "Date" {
					f.InsertBefore("Received", " c")
				}
			}
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Received", " c"}, {"Date", " now"}}, 11},
		{"change delete and add", nil, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().SetSubject("changed")
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "To" {
					f.Del()
				}
			}
			trx.Headers().Add("X-ADD1", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"Received", " a"}, {"Subject", " changed"}, {"Received", " b"}, {"Date", " now"}, {"X-ADD1", " Test"}}, 12},
		// no inserts: we do not need to re-create the headers
		{"change only", nil, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().SetSubject("changed")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " changed"}, {"Received", " b"}, {"Date", " now"}}, 1},
		// a prepend does not touch the other headers
		{"prepend", nil, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			f.Next()
			f.InsertBefore("X-Top", "Test")
			return Accept, nil
		}, []stalwartHeader{{"X-Top", " Test"}, {"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}}, 1},
		// headers below the insertion point keep their raw value
		{"insert keeps tail", []stalwartHeader{{"From", " <>"}, {"Subject", "\ttabbed"}, {"X-Two", "  two"}}, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			f.Next()
			f.InsertAfter("X-Second", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"X-Second", " Test"}, {"Subject", "\ttabbed"}, {"X-Two", "  two"}}, 3},
		// we cannot re-send a header with an invalid name, so we accept the wrong position of the added header
		{"invalid original header name", []stalwartHeader{{"From", " <>"}, {"Bad Name", " x"}}, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().Add("X-ADD1", "Test")
			return Accept, nil
		}, []stalwartHeader{{"X-ADD1", " Test"}, {"From", " <>"}, {"Bad Name", " x"}}, 1},
		// re-sending an original value with a bare CR would turn the CR into a line break and inject a new
		// header field, so we do not re-send it and accept the wrong position of the added header
		{"original header value with bare CR", []stalwartHeader{{"From", " <>"}, {"Subject", " invoice\rAuthentication-Results: forged"}}, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().Add("X-Verdict", "clean")
			return Accept, nil
		}, []stalwartHeader{{"X-Verdict", " clean"}, {"From", " <>"}, {"Subject", " invoice\rAuthentication-Results: forged"}}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			orig := tt.orig
			if orig == nil {
				orig = defaultOrig
			}
			b, s := newMockBackend()
			t.Cleanup(func() { b.transaction.cleanup() })
			// feed the raw header values as they are
			b.leadingSpace = true
			s.macros.Set(milter.MacroDaemonName, "Stalwart v1.0.3")
			_, _ = b.Connect("host", "tcp4", 25, "127.0.0.1", s.mod)
			_, _ = b.MailFrom("", "", s.mod)
			_, _ = b.RcptTo("root@localhost", "", s.mod)
			for _, h := range orig {
				_, _ = b.Header(h.name, h.value, s.mod)
			}
			b.transaction.makeDecision(context.Background(), tt.decider)
			if b.transaction.decisionErr != nil {
				t.Fatal(b.transaction.decisionErr)
			}
			if err := b.transaction.sendModifications(s.mod); err != nil {
				t.Fatal(err)
			}
			got := stalwartApplyHeaders(orig, s.modifications)
			if formatStalwartHeaders(got) != formatStalwartHeaders(tt.want) {
				t.Errorf("Stalwart would produce\n%swant\n%s", formatStalwartHeaders(got), formatStalwartHeaders(tt.want))
			}
			if len(s.modifications) != tt.wantMods {
				t.Errorf("got %d modifications, want %d", len(s.modifications), tt.wantMods)
			}
		})
	}
}

func Test_transaction_sendModifications_StalwartInsertError(t *testing.T) {
	t.Parallel()
	b, s := newMockBackend()
	t.Cleanup(func() { b.transaction.cleanup() })
	s.macros.Set(milter.MacroDaemonName, "Stalwart v1.0.3")
	_, _ = b.Connect("host", "tcp4", 25, "127.0.0.1", s.mod)
	// without original headers, the added header is the only header modification
	b.transaction.makeDecision(context.Background(), func(_ context.Context, trx Trx) (Decision, error) {
		trx.Headers().Add("X-Add", "Test")
		return Accept, nil
	})
	s.actErr = errors.New("insert failed")
	if err := b.transaction.sendModifications(s.mod); !errors.Is(err, s.actErr) {
		t.Fatal("sendModifications() did not return the error of InsertHeader")
	}
}

// stalwartLibmilterApplyHeaders simulates how Stalwart v1.1.0 and later (apply_milter_modifications in
// crates/smtp/src/inbound/milter/message.rs) apply header modifications to the headers of a message.
func stalwartLibmilterApplyHeaders(headers []stalwartHeader, mods []*milter.ModifyAction) []stalwartHeader {
	value := func(v string) string {
		if !strings.HasPrefix(v, " ") && !strings.HasPrefix(v, "\t") {
			return " " + v
		}
		return v
	}
	result := append([]stalwartHeader(nil), headers...)
	for _, mod := range mods {
		switch mod.Type {
		case milter.ActionAddHeader:
			result = append(result, stalwartHeader{mod.HeaderName, value(mod.HeaderValue)})
		case milter.ActionInsertHeader:
			pos := min(int(mod.HeaderIndex), len(result))
			result = append(result[:pos], append([]stalwartHeader{{mod.HeaderName, value(mod.HeaderValue)}}, result[pos:]...)...)
		case milter.ActionChangeHeader:
			occurrence := max(int(mod.HeaderIndex), 1)
			pos := -1
			for i, h := range result {
				if strings.EqualFold(h.name, mod.HeaderName) {
					occurrence--
					if occurrence == 0 {
						pos = i
						break
					}
				}
			}
			switch {
			case pos >= 0 && mod.HeaderValue == "":
				result = append(result[:pos], result[pos+1:]...)
			case pos >= 0:
				result[pos].value = value(mod.HeaderValue)
			case mod.HeaderValue != "":
				result = append(result, stalwartHeader{mod.HeaderName, value(mod.HeaderValue)})
			}
		}
	}
	return result
}

func Test_transaction_sendModifications_StalwartLibmilter(t *testing.T) {
	t.Parallel()
	defaultOrig := []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}}
	tests := []struct {
		name     string
		orig     []stalwartHeader // defaultOrig when nil
		decider  DecisionModificationFunc
		want     []stalwartHeader
		wantMods int
	}{
		{"add at end", nil, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().Add("X-ADD1", "Test")
			trx.Headers().Add("X-ADD2", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}, {"X-ADD1", " Test"}, {"X-ADD2", " Test"}}, 2},
		{"insert in middle", nil, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "Subject" {
					f.InsertBefore("X-Middle1", "Test")
					f.InsertBefore("X-Middle2", "Test")
				}
			}
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"X-Middle1", " Test"}, {"X-Middle2", " Test"}, {"Subject", " test"}, {"Received", " b"}, {"Date", " now"}}, 2},
		{"insert repeated name", nil, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "Date" {
					f.InsertBefore("Received", " c")
				}
			}
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"To", " <to@example.com>"}, {"Received", " a"}, {"Subject", " test"}, {"Received", " b"}, {"Received", " c"}, {"Date", " now"}}, 1},
		{"change delete and add", nil, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().SetSubject("changed")
			f := trx.Headers().Fields()
			for f.Next() {
				if f.CanonicalKey() == "To" {
					f.Del()
				}
			}
			trx.Headers().Add("X-ADD1", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"Received", " a"}, {"Subject", " changed"}, {"Received", " b"}, {"Date", " now"}, {"X-ADD1", " Test"}}, 3},
		// header fields do not get re-sent, so they keep their raw values
		{"insert keeps whitespace", []stalwartHeader{{"From", " <>"}, {"Subject", "\ttabbed"}, {"X-Two", "  two"}}, func(_ context.Context, trx Trx) (Decision, error) {
			f := trx.Headers().Fields()
			f.Next()
			f.Next()
			f.InsertAfter("X-Third", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"Subject", "\ttabbed"}, {"X-Third", " Test"}, {"X-Two", "  two"}}, 1},
		// header fields that cannot be re-sent do not matter anymore
		{"invalid original header name", []stalwartHeader{{"From", " <>"}, {"Bad Name", " x"}}, func(_ context.Context, trx Trx) (Decision, error) {
			trx.Headers().Add("X-ADD1", "Test")
			return Accept, nil
		}, []stalwartHeader{{"From", " <>"}, {"Bad Name", " x"}, {"X-ADD1", " Test"}}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			orig := tt.orig
			if orig == nil {
				orig = defaultOrig
			}
			b, s := newMockBackend()
			t.Cleanup(func() { b.transaction.cleanup() })
			b.leadingSpace = true
			s.macros.Set(milter.MacroDaemonName, "Stalwart v1.2.2")
			_, _ = b.Connect("host", "tcp4", 25, "127.0.0.1", s.mod)
			_, _ = b.MailFrom("", "", s.mod)
			_, _ = b.RcptTo("root@localhost", "", s.mod)
			for _, h := range orig {
				_, _ = b.Header(h.name, h.value, s.mod)
			}
			b.transaction.makeDecision(context.Background(), tt.decider)
			if b.transaction.decisionErr != nil {
				t.Fatal(b.transaction.decisionErr)
			}
			if err := b.transaction.sendModifications(s.mod); err != nil {
				t.Fatal(err)
			}
			got := stalwartLibmilterApplyHeaders(orig, s.modifications)
			if formatStalwartHeaders(got) != formatStalwartHeaders(tt.want) {
				t.Errorf("Stalwart would produce\n%swant\n%s", formatStalwartHeaders(got), formatStalwartHeaders(tt.want))
			}
			if len(s.modifications) != tt.wantMods {
				t.Errorf("got %d modifications, want %d", len(s.modifications), tt.wantMods)
			}
		})
	}
}
