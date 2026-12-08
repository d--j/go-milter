package milterutil

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/transform"
)

const cr = '\r'
const lf = '\n'
const sp = ' '
const nul = '\000'

// CrLfToLfTransformer is a [transform.Transformer] that replaces all CR LF and single CR in src to LF in dst.
type CrLfToLfTransformer struct {
	prevCR bool
}

func (t *CrLfToLfTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if c == lf {
			if t.prevCR {
				nSrc++
				t.prevCR = false
				continue
			}
		}
		t.prevCR = c == cr
		if t.prevCR {
			c = lf
		}
		dst[nDst] = c
		nDst++
		nSrc++
	}
	if nSrc < len(src) { // should never happen since we do not add data, but let's be safe
		err = transform.ErrShortDst
	}
	// if the last char in src is cr then there might be a lf coming
	if err == nil && !atEOF && len(src) > 0 && src[len(src)-1] == cr {
		err = transform.ErrShortSrc
		nSrc--
		nDst--
		return
	}
	return
}

func (t *CrLfToLfTransformer) Reset() {
	t.prevCR = false
}

var _ transform.Transformer = (*CrLfToLfTransformer)(nil)

// CrLfCanonicalizationTransformer is a [transform.Transformer] that replaces line endings in src with CR LF line endings in dst.
type CrLfCanonicalizationTransformer struct {
	prev byte
}

func (t *CrLfCanonicalizationTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if c == lf {
			if t.prev != cr {
				if len(dst) <= nDst+1 {
					err = transform.ErrShortDst
					return
				}
				dst[nDst] = cr
				nDst++
			}
		} else if c == cr {
			if !atEOF && len(src) <= nSrc+1 {
				err = transform.ErrShortSrc
				return
			}
			if (atEOF && len(src) == nSrc+1) || src[nSrc+1] != lf {
				if len(dst) <= nDst+1 {
					err = transform.ErrShortDst
					return
				}
				dst[nDst] = c
				nDst++
				c = lf
			}
		}
		dst[nDst] = c
		nDst++
		nSrc++
		t.prev = c
	}
	if nSrc < len(src) {
		err = transform.ErrShortDst
	}
	return
}

func (t *CrLfCanonicalizationTransformer) Reset() {
	t.prev = 0
}

var _ transform.Transformer = (*CrLfCanonicalizationTransformer)(nil)

// DoublePercentTransformer is a [transform.Transformer] that replaces all % in src with %% in dst.
type DoublePercentTransformer struct {
	transform.NopResetter
}

func (t *DoublePercentTransformer) Transform(dst, src []byte, _ bool) (nDst, nSrc int, err error) {
	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if c == '%' {
			if len(dst) <= nDst+1 {
				err = transform.ErrShortDst
				return
			}
			dst[nDst] = c
			nDst++
		}
		dst[nDst] = c
		nDst++
		nSrc++
	}
	if nSrc < len(src) {
		err = transform.ErrShortDst
	}
	return
}

var _ transform.Transformer = (*DoublePercentTransformer)(nil)

// SkipDoublePercentTransformer is a [transform.Transformer] that replaces all %% in src to % in dst.
// Single % signs are left as-is.
type SkipDoublePercentTransformer struct {
	prevPercent       bool
	prevDoublePercent bool
}

func (t *SkipDoublePercentTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if c == '%' {
			if t.prevPercent && !t.prevDoublePercent {
				t.prevDoublePercent = true
				nSrc++
				continue
			}
		}
		t.prevPercent = c == '%'
		t.prevDoublePercent = false
		dst[nDst] = c
		nDst++
		nSrc++
	}
	if nSrc < len(src) { // should never happen since we do not add data, but let's be safe
		err = transform.ErrShortDst
	}
	// if the last char in src is a lonely % then there might be a % coming
	if err == nil && !atEOF && len(src) > 0 && t.prevPercent && !t.prevDoublePercent {
		err = transform.ErrShortSrc
		t.prevPercent = false
		nSrc--
		nDst--
		return
	}
	return
}

func (t *SkipDoublePercentTransformer) Reset() {
	t.prevPercent = false
	t.prevDoublePercent = false
}

var _ transform.Transformer = (*SkipDoublePercentTransformer)(nil)

