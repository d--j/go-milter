package header

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func outputDiff(diff []fieldDiff) string {
	s := strings.Builder{}
	for i, d := range diff {
		s.WriteString(fmt.Sprintf("%02d %02d ", i, d.index))
		switch d.kind {
		case KindEqual:
			s.WriteString("equal  ")
		case KindInsert:
			s.WriteString("insert ")
		case KindChange:
			s.WriteString("change ")
		}
		s.WriteString(fmt.Sprintf("(c:%s raw:%q idx:%d)\n", d.field.CanonicalKey, d.field.Raw, d.field.Index))
	}
	return s.String()
}

func Test_diffFields(t *testing.T) {
	orig := testHeader()
	addOne := testHeader()
	addOne.Add("X-Test", "1")
	addOneInFront := testHeader()
	fields := addOneInFront.Fields()
	fields.Next()
	fields.InsertBefore("X-Test", "1")
	equals := []fieldDiff{
		{KindEqual, orig.fields[0], 0},
		{KindEqual, orig.fields[1], 1},
		{KindEqual, orig.fields[2], 2},
		{KindEqual, orig.fields[3], 3},
	}
	complexChanges := testHeader()
	fields = complexChanges.Fields()
	for fields.Next() {
		fields.InsertBefore("X-Test", "1")
		fields.InsertAfter("X-Test", "1")
		if fields.CanonicalKey() == "Subject" {
			fields.Set("changed")
		}
		if fields.CanonicalKey() == "Date" {
			fields.Replace("X-Test", "1")
		}
	}
	xTest := Field{-1, "X-Test", []byte("X-Test: 1"), false}
	subjectChanged := Field{2, "Subject", []byte("subject: changed"), false}
	dateDel := Field{3, "Date", []byte("DATE:"), false}

	type args struct {
		orig    []*Field
		changed []*Field
	}
	tests := []struct {
		name      string
		args      args
		wantDiffs []fieldDiff
	}{
		{"equal", args{orig.fields, orig.fields}, equals},
		{"add-one", args{orig.fields, addOne.fields}, append(equals, fieldDiff{KindInsert, &xTest, 3})},
		{"add-one-in-front", args{orig.fields, addOneInFront.fields}, append([]fieldDiff{{KindInsert, &xTest, -1}}, equals...)},
		{"complex", args{orig.fields, complexChanges.fields}, []fieldDiff{
			{KindInsert, &xTest, -1},
			equals[0],
			{KindInsert, &xTest, 0},
			{KindInsert, &xTest, 0},
			equals[1],
			{KindInsert, &xTest, 1},
			{KindInsert, &xTest, 1},
			{KindChange, &subjectChanged, 2},
			{KindInsert, &xTest, 2},
			{KindInsert, &xTest, 2},
			{KindChange, &dateDel, 3},
			{KindInsert, &xTest, 3},
			{KindInsert, &xTest, 3},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if gotDiffs := diffFields(tt.args.orig, tt.args.changed, -1); !reflect.DeepEqual(gotDiffs, tt.wantDiffs) {
				t.Errorf("diffFields() = %s, want %s", outputDiff(gotDiffs), outputDiff(tt.wantDiffs))
			}
		})
	}
}

