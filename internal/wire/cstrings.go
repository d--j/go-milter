package wire

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// NULL terminator
const null = "\x00"

// ErrTooManyStrings is returned by [DecodeCStrings] when data contains more C style strings than allowed.
var ErrTooManyStrings = errors.New("too many strings")

// DecodeCStrings splits C style strings into a Go string slice.
// The last C style string in data can optionally not be terminated with a null-byte.
//
// DecodeCStrings returns [ErrTooManyStrings] (and no strings) when data contains more than maxStrings strings.
// It counts the strings before it splits data, so a packet full of null-bytes cannot make it allocate
// a huge slice (each string costs a 16-byte string header, so splitting n bytes can cost 16n bytes of memory).
func DecodeCStrings(data []byte, maxStrings int) ([]string, error) {
	if len(data) == 0 {
		return nil, nil
	}
	// strip the last null byte
	if data[len(data)-1] == 0 {
		data = data[0 : len(data)-1]
	}
	if n := bytes.Count(data, []byte{0}) + 1; n > maxStrings {
		return nil, fmt.Errorf("%w: got %d, maximum is %d", ErrTooManyStrings, n, maxStrings)
	}
	return strings.Split(string(data), null), nil
}

// ReadCString reads and returns a C style string from []byte.
// If data does not contain a null-byte the whole data-slice is returned as string
func ReadCString(data []byte) string {
	before, _, ok := bytes.Cut(data, []byte{0})
	if !ok {
		return string(data)
	}
	return string(before)
}

// AppendCString appends a C style string to the buffer and returns it (like append does).
// It is assumed that s does not contain null-bytes.
func AppendCString(dest []byte, s string) []byte {
	dest = append(dest, s...)
	dest = append(dest, 0x00)
	return dest
}
