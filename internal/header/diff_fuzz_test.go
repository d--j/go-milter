package header

import (
	"fmt"
	"net/textproto"
	"strings"
	"testing"
)

// mtaModel is a reference implementation of how an MTA applies the milter header modification actions
// SMFIR_CHGHEADER and SMFIR_INSHEADER to its header list.
//
// It models Postfix (hiddenReceived, deleted headers get removed) and legacy Stalwart (no hidden header).
// It does not model Sendmail: Sendmail has more header entries in its list that it does not send to the milter,
// and they count for the SMFIR_INSHEADER index, so on Sendmail inserted headers can land at other positions
// (see the comment about Sendmail in mailfilter/transaction.go).
type mtaModel struct {
	// deletedStays keeps a deleted header in the list (marked as deleted), where it still counts for the indexes
	// of SMFIR_CHGHEADER and SMFIR_INSHEADER. Postfix removes deleted headers from the list. The ops must work
	// with both variants.
	deletedStays bool
	// hiddenReceived models Postfix: it puts its own Received header at the top of the list
	// but does not send it to the milter. It counts for the index of SMFIR_INSHEADER.
	hiddenReceived bool
}

type mtaField struct {
	key     string
	raw     string
	deleted bool
	hidden  bool
}

type mtaHeader struct {
	model  mtaModel
	fields []*mtaField
}

func newMtaHeader(model mtaModel, orig *Header) *mtaHeader {
	h := &mtaHeader{model: model}
	if model.hiddenReceived {
		h.fields = append(h.fields, &mtaField{key: "Received", raw: "Received: by mta", hidden: true})
	}
	for _, f := range orig.fields {
		h.fields = append(h.fields, &mtaField{key: f.CanonicalKey, raw: string(f.Raw)})
	}
	return h
}

// change applies SMFIR_CHGHEADER: index is 1-based and per canonical header name.
// An empty value deletes the header. When there is no such header, a non-empty value gets added at the end.
func (h *mtaHeader) change(index int, name, value string) {
	key := textproto.CanonicalMIMEHeaderKey(name)
	n := 0
	for i, f := range h.fields {
		if f.key != key || f.hidden {
			continue
		}
		n++
		if n != index {
			continue
		}
		if value == "" {
			if h.model.deletedStays {
				f.deleted = true
			} else {
				h.fields = append(h.fields[:i], h.fields[i+1:]...)
			}
		} else {
			f.raw = name + ":" + value
			f.deleted = false
		}
		return
	}
	if value != "" {
		h.fields = append(h.fields, &mtaField{key: key, raw: name + ":" + value})
	}
}

// insert applies SMFIR_INSHEADER: the new header goes after the index-th header (0 means at the very top).
func (h *mtaHeader) insert(index int, name, value string) {
	f := &mtaField{key: textproto.CanonicalMIMEHeaderKey(name), raw: name + ":" + value}
	index = max(0, min(index, len(h.fields)))
	h.fields = append(h.fields[:index], append([]*mtaField{f}, h.fields[index:]...)...)
}

func (h *mtaHeader) visible() []string {
	var out []string
	for _, f := range h.fields {
		if !f.hidden && !f.deleted {
			out = append(out, f.raw)
		}
	}
	return out
}

// applyOps applies the ops like mailfilter's transaction does for Sendmail and Postfix.
func (h *mtaHeader) applyOps(changeInsertOps, addOps []Op) {
	for i := len(changeInsertOps) - 1; i > -1; i-- {
		op := changeInsertOps[i]
		if op.Kind == KindInsert {
			h.insert(op.Index, op.Name, op.Value)
		} else {
			h.change(op.Index, op.Name, op.Value)
		}
	}
	for _, op := range addOps {
		h.insert(op.Index+len(changeInsertOps)+100, op.Name, op.Value)
	}
}

// applyRecreatePrefixOps applies the ops of RecreatePrefix like mailfilter's transaction does for Stalwart before v1.1.0:
// change ops in reverse, then all add ops at the very top in reverse.
func (h *mtaHeader) applyRecreatePrefixOps(changeInsertOps, addOps []Op) {
	for i := len(changeInsertOps) - 1; i > -1; i-- {
		op := changeInsertOps[i]
		if op.Kind == KindInsert {
			h.insert(op.Index, op.Name, op.Value)
		} else {
			h.change(op.Index, op.Name, op.Value)
		}
	}
	for i := len(addOps) - 1; i > -1; i-- {
		h.insert(0, addOps[i].Name, addOps[i].Value)
	}
}

var fuzzHeaderKeys = []string{"From", "To", "to", "Subject", "X-A", "x-a", "Received", "DKIM-Signature"}
var fuzzHeaderValues = []string{" v", "", " ", " w", "\tx", " y\r\n z", "u", " v"}

func fuzzKey(b byte) string   { return fuzzHeaderKeys[int(b)%len(fuzzHeaderKeys)] }
func fuzzValue(b byte) string { return fuzzHeaderValues[int(b>>4)%len(fuzzHeaderValues)] }