// SMTPReplyTransformer is a [transform.Transformer] that reads src and produces a valid SMTP response (including multi-line handling).
// It automatically handles RFC 2034 (Enhanced Error Codes) multiline handling (repeating the enhanced code on each line).
//
// This transformer does not handle CR LF canonicalization, but it needs src to be properly encoded in this way.
//
// When you use this Transformer in a [transform.Chain] it can only handle lines with a maximum of 128 bytes.
//
// It needs to see the LF at the end of a line before it can write the line's prefix ("550-" or "550 "),
// so a whole line has to fit into src. [transform.String] and [transform.Bytes] work with lines of any length,
// but [transform.NewReader] and [transform.NewWriter] use a 4096 byte buffer: a longer line makes them fail with
// [transform.ErrShortSrc]. Use [MaximumLineLengthTransformer] (after CR LF canonicalization) to limit the line length.
type SMTPReplyTransformer struct {
	rfc2034 string
	Code    uint16
	init    bool
}

var errStartWithLF = errors.New("SMTP reply cannot start with LF")

// FindEnhancedErrorCodeEnd tries to find the end of an RFC 2034 enhanced error code in src.
// It returns the index of the first byte after the enhanced error code.
// If no enhanced error code is found it returns -1.
// The space after the enhanced error code is included in the return value.
func FindEnhancedErrorCodeEnd(src []byte, code uint16) int {
	if len(src) > 5 { // "1.1.1 " is the smallest enhanced error code

		// check class
		switch src[0] {
		case '2', '4', '5':
			if src[1] != '.' || code/100 != uint16(src[0]-'0') {
				return -1
			}
		default:
			return -1
		}

		// check subject
		subject := 2
		i := 2
	loop:
		for ; i < len(src)-1; i++ {
			switch src[i] {
			case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
				// no leading zeros allowed
				if src[i] == '0' && i == 2 && (src[i+1] >= '0' && src[i+1] <= '9') {
					return -1
				}
				if src[i+1] == '.' {
					i++
					subject = i
					i++
					break loop
				}
			default:
				return -1
			}
		}
		if subject > 5 { // X.YYY. is the biggest valid length
			return -1
		}

		// check detail
		for ; i < len(src)-1; i++ {
			if i > subject+3 {
				return -1
			}
			switch src[i] {
			case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
				// no leading zeros allowed
				if src[i] == '0' && i == subject+1 && (src[i+1] >= '0' && src[i+1] <= '9') {
					return -1
				}
				// We expect the enhanced error code to be followed by a sp
				// Looks like RFC 2034 does not enforce this, but we do
				if src[i+1] == ' ' {
					return i + 2
				}
			default:
				return -1
			}
		}
	}
	return -1
}

func (t *SMTPReplyTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	if !t.init && (t.Code < 100 || t.Code > 599) {
		return 0, 0, fmt.Errorf("milter: %d is not a valid SMTP code", t.Code)
	}
	// special case: empty string
	if atEOF && !t.init && len(src) == 0 {
		if len(dst) <= nDst+4 {
			return 0, 0, transform.ErrShortDst
		}
		nDst += copy(dst[nDst:], fmt.Sprintf("%d ", t.Code))
		return
	}

	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if !t.init || c == lf {
			// we write up to 1 (LF) + 4 (code and separator) + len(t.rfc2034) + 1 (first char) bytes,
			// copy would silently truncate the prefix when dst does not have enough room
			if len(dst) < nDst+6+len(t.rfc2034) {
				err = transform.ErrShortDst
				return
			}
			if !t.init && c == lf {
				err = errStartWithLF
				return
			}
			// determine if there is a newline following
			newline := false
			for peek := nSrc + 1; peek < len(src); peek++ {
				if src[peek] == lf {
					newline = true
					break
				}
			}
			// request more data when there might be more data, and we did not find a newline
			if !atEOF && !newline {
				err = transform.ErrShortSrc
				return
			}
			// insert \n before the SMTP code
			if t.init {
				dst[nDst] = c
				nDst++
				nSrc++
			}
			if newline {
				nDst += copy(dst[nDst:], fmt.Sprintf("%d-%s", t.Code, t.rfc2034))
			} else {
				nDst += copy(dst[nDst:], fmt.Sprintf("%d %s", t.Code, t.rfc2034))
			}
			// first char is missing
			if !t.init {
				t.init = true
				dst[nDst] = c
				nDst++
				nSrc++
				// extract enhanced error code from the first line
				if escEnd := FindEnhancedErrorCodeEnd(src, t.Code); escEnd > -1 {
					t.rfc2034 = string(src[:escEnd])
				}
			}
		} else {
			dst[nDst] = c
			nDst++
			nSrc++
		}
	}
	if nSrc < len(src) {
		err = transform.ErrShortDst
	}
	return
}

func (t *SMTPReplyTransformer) Reset() {
	t.init = false
	t.rfc2034 = ""
}

var _ transform.Transformer = (*SMTPReplyTransformer)(nil)