func TestDiff(t *testing.T) {
	orig := testHeader()
	addOne := testHeader()
	addOne.Add("X-Test", "1")
	addOneInFront := testHeader()
	fields := addOneInFront.Fields()
	fields.Next()
	fields.InsertBefore("X-Test", "1")
	complexChanges := testHeader()
	fields = complexChanges.Fields()
	for fields.Next() {
		fields.InsertBefore("X-Test", "1")
		fields.InsertAfter("X-Test", "1")
		if fields.CanonicalKey() == "Subject" {
			fields.Set("changed")
		}
		if fields.CanonicalKey() == "Date" {
			fields.Replace("X-Test", "1")
		}
	}
	type args struct {
		orig    *Header
		changed *Header
	}
	tests := []struct {
		name                string
		args                args
		wantChangeInsertOps []Op
		wantAddOps          []Op
	}{
		{"equal", args{orig, orig}, nil, nil},
		{"add-one", args{orig, addOne}, nil, []Op{{Index: 5, Name: "X-Test", Value: " 1"}}},
		{"add-one-in-front", args{orig, addOneInFront}, []Op{{Kind: KindInsert, Index: 1, Name: "X-Test", Value: " 1"}}, nil},
		{"complex", args{orig, complexChanges}, []Op{
			{Kind: KindInsert, Index: 1, Name: "X-Test", Value: " 1"},
			{Kind: KindInsert, Index: 2, Name: "X-Test", Value: " 1"},
			{Kind: KindInsert, Index: 2, Name: "X-Test", Value: " 1"},
			{Kind: KindInsert, Index: 3, Name: "X-Test", Value: " 1"},
			{Kind: KindInsert, Index: 3, Name: "X-Test", Value: " 1"},
			{Kind: KindChange, Index: 1, Name: "subject", Value: " changed"},
			{Kind: KindInsert, Index: 4, Name: "X-Test", Value: " 1"},
			{Kind: KindInsert, Index: 4, Name: "X-Test", Value: " 1"},
			{Kind: KindChange, Index: 1, Name: "DATE", Value: ""},
		}, []Op{
			{Index: 5, Name: "X-Test", Value: " 1"},
			{Index: 6, Name: "X-Test", Value: " 1"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotChangeInsertOps, gotAddOps := Diff(tt.args.orig, tt.args.changed)
			if !reflect.DeepEqual(gotChangeInsertOps, tt.wantChangeInsertOps) {
				t.Errorf("Diff() gotChangeInsertOps = %+v, want %+v", gotChangeInsertOps, tt.wantChangeInsertOps)
			}
			if !reflect.DeepEqual(gotAddOps, tt.wantAddOps) {
				t.Errorf("Diff() gotAddOps = %+v, want %+v", gotAddOps, tt.wantAddOps)
			}
		})
	}
}

func TestRecreate(t *testing.T) {
	orig := testHeader()
	addOne := testHeader()
	addOne.Add("X-Test", "1")
	delFirst := testHeader()
	delFirstF := delFirst.Fields()
	delFirstF.Next()
	delFirstF.Del()
	type args struct {
		orig    *Header
		changed *Header
	}
	tests := []struct {
		name                string
		args                args
		wantChangeInsertOps []Op
		wantAddOps          []Op
	}{
		{"equal", args{orig, orig}, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
			{Kind: KindChange, Index: 1, Name: "subject", Value: ""},
			{Kind: KindChange, Index: 1, Name: "DATE", Value: ""},
		}, []Op{
			{Index: 0, Name: "From", Value: " <root@localhost>"},
			{Index: 1, Name: "To", Value: "  <root@localhost>, <nobody@localhost>"},
			{Index: 2, Name: "subject", Value: " =?UTF-8?Q?=F0=9F=9F=A2?="},
			{Index: 3, Name: "DATE", Value: "\tWed, 01 Mar 2023 15:47:33 +0100"},
		}},
		{"add-one", args{orig, addOne}, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
			{Kind: KindChange, Index: 1, Name: "subject", Value: ""},
			{Kind: KindChange, Index: 1, Name: "DATE", Value: ""},
		}, []Op{
			{Index: 0, Name: "From", Value: " <root@localhost>"},
			{Index: 1, Name: "To", Value: "  <root@localhost>, <nobody@localhost>"},
			{Index: 2, Name: "subject", Value: " =?UTF-8?Q?=F0=9F=9F=A2?="},
			{Index: 3, Name: "DATE", Value: "\tWed, 01 Mar 2023 15:47:33 +0100"},
			{Index: 4, Name: "X-Test", Value: " 1"},
		}},
		{"del-first", args{orig, delFirst}, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
			{Kind: KindChange, Index: 1, Name: "subject", Value: ""},
			{Kind: KindChange, Index: 1, Name: "DATE", Value: ""},
		}, []Op{
			{Index: 0, Name: "To", Value: "  <root@localhost>, <nobody@localhost>"},
			{Index: 1, Name: "subject", Value: " =?UTF-8?Q?=F0=9F=9F=A2?="},
			{Index: 2, Name: "DATE", Value: "\tWed, 01 Mar 2023 15:47:33 +0100"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotChangeInsertOps, gotAddOps := Recreate(tt.args.orig, tt.args.changed)
			if !reflect.DeepEqual(gotChangeInsertOps, tt.wantChangeInsertOps) {
				t.Errorf("Recreate() gotChangeInsertOps = %+v, want %+v", gotChangeInsertOps, tt.wantChangeInsertOps)
			}
			if !reflect.DeepEqual(gotAddOps, tt.wantAddOps) {
				t.Errorf("Recreate() gotAddOps = %+v, want %+v", gotAddOps, tt.wantAddOps)
			}
		})
	}
}