// fuzzOrigHeader builds the header the MTA sent us: every byte is one header field.
func fuzzOrigHeader(spec []byte) *Header {
	h := &Header{}
	for _, b := range spec {
		key := fuzzKey(b)
		h.AddRaw(key, []byte(key+":"+fuzzValue(b)))
	}
	return h
}

// fuzzChangeHeader changes a copy of orig with the public methods of [Header] and [Fields], driven by program.
func fuzzChangeHeader(orig *Header, program []byte) (*Header, string) {
	h := orig.Copy()
	var log strings.Builder
	fields := h.Fields().(*Fields)
	valid := false
	for len(program) >= 2 {
		op, arg := program[0], program[1]
		program = program[2:]
		key, value := fuzzKey(arg), fuzzValue(arg)
		switch op % 8 {
		case 0:
			valid = fields.Next()
			if !valid {
				fields = h.Fields().(*Fields)
			}
			fmt.Fprintf(&log, "Next()=%v; ", valid)
			continue
		case 6:
			h.Add(key, value)
			fmt.Fprintf(&log, "h.Add(%q, %q); ", key, value)
			continue
		case 7:
			h.Set(key, value)
			fmt.Fprintf(&log, "h.Set(%q, %q); ", key, value)
			continue
		}
		if !valid {
			continue
		}
		switch op % 8 {
		case 1:
			fields.Set(value)
			fmt.Fprintf(&log, "f.Set(%q); ", value)
		case 2:
			fields.Del()
			log.WriteString("f.Del(); ")
		case 3:
			fields.Replace(key, value)
			fmt.Fprintf(&log, "f.Replace(%q, %q); ", key, value)
		case 4:
			fields.InsertBefore(key, value)
			fmt.Fprintf(&log, "f.InsertBefore(%q, %q); ", key, value)
		case 5:
			fields.InsertAfter(key, value)
			fmt.Fprintf(&log, "f.InsertAfter(%q, %q); ", key, value)
		}
	}
	return h, log.String()
}

func wantHeader(changed *Header) []string {
	var out []string
	for _, f := range changed.fields {
		if !f.deleted {
			out = append(out, string(f.Raw))
		}
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// FuzzDiff checks that the MTA ends up with exactly the changed header when it applies the ops of
// Diff, Recreate and RecreatePrefix to the original header.
func FuzzDiff(f *testing.F) {
	f.Add([]byte{0, 1, 3, 2}, []byte{})
	f.Add([]byte{0, 1, 3, 2}, []byte{0, 0, 1, 0x10})
	f.Add([]byte{0, 1, 3, 2}, []byte{0, 0, 4, 4})
	f.Add([]byte{0, 1, 3, 2}, []byte{0, 0, 0, 0, 5, 4, 2, 0})
	f.Add([]byte{0, 1, 3, 2}, []byte{0, 0, 3, 4, 0, 0, 2, 0})
	f.Add([]byte{1, 2, 1, 2}, []byte{0, 0, 0, 0, 0, 0, 2, 0, 6, 1, 7, 3})
	f.Add([]byte{}, []byte{6, 0, 6, 1})
	f.Add([]byte{4, 5, 4}, []byte{0, 0, 0, 0, 2, 0, 4, 5, 0, 0, 1, 0x20})
	f.Fuzz(func(t *testing.T, origSpec []byte, program []byte) {
		if len(origSpec) > 32 || len(program) > 64 {
			return
		}
		orig := fuzzOrigHeader(origSpec)
		changed, log := fuzzChangeHeader(orig, program)
		want := wantHeader(changed)

		models := []mtaModel{{deletedStays: true, hiddenReceived: true}, {deletedStays: false, hiddenReceived: true}}
		for _, model := range models {
			changeInsertOps, addOps := Diff(orig, changed)
			h := newMtaHeader(model, orig)
			h.applyOps(changeInsertOps, addOps)
			if got := h.visible(); !equalStrings(got, want) {
				t.Fatalf("Diff with %+v\norig    %q\nprogram %s\nops     %+v %+v\ngot     %q\nwant    %q", model, wantHeader(orig), log, changeInsertOps, addOps, got, want)
			}

			changeInsertOps, addOps = Recreate(orig, changed)
			h = newMtaHeader(model, orig)
			h.applyOps(changeInsertOps, addOps)
			if got := h.visible(); !equalStrings(got, want) {
				t.Fatalf("Recreate with %+v\norig    %q\nprogram %s\nops     %+v %+v\ngot     %q\nwant    %q", model, wantHeader(orig), log, changeInsertOps, addOps, got, want)
			}
		}

		// Stalwart before v1.1.0 removes deleted headers and has no hidden Received header in the list
		stalwart := mtaModel{deletedStays: false, hiddenReceived: false}
		changeInsertOps, addOps := RecreatePrefix(orig, changed)
		h := newMtaHeader(stalwart, orig)
		h.applyRecreatePrefixOps(changeInsertOps, addOps)
		if got := h.visible(); !equalStrings(got, want) {
			t.Fatalf("RecreatePrefix\norig    %q\nprogram %s\nops     %+v %+v\ngot     %q\nwant    %q", wantHeader(orig), log, changeInsertOps, addOps, got, want)
		}
	})
}