// SingleLineSMTPReplyTransformer is a [transform.Transformer] that reverts the multi-line formatting of
// [FormatResponse]: it reads an SMTP reply in src (e.g. "550-5.7.1 a\r\n550 5.7.1 b") and joins all its lines into
// a single-line reply in dst ("550 5.7.1 a b").
//
// CR LF, single CR and single LF in src are line breaks.
// It removes the SMTP code of every line and the RFC 2034 enhanced status code that [SMTPReplyTransformer] repeated on
// every line but the first. Lines get joined with a SP, except when the previous line was split by
// [MaximumLineLengthTransformer] because it was too long (then there was no SP to begin with).
// MaximumLength is the line length that was used for splitting, 0 means [DefaultMaximumLineLength].
//
// The line length of dst is not limited. It does not un-escape "%%", chain it with [SkipDoublePercentTransformer] for that.
type SingleLineSMTPReplyTransformer struct {
	MaximumLength uint
	state         int
	code          [3]byte
	enhanced      []byte
	lineLen       uint
}

const (
	singleLineStateReplyStart = iota
	singleLineStateLineStart
	singleLineStateInLine
)

// singleLinePeek is how many bytes SingleLineSMTPReplyTransformer looks ahead at the start of a line:
// the SMTP code with the separator ("550-") and the longest enhanced status code ("5.999.999 ") plus one byte.
const singleLinePeek = 4 + 11

var errInvalidSMTPReply = errors.New("milter: invalid SMTP reply")

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func (t *SingleLineSMTPReplyTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	maxLen := t.MaximumLength
	if maxLen == 0 {
		maxLen = DefaultMaximumLineLength
	}
	if maxLen < utf8.UTFMax {
		return 0, 0, errWrongMaximumLineLength
	}
	for nSrc < len(src) {
		switch t.state {
		case singleLineStateReplyStart, singleLineStateLineStart:
			rest := src[nSrc:]
			if len(rest) < singleLinePeek && !atEOF && bytes.IndexAny(rest, "\r\n") == -1 {
				return nDst, nSrc, transform.ErrShortSrc
			}
			line := rest
			if i := bytes.IndexAny(line, "\r\n"); i > -1 {
				line = line[:i]
			}
			skip := 0
			if t.state == singleLineStateReplyStart {
				if len(line) < 4 || !isDigit(line[0]) || !isDigit(line[1]) || !isDigit(line[2]) || (line[3] != '-' && line[3] != ' ') {
					return nDst, nSrc, errInvalidSMTPReply
				}
				if len(dst) < nDst+4 {
					return nDst, nSrc, transform.ErrShortDst
				}
				copy(t.code[:], line[:3])
				code := uint16(line[0]-'0')*100 + uint16(line[1]-'0')*10 + uint16(line[2]-'0')
				if end := FindEnhancedErrorCodeEnd(line[4:], code); end > -1 {
					t.enhanced = bytes.Clone(line[4 : 4+end])
				}
				nDst += copy(dst[nDst:], line[:3])
				dst[nDst] = sp
				nDst++
				skip = 4
			} else {
				if len(line) >= 4 && bytes.Equal(line[:3], t.code[:]) && (line[3] == '-' || line[3] == ' ') {
					skip = 4
				}
				// the enhanced status code is repeated on every line, we only need it once
				if len(t.enhanced) > 0 && bytes.HasPrefix(line[skip:], t.enhanced) {
					skip += len(t.enhanced)
				}
				// MaximumLineLengthTransformer splits lines that are too long without regard to word boundaries
				if t.lineLen < maxLen-utf8.UTFMax+1 {
					if nDst >= len(dst) {
						return nDst, nSrc, transform.ErrShortDst
					}
					dst[nDst] = sp
					nDst++
				}
			}
			nSrc += skip
			t.lineLen = 0
			t.state = singleLineStateInLine
		case singleLineStateInLine:
			c := src[nSrc]
			// CR LF, single CR and single LF are line breaks
			if c == cr {
				if nSrc+1 == len(src) && !atEOF {
					return nDst, nSrc, transform.ErrShortSrc
				}
				nSrc++
				if nSrc < len(src) && src[nSrc] == lf {
					nSrc++
				}
				t.state = singleLineStateLineStart
				continue
			} else if c == lf {
				nSrc++
				t.state = singleLineStateLineStart
				continue
			}
			if nDst >= len(dst) {
				return nDst, nSrc, transform.ErrShortDst
			}
			dst[nDst] = c
			nDst++
			nSrc++
			t.lineLen++
		}
	}
	if atEOF && t.state == singleLineStateReplyStart {
		return nDst, nSrc, errInvalidSMTPReply
	}
	return nDst, nSrc, nil
}

