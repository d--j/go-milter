package header

import "bytes"

const (
	KindEqual = iota
	KindChange
	KindInsert
)

// sameRaw returns true when c (a field of the changed header) still is the unchanged field o.
// A deleted field of a header with an empty value has the same raw bytes as the original, so we also need to check
// the deleted flag.
func sameRaw(o, c *Field) bool {
	return bytes.Equal(o.Raw, c.Raw) && o.deleted == c.deleted
}

// needsReinsert returns true when the change from o to c cannot be sent as SMFIR_CHGHEADER: the field name changed
// (a HeaderFields.Replace call) or the new value is empty but the field is not deleted (an empty value in
// SMFIR_CHGHEADER deletes the field). Diff sends those as a deletion of o and an insert of c.
func needsReinsert(o, c *Field) bool {
	return !sameRaw(o, c) && (c.Key() != o.Key() || (!c.deleted && c.Value() == ""))
}

type fieldDiff struct {
	kind  int
	field *Field
	index int
}

func diffFieldsMiddle(orig []*Field, changed []*Field, index int) (diffs []fieldDiff) {
	// either orig and changed are empty or the first element is different
	origLen, changedLen := len(orig), len(changed)
	changedI := 0
	switch {
	case origLen == 0 && changedLen == 0:
		return nil
	case origLen == 0:
		// orig empty -> everything must be inserts
		for _, c := range changed {
			diffs = append(diffs, fieldDiff{KindInsert, c, index})
		}
		return
	case changedLen == 0:
		// This should not happen since we do not delete headerField entries
		// but if the user completely replaces the headers it could indeed happen.
		// Panic in this case so the programming error surfaces.
		panic("internal structure error: do not completely replace transaction.Headers – use its methods to alter it")
	default: // origLen > 0 && changedLen > 0
		o := orig[0]
		if o.Index < 0 {
			panic("internal structure error: all elements in orig need to have an index bigger than -1: do not completely replace transaction.Headers – use its methods to alter it")
		}
		// find o.index in changed
		for i, c := range changed {
			if c.Index == o.Index {
				index = o.Index
				changedI = i
				for i = 0; i < changedI; i++ {
					diffs = append(diffs, fieldDiff{KindInsert, changed[i], index - 1})
				}
				if sameRaw(o, changed[changedI]) {
					diffs = append(diffs, fieldDiff{KindEqual, o, o.Index})
				} else if !needsReinsert(o, changed[changedI]) {
					diffs = append(diffs, fieldDiff{KindChange, changed[changedI], o.Index})
				} else {
					// A HeaderFields.Replace call with another key, or a change to an empty value
					// (a change with an empty value would delete the field): delete the original
					diffs = append(diffs, fieldDiff{
						kind: KindChange,
						field: &Field{
							Index:        o.Index,
							CanonicalKey: o.CanonicalKey,
							Raw:          []byte(o.Key() + ":"),
						},
						index: o.Index,
					})
					// insert changed in front of deleted header
					diffs = append(diffs, fieldDiff{KindInsert, &Field{
						Index:        -1,
						CanonicalKey: changed[changedI].CanonicalKey,
						Raw:          changed[changedI].Raw,
						deleted:      changed[changedI].deleted,
					}, index})
				}
				changedI++
				break
			} else if c.Index > o.Index {
				panic("internal structure error: index of original was not found in changed: do not completely replace transaction.Headers – use its methods to alter it")
			}
		}
		// We only consumed the first element of orig. index stays o.Index: inserts directly after o
		// (with an empty rest of orig) must go after o, not after the field following o.
		restDiffs := diffFields(orig[1:], changed[changedI:], index)
		if len(restDiffs) > 0 {
			diffs = append(diffs, restDiffs...)
		}
		return
	}
}

func diffFields(orig []*Field, changed []*Field, index int) (diffs []fieldDiff) {
	origLen, changedLen := len(orig), len(changed)
	// find common prefix
	commonPrefixLen, commonSuffixLen := 0, 0
	for i := 0; i < origLen && i < changedLen; i++ {
		if !sameRaw(orig[i], changed[i]) || orig[i].Index != changed[i].Index {
			break
		}
		commonPrefixLen += 1
		index = orig[i].Index
	}
	// find common suffix (down to the commonPrefixLen element)
	i, j := origLen-1, changedLen-1
	for i > commonPrefixLen-1 && j > commonPrefixLen-1 {
		if !sameRaw(orig[i], changed[j]) || orig[i].Index != changed[j].Index {
			break
		}
		commonSuffixLen += 1
		i--
		j--
	}
	for i := 0; i < commonPrefixLen; i++ {
		diffs = append(diffs, fieldDiff{KindEqual, orig[i], orig[i].Index})
	}
	// find the changed parts, recursively calls diffFields afterwards
	middleDiffs := diffFieldsMiddle(orig[commonPrefixLen:origLen-commonSuffixLen], changed[commonPrefixLen:changedLen-commonSuffixLen], index)
	if len(middleDiffs) > 0 {
		diffs = append(diffs, middleDiffs...)
	}
	for i := origLen - commonSuffixLen; i < origLen; i++ {
		diffs = append(diffs, fieldDiff{KindEqual, orig[i], orig[i].Index})
	}
	return
}

type Op struct {
	Kind  int
	Index int
	Name  string
	Value string
}