func TestDiffOrRecreate(t *testing.T) {
	orig := testHeader()
	type args struct {
		recreate bool
		orig     *Header
		changed  *Header
	}
	tests := []struct {
		name                string
		args                args
		wantChangeInsertOps []Op
		wantAddOps          []Op
	}{
		{"diff", args{false, orig, orig}, nil, nil},
		{"recreate", args{true, orig, orig}, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
			{Kind: KindChange, Index: 1, Name: "subject", Value: ""},
			{Kind: KindChange, Index: 1, Name: "DATE", Value: ""},
		}, []Op{
			{Index: 0, Name: "From", Value: " <root@localhost>"},
			{Index: 1, Name: "To", Value: "  <root@localhost>, <nobody@localhost>"},
			{Index: 2, Name: "subject", Value: " =?UTF-8?Q?=F0=9F=9F=A2?="},
			{Index: 3, Name: "DATE", Value: "\tWed, 01 Mar 2023 15:47:33 +0100"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotChangeInsertOps, gotAddOps := DiffOrRecreate(tt.args.recreate, tt.args.orig, tt.args.changed)
			if !reflect.DeepEqual(gotChangeInsertOps, tt.wantChangeInsertOps) {
				t.Errorf("DiffOrRecreate() gotChangeInsertOps = %+v, want %+v", gotChangeInsertOps, tt.wantChangeInsertOps)
			}
			if !reflect.DeepEqual(gotAddOps, tt.wantAddOps) {
				t.Errorf("DiffOrRecreate() gotAddOps = %+v, want %+v", gotAddOps, tt.wantAddOps)
			}
		})
	}
}

func TestRecreatePrefix(t *testing.T) {
	orig := testHeader()
	// changes without inserts
	changeSubject := testHeader()
	f := changeSubject.Fields()
	for f.Next() {
		if f.CanonicalKey() == "Subject" {
			f.Set("changed")
		}
	}
	// insert after the second header field: From and To get recreated, Subject and Date stay untouched
	insertMiddle := testHeader()
	f = insertMiddle.Fields()
	f.Next()
	f.Next()
	f.InsertAfter("X-Test", "1")
	// insert at the top and change/delete fields below it
	insertTopChangeBelow := testHeader()
	f = insertTopChangeBelow.Fields()
	f.Next()
	f.InsertBefore("X-Top", "1")
	f.Next() // To
	f.Del()
	f.Next() // Subject
	f.Set("changed")
	// insert after the second header field and delete the first one
	insertMiddleDelFirst := testHeader()
	f = insertMiddleDelFirst.Fields()
	f.Next()
	f.Del()
	f.Next()
	f.InsertAfter("X-Test", "1")
	// a field that got replaced with a field of another name counts as inserted
	replaced := testHeader()
	f = replaced.Fields()
	f.Next()
	f.Next()
	f.Replace("X-Replaced", "1")
	tests := []struct {
		name                string
		changed             *Header
		wantChangeInsertOps []Op
		wantAddOps          []Op
	}{
		{"equal", orig, nil, nil},
		{"change-only", changeSubject, []Op{
			{Kind: KindChange, Index: 1, Name: "subject", Value: " changed"},
		}, nil},
		{"insert-middle", insertMiddle, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
		}, []Op{
			{Index: 0, Name: "From", Value: " <root@localhost>"},
			{Index: 1, Name: "To", Value: "  <root@localhost>, <nobody@localhost>"},
			{Index: 2, Name: "X-Test", Value: " 1"},
		}},
		{"insert-top-change-below", insertTopChangeBelow, []Op{
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
			{Kind: KindChange, Index: 1, Name: "subject", Value: " changed"},
		}, []Op{
			{Index: 0, Name: "X-Top", Value: " 1"},
		}},
		{"insert-middle-del-first", insertMiddleDelFirst, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
		}, []Op{
			{Index: 1, Name: "To", Value: "  <root@localhost>, <nobody@localhost>"},
			{Index: 2, Name: "X-Test", Value: " 1"},
		}},
		{"replaced", replaced, []Op{
			{Kind: KindChange, Index: 1, Name: "From", Value: ""},
			{Kind: KindChange, Index: 1, Name: "To", Value: ""},
		}, []Op{
			{Index: 0, Name: "From", Value: " <root@localhost>"},
			{Index: 1, Name: "X-Replaced", Value: " 1"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotChangeInsertOps, gotAddOps := RecreatePrefix(orig, tt.changed)
			if !reflect.DeepEqual(gotChangeInsertOps, tt.wantChangeInsertOps) {
				t.Errorf("RecreatePrefix() gotChangeInsertOps = %+v, want %+v", gotChangeInsertOps, tt.wantChangeInsertOps)
			}
			if !reflect.DeepEqual(gotAddOps, tt.wantAddOps) {
				t.Errorf("RecreatePrefix() gotAddOps = %+v, want %+v", gotAddOps, tt.wantAddOps)
			}
		})
	}
}