func (t *SingleLineSMTPReplyTransformer) Reset() {
	t.state = singleLineStateReplyStart
	t.enhanced = nil
	t.lineLen = 0
}

var _ transform.Transformer = (*SingleLineSMTPReplyTransformer)(nil)

// DefaultMaximumLineLength is the maximum line length (in bytes) that will be used by [MaximumLineLengthTransformer]
// when its MaximumLength value is zero.
// The SMTP protocol theoretically allows up to 1000 bytes. We default to 950 bytes since some MTAs do forceful line
// breaks at lower limits (e.g., 980 bytes).
const DefaultMaximumLineLength = 950

var errWrongMaximumLineLength = errors.New("MaximumLength must be 4 or more")

// MaximumLineLengthTransformer is a [transform.Transformer] that splits src into lines of at most MaximumLength bytes.
//
// CR and LF are considered new line indicators. They do not count to the line length.
//
// This transformer can handle UTF-8 input.
// Because of this we actually start trying to split lines at MaximumLength - 3 bytes.
// This way we can ensure that one line is never bigger than MaximumLength bytes.
type MaximumLineLengthTransformer struct {
	MaximumLength uint
	length        uint
}

func (t *MaximumLineLengthTransformer) Transform(dst, src []byte, _ bool) (nDst, nSrc int, err error) {
	if t.MaximumLength == 0 {
		t.MaximumLength = DefaultMaximumLineLength
	}
	if t.MaximumLength < utf8.UTFMax {
		return 0, 0, errWrongMaximumLineLength
	}

	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		isCrOfLf := c == cr || c == lf
		// break when we find a valid UTF8 rune start near the end of the line
		// or when we reach the maximum (then the string has invalid UTF-8 anyway)
		if !isCrOfLf && ((t.length > t.MaximumLength-utf8.UTFMax && utf8.RuneStart(c)) || (t.length >= t.MaximumLength)) {
			if len(dst) <= nDst+2 {
				err = transform.ErrShortDst
				return
			}
			nDst += copy(dst[nDst:], "\r\n")
			t.length = 0
		}
		dst[nDst] = c
		nDst++
		nSrc++
		if isCrOfLf {
			t.length = 0
		} else {
			t.length++
		}
	}
	if nSrc < len(src) {
		err = transform.ErrShortDst
	}
	return
}

func (t *MaximumLineLengthTransformer) Reset() {
	t.length = 0
}

var _ transform.Transformer = (*MaximumLineLengthTransformer)(nil)

// NewlineToSpaceTransformer is a [transform.Transformer] that replaces all CR LF, single CR and single LF in src to SP in dst.
// No state survives the end of src (atEOF), so a pending CR does not affect a later transformation, even without Reset.
// It is UTF-8 safe because UTF-8 does not allow ASCII bytes in the middle of a rune.
type NewlineToSpaceTransformer struct {
	prevCR bool
}

func (t *NewlineToSpaceTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if c == lf {
			if t.prevCR {
				nSrc++
				t.prevCR = false
				continue
			}
			c = sp
		}
		t.prevCR = c == cr
		if t.prevCR {
			c = sp
		}
		dst[nDst] = c
		nDst++
		nSrc++
	}
	if nSrc < len(src) { // should never happen since we do not add data, but let's be safe
		err = transform.ErrShortDst
	}
	// if the last char in src is cr then there might be a lf coming
	if err == nil && !atEOF && len(src) > 0 && src[len(src)-1] == cr {
		err = transform.ErrShortSrc
		nSrc--
		nDst--
		return
	}
	// src is consumed and there is no more input: an LF of the next value must not get swallowed
	// when the transformer gets re-used without Reset. On ErrShortDst we keep the state, the caller calls us again.
	if err == nil && atEOF {
		t.prevCR = false
	}
	return
}

func (t *NewlineToSpaceTransformer) Reset() {
	t.prevCR = false
}

var _ transform.Transformer = (*NewlineToSpaceTransformer)(nil)

// NulToSpTransformer is a [transform.Transformer] that replaces all NUL bytes to SP in dst.
// It is UTF-8 safe because UTF-8 does not allow zero bytes in the middle of a rune.
type NulToSpTransformer struct {
	transform.NopResetter
}

func (t *NulToSpTransformer) Transform(dst, src []byte, _ bool) (nDst, nSrc int, err error) {
	for nDst < len(dst) && nSrc < len(src) {
		c := src[nSrc]
		if c == nul {
			dst[nDst] = sp
		} else {
			dst[nDst] = c
		}
		nDst++
		nSrc++
	}
	if nSrc < len(src) {
		err = transform.ErrShortDst
	}
	return
}