// Diff finds differences between orig and changed.
// The differences are expressed as change and insert operations – to be mapped to milter modification actions.
// Deletions are changes to an empty value.
func Diff(orig *Header, changed *Header) (changeInsertOps []Op, addOps []Op) {
	origFields := orig.Fields()
	origLen := origFields.Len()
	origIndexByKeyCounter := make(map[string]int)
	origIndexByKey := make([]int, origLen)
	for i := 0; origFields.Next(); i++ {
		origIndexByKeyCounter[origFields.CanonicalKey()] += 1
		origIndexByKey[i] = origIndexByKeyCounter[origFields.CanonicalKey()]
	}
	diffs := diffFields(orig.fields, changed.fields, -1)
	for _, diff := range diffs {
		switch diff.kind {
		case KindInsert:
			if diff.field.deleted {
				// a new field that got deleted again: nothing to insert
				continue
			}
			idx := diff.index + 2
			if idx-1 >= origLen {
				// The consumer inserts add ops at Index (plus a constant offset) to append them at the end.
				// Increase the index with every add op (like Recreate does), so that the index grows with the
				// header list and every header gets appended after the previous one, however many we add.
				addOps = append(addOps, Op{
					Index: idx + len(addOps),
					Name:  diff.field.Key(),
					Value: diff.field.Value(),
				})
			} else {
				changeInsertOps = append(changeInsertOps, Op{
					Kind:  KindInsert,
					Index: idx,
					Name:  diff.field.Key(),
					Value: diff.field.Value(),
				})
			}
		case KindChange:
			if diff.index < origLen {
				changeInsertOps = append(changeInsertOps, Op{
					Kind:  KindChange,
					Index: origIndexByKey[diff.index],
					Name:  diff.field.Key(),
					Value: diff.field.Value(),
				})
			} else { // should not happen but just make adds out of it
				addOps = append(addOps, Op{
					Index: diff.index + 1,
					Name:  diff.field.Key(),
					Value: diff.field.Value(),
				})
			}
		}
	}

	return
}

// Recreate deletes all headers of orig and adds all headers of changed.
func Recreate(orig *Header, changed *Header) (changeInsertOps []Op, addOps []Op) {
	origIndexByKeyCounter := make(map[string]int)
	origFields := orig.Fields()
	for i := 0; origFields.Next(); i++ {
		origIndexByKeyCounter[origFields.CanonicalKey()] += 1
		changeInsertOps = append(changeInsertOps, Op{
			Kind:  KindChange,
			Index: origIndexByKeyCounter[origFields.CanonicalKey()],
			Name:  origFields.Key(),
			Value: "",
		})
	}
	changedFields := changed.Fields()
	i := 0
	for changedFields.Next() {
		if changedFields.IsDeleted() {
			continue
		}
		addOps = append(addOps, Op{
			Index: i,
			Name:  changedFields.Key(),
			Value: changedFields.Value(),
		})
		i++
	}

	return
}

// RecreatePrefix is for MTAs that can only insert header fields at the very top (Stalwart before v1.1.0).
// It deletes the header fields of orig that are above the last inserted header field of changed and returns them
// together with the new header fields as addOps (in the order they should appear, the caller needs to insert them
// at the top in reverse order). Header fields below the last inserted header field are only changed or deleted in
// place, so their raw values stay untouched.
// When changed does not insert header fields, RecreatePrefix returns the result of Diff.
func RecreatePrefix(orig *Header, changed *Header) (changeInsertOps []Op, addOps []Op) {
	last := -1
	for i, f := range changed.fields {
		if f.deleted {
			continue
		}
		if f.Index < 0 || f.Index >= len(orig.fields) || needsReinsert(orig.fields[f.Index], f) {
			last = i
		}
	}
	if last < 0 {
		return Diff(orig, changed)
	}
	inPrefix := make(map[int]bool)
	for _, f := range changed.fields[:last+1] {
		if f.Index >= 0 {
			inPrefix[f.Index] = true
		}
	}
	byIndex := make(map[int]*Field)
	for _, f := range changed.fields {
		if f.Index >= 0 {
			byIndex[f.Index] = f
		}
	}
	// the caller applies changeInsertOps in reverse order, so the same-name index of each op is still the original one
	counter := make(map[string]int)
	for i, o := range orig.fields {
		counter[o.CanonicalKey]++
		c, ok := byIndex[i]
		switch {
		case inPrefix[i] || !ok || c.deleted || c.CanonicalKey != o.CanonicalKey:
			changeInsertOps = append(changeInsertOps, Op{Kind: KindChange, Index: counter[o.CanonicalKey], Name: o.Key(), Value: ""})
		case !bytes.Equal(c.Raw, o.Raw):
			changeInsertOps = append(changeInsertOps, Op{Kind: KindChange, Index: counter[o.CanonicalKey], Name: c.Key(), Value: c.Value()})
		}
	}
	for i, f := range changed.fields[:last+1] {
		if f.deleted {
			continue
		}
		addOps = append(addOps, Op{Index: i, Name: f.Key(), Value: f.Value()})
	}
	return
}

// DiffOrRecreate is a convenience method that either calls Diff or Recreate
func DiffOrRecreate(recreate bool, orig *Header, changed *Header) (changeInsertOps []Op, addOps []Op) {
	if recreate {
		return Recreate(orig, changed)
	}
	return Diff(orig, changed)
}