// TestDiff_applied checks bugs found by FuzzDiff: the header the MTA ends up with must be the changed header.
func TestDiff_applied(t *testing.T) {
	type change func(h *Header)
	tests := []struct {
		name   string
		orig   []string
		change change
	}{
		{"insert before and after first", []string{"A: 1", "B: 2"}, func(h *Header) {
			f := h.Fields()
			f.Next()
			f.InsertBefore("X", "x")
			f.InsertAfter("Y", "y")
		}},
		{"insert after deleted field", []string{"From: 1", "To: 2", "Subject: 3"}, func(h *Header) {
			f := h.Fields()
			f.Next()
			f.Next()
			f.InsertAfter("X", "x")
			f.Del()
		}},
		{"delete field with empty value", []string{"From: 1", "X-Empty:"}, func(h *Header) {
			f := h.Fields()
			f.Next()
			f.Next()
			f.Del()
		}},
		{"replace and delete", []string{"From: 1", "From: 2"}, func(h *Header) {
			f := h.Fields()
			f.Next()
			f.Replace("To", "x")
			f.Del()
		}},
		{"add and delete", []string{"From: 1"}, func(h *Header) {
			h.Add("To", "x")
			f := h.Fields()
			f.Next()
			f.Next()
			f.Del()
		}},
		{"replace with empty value", []string{"From: 1"}, func(h *Header) {
			f := h.Fields()
			f.Next()
			f.Replace("From", "")
		}},
		{"append more than 100 headers", []string{"From: 1", "To: 2"}, func(h *Header) {
			for i := 0; i < 150; i++ {
				h.Add(fmt.Sprintf("X-Add-%03d", i), "v")
			}
		}},
		{"append more than 100 headers after a change", []string{"From: 1", "To: 2"}, func(h *Header) {
			h.Set("To", "changed")
			for i := 0; i < 150; i++ {
				h.Add(fmt.Sprintf("X-Add-%03d", i), "v")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := &Header{}
			for _, raw := range tt.orig {
				key, _, _ := strings.Cut(raw, ":")
				orig.AddRaw(key, []byte(raw))
			}
			changed := orig.Copy()
			tt.change(changed)
			want := wantHeader(changed)
			for _, model := range []mtaModel{{deletedStays: true, hiddenReceived: true}, {deletedStays: false, hiddenReceived: true}} {
				changeInsertOps, addOps := Diff(orig, changed)
				h := newMtaHeader(model, orig)
				h.applyOps(changeInsertOps, addOps)
				if got := h.visible(); !equalStrings(got, want) {
					t.Errorf("Diff with %+v: ops %+v %+v got %q, want %q", model, changeInsertOps, addOps, got, want)
				}
			}
			changeInsertOps, addOps := RecreatePrefix(orig, changed)
			h := newMtaHeader(mtaModel{}, orig)
			h.applyRecreatePrefixOps(changeInsertOps, addOps)
			if got := h.visible(); !equalStrings(got, want) {
				t.Errorf("RecreatePrefix: ops %+v %+v got %q, want %q", changeInsertOps, addOps, got, want)
			}
		})
	}
}