var _ transform.Transformer = (*NulToSpTransformer)(nil)

// HeaderValueFoldingTransformer is a [transform.Transformer] that makes sure that every line break in src is followed by
// SP or HT in dst: it adds a HT after a line break that is not followed by SP or HT.
// CR LF, single CR and single LF in src are line breaks, dst uses LF line endings.
// It removes lines that are empty or only consist of SP and HT, and all line breaks at the end of src.
//
// A line break without whitespace after it would end a header field, and the rest of the value would become
// a new header field of its own (header injection).
// An empty line would end the header section. A line of only whitespace is obsolete syntax (RFC 5322 section 4.2),
// some parsers might also treat it as the end of the header section.
//
// The whitespace after a line break gets buffered until the transformer knows whether the line has other content.
type HeaderValueFoldingTransformer struct {
	inBreak bool   // we read line breaks, but we did not write them yet
	ws      []byte // the whitespace after the last line break that we did not write yet
	wsPos   int    // the number of bytes of ws that we already wrote
	lfDone  bool   // we already wrote the LF of the pending line break
	prevCR  bool   // the last byte was a CR, so an LF that follows it belongs to the same line break
}

func (t *HeaderValueFoldingTransformer) Transform(dst, src []byte, atEOF bool) (nDst, nSrc int, err error) {
	for nSrc < len(src) {
		c := src[nSrc]
		if c == cr || c == lf {
			if c == cr || !t.prevCR {
				// a new line break: the line before it was empty or whitespace only, if we are already in a break
				t.inBreak = true
				t.ws = t.ws[:0]
			}
			t.prevCR = c == cr
			nSrc++
			continue
		}
		t.prevCR = false
		if t.inBreak {
			if c == sp || c == '\t' {
				t.ws = append(t.ws, c)
				nSrc++
				continue
			}
			// c is the first content of the line: write the line break, and the whitespace before c or a HT
			if !t.lfDone {
				if nDst >= len(dst) {
					return nDst, nSrc, transform.ErrShortDst
				}
				dst[nDst] = lf
				nDst++
				t.lfDone = true
			}
			if len(t.ws) == 0 {
				if nDst >= len(dst) {
					return nDst, nSrc, transform.ErrShortDst
				}
				dst[nDst] = '\t'
				nDst++
			}
			for t.wsPos < len(t.ws) {
				if nDst >= len(dst) {
					return nDst, nSrc, transform.ErrShortDst
				}
				dst[nDst] = t.ws[t.wsPos]
				nDst++
				t.wsPos++
			}
			t.inBreak, t.lfDone, t.ws, t.wsPos = false, false, t.ws[:0], 0
		}
		if nDst >= len(dst) {
			return nDst, nSrc, transform.ErrShortDst
		}
		dst[nDst] = c
		nDst++
		nSrc++
	}
	if atEOF {
		// pending line breaks and whitespace-only lines at the end of src get dropped
		t.Reset()
	}
	return nDst, nSrc, nil
}

func (t *HeaderValueFoldingTransformer) Reset() {
	t.inBreak, t.lfDone, t.prevCR = false, false, false
	t.ws, t.wsPos = t.ws[:0], 0
}

var _ transform.Transformer = (*HeaderValueFoldingTransformer)(nil)

// CrLfToLf is a helper that uses [CrLfToLfTransformer] to replace all line endings with only LF.
// It also replaces NUL bytes with SP.
//
// postfix wants LF lines endings for header values. Using CRLF results in double CR sequences.
func CrLfToLf(s string) string {
	t := transform.Chain(&NulToSpTransformer{}, &CrLfToLfTransformer{})
	dst, _, _ := transform.String(t, s)
	return dst
}

// NewlineToSpace replaces all CR LF, LF, CR and NUL in s with SP.
//
// Sendmail does not like newlines in quarantine reasons.
func NewlineToSpace(s string) string {
	t := transform.Chain(&NulToSpTransformer{}, &NewlineToSpaceTransformer{})
	dst, _, _ := transform.String(t, s)
	return dst
}

// FoldHeaderValue converts s to the milter wire format for header values: LF line endings, no NUL bytes
// (they get replaced with SP), every LF followed by SP or HT, no empty or whitespace-only lines and no LF at the end.
// See [HeaderValueFoldingTransformer].
func FoldHeaderValue(s string) string {
	if strings.IndexAny(s, "\r\n\x00") == -1 {
		return s
	}
	t := transform.Chain(&NulToSpTransformer{}, &HeaderValueFoldingTransformer{})
	dst, _, _ := transform.String(t, s)
	return dst
}
