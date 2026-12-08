package milterutil

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/transform"
)

// fuzzChunks splits data into three chunks at the positions a and b (wrapped to the length of data).
func fuzzChunks(data []byte, a, b uint16) [][]byte {
	i := int(a) % (len(data) + 1)
	j := int(b) % (len(data) + 1)
	if i > j {
		i, j = j, i
	}
	return [][]byte{data[:i], data[i:j], data[j:]}
}

// streamTransform drives tr like a streaming reader would: it hands the chunks one by one to Transform
// (with atEOF set only for the last one) and starts with a dst buffer of only dstSize bytes.
// It grows dst when tr cannot make progress. It fails t when tr violates the [transform.Transformer] contract.
func streamTransform(t *testing.T, tr transform.Transformer, chunks [][]byte, dstSize int) ([]byte, error) {
	t.Helper()
	tr.Reset()
	if dstSize < 1 {
		dstSize = 1
	}
	dst := make([]byte, dstSize)
	var out, src []byte
	total, next, atEOF := 0, 0, false
	for _, c := range chunks {
		total += len(c)
	}
	feed := func() {
		if next < len(chunks) {
			src = append(src, chunks[next]...)
			next++
		}
		atEOF = next == len(chunks)
	}
	feed()
	for iter := 0; ; iter++ {
		if iter > 8*(total+len(chunks)+32) {
			t.Fatalf("%T makes no progress: output so far %q, src left %q", tr, out, src)
		}
		nDst, nSrc, err := tr.Transform(dst, src, atEOF)
		if nDst < 0 || nDst > len(dst) || nSrc < 0 || nSrc > len(src) {
			t.Fatalf("%T.Transform returned out of range nDst=%d (len %d) nSrc=%d (len %d)", tr, nDst, len(dst), nSrc, len(src))
		}
		out = append(out, dst[:nDst]...)
		src = src[nSrc:]
		switch {
		case err == nil:
			if len(src) != 0 {
				t.Fatalf("%T.Transform returned nil error but did not consume %q", tr, src)
			}
			if atEOF {
				return out, nil
			}
			feed()
		case errors.Is(err, transform.ErrShortDst):
			if nDst == 0 && nSrc == 0 {
				if len(dst) >= 1<<16 {
					t.Fatalf("%T.Transform returns ErrShortDst with a dst of %d bytes", tr, len(dst))
				}
				dst = make([]byte, 2*len(dst))
			}
		case errors.Is(err, transform.ErrShortSrc):
			if atEOF {
				t.Fatalf("%T.Transform returned ErrShortSrc at EOF with src %q", tr, src)
			}
			feed()
		default:
			return out, err
		}
	}
}

// checkStreamingChunks transforms the chunks in one go and one by one with a dst buffer of dstSize bytes
// and fails t if the results differ. It returns the result of the one-go transformation.
func checkStreamingChunks(t *testing.T, tr transform.Transformer, chunks [][]byte, dstSize int) ([]byte, error) {
	t.Helper()
	want, _, wantErr := transform.Bytes(tr, bytes.Join(chunks, nil))
	got, gotErr := streamTransform(t, tr, chunks, dstSize)
	if (wantErr == nil) != (gotErr == nil) {
		t.Fatalf("%T: one-go error %v, streaming error %v", tr, wantErr, gotErr)
	}
	if wantErr == nil && !bytes.Equal(want, got) {
		t.Fatalf("%T: one-go output %q, streaming output %q (chunks %q, dst size %d)", tr, want, got, chunks, dstSize)
	}
	return want, wantErr
}

// checkStreaming splits data into chunks at a and b and calls [checkStreamingChunks] with a small dst buffer.
func checkStreaming(t *testing.T, tr transform.Transformer, data []byte, a, b uint16, dstSize uint8) ([]byte, error) {
	t.Helper()
	return checkStreamingChunks(t, tr, fuzzChunks(data, a, b), int(dstSize%32)+1)
}

// checkReaderOutput is for the fuzz tests that read the two inputs through a [transform.Reader]:
// it checks that one-go transformation, streaming transformation with small dst buffers and the
// [transform.Reader] output (output) are all the same.
func checkReaderOutput(t *testing.T, tr transform.Transformer, input1, input2, output []byte) {
	t.Helper()
	for _, dstSize := range []int{1, 1 + (7*len(input1)+len(input2))%32} {
		want, err := checkStreamingChunks(t, tr, [][]byte{input1, input2}, dstSize)
		if err != nil {
			t.Fatalf("%T: one-go error %v, but transform.Reader succeeded", tr, err)
		}
		if !bytes.Equal(want, output) {
			t.Fatalf("%T: one-go output %q, transform.Reader output %q", tr, want, output)
		}
	}
}

func FuzzCrLfToLfTransformer_Transform(f *testing.F) {
	f.Add([]byte("\r\n"), []byte(""), true)
	f.Add([]byte("\r"), []byte("\n"), true)
	f.Add([]byte("one\r\ntwo"), []byte(""), true)
	f.Add([]byte("\r"), []byte(""), true)
	f.Add([]byte("one\rtwo"), []byte(""), true)
	f.Add([]byte("\n"), []byte(""), true)
	f.Add([]byte("one\ntwo"), []byte(""), true)
	f.Add([]byte("\r\r\n"), []byte(""), true)
	f.Add([]byte("\r\r"), []byte("\n"), true)
	f.Fuzz(func(t *testing.T, input1 []byte, input2 []byte, writeEmpty bool) {
		r, w := io.Pipe()
		go func() {
			if len(input1) > 0 || writeEmpty {
				if _, err := w.Write(input1); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if len(input2) > 0 || writeEmpty {
				if _, err := w.Write(input2); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			_ = w.Close()
		}()
		output, err := io.ReadAll(transform.NewReader(r, &CrLfToLfTransformer{}))
		if err != nil {
			t.Fatal(err)
		}
		checkReaderOutput(t, &CrLfToLfTransformer{}, input1, input2, output)
		if len(output) > len(input1)+len(input2) {
			t.Fatalf("output bigger than input %d > %d", len(output), len(input1)+len(input2))
		}
		if bytes.Contains(output, []byte("\r\n")) {
			t.Fatal("output contains \\r\\n")
		}
	})
}

func FuzzCrLfCanonicalizationTransformer_Transform(f *testing.F) {
	lineEndingRegexp := regexp.MustCompile("\r\n|\n\r|\r|\n")
	f.Add([]byte("\r\n"), []byte(""), true)
	f.Add([]byte("\r"), []byte("\n"), true)
	f.Add([]byte("one\r\ntwo"), []byte(""), true)
	f.Add([]byte("\r"), []byte(""), true)
	f.Add([]byte("one\rtwo"), []byte(""), true)
	f.Add([]byte("\n"), []byte(""), true)
	f.Add([]byte("one\ntwo"), []byte(""), true)
	f.Add([]byte("\r\r\n"), []byte(""), true)
	f.Add([]byte("\r\r"), []byte("\n"), true)
	f.Fuzz(func(t *testing.T, input1 []byte, input2 []byte, writeEmpty bool) {
		r, w := io.Pipe()
		go func() {
			if len(input1) > 0 || writeEmpty {
				if _, err := w.Write(input1); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if len(input2) > 0 || writeEmpty {
				if _, err := w.Write(input2); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			_ = w.Close()
		}()
		output, err := io.ReadAll(transform.NewReader(r, &CrLfCanonicalizationTransformer{}))
		if err != nil {
			t.Fatal(err)
		}
		checkReaderOutput(t, &CrLfCanonicalizationTransformer{}, input1, input2, output)
		if len(output) < len(input1)+len(input2) {
			t.Fatalf("output smaller than input %d < %d", len(output), len(input1)+len(input2))
		}
		lineEndings := lineEndingRegexp.FindAll(output, -1)
		for _, ending := range lineEndings {
			if !bytes.Equal(ending, []byte("\r\n")) {
				t.Fatalf("output contained wrong line ending: %q", ending)
			}
		}
	})
}

func FuzzMaximumLineLengthTransformer_Transform(f *testing.F) {
	lineEndingRegexp := regexp.MustCompile("\r\n|\n\r|\r|\n")
	f.Add(uint(20), []byte("\r\n"), []byte(""), true)
	f.Add(uint(4), []byte("\r"), []byte("\n"), true)
	f.Add(uint(20), []byte("one\r\ntwo"), []byte(""), true)
	f.Add(uint(20), []byte("\r"), []byte(""), true)
	f.Add(uint(20), []byte("one\rtwo"), []byte(""), true)
	f.Add(uint(20), []byte("\n"), []byte(""), true)
	f.Add(uint(20), []byte("one\ntwo"), []byte(""), true)
	f.Add(uint(20), []byte("\r\r\n"), []byte(""), true)
	f.Add(uint(20), []byte("\r\r"), []byte("\n"), true)
	f.Fuzz(func(t *testing.T, maxLineLength uint, input1 []byte, input2 []byte, writeEmpty bool) {
		if maxLineLength < 4 {
			return
		}
		r, w := io.Pipe()
		go func() {
			if len(input1) > 0 || writeEmpty {
				if _, err := w.Write(input1); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if len(input2) > 0 || writeEmpty {
				if _, err := w.Write(input2); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			_ = w.Close()
		}()
		output, err := io.ReadAll(transform.NewReader(r, &MaximumLineLengthTransformer{MaximumLength: maxLineLength}))
		if err != nil {
			t.Fatal(err)
		}
		checkReaderOutput(t, &MaximumLineLengthTransformer{MaximumLength: maxLineLength}, input1, input2, output)
		if len(output) < len(input1)+len(input2) {
			t.Fatalf("output smaller than input %d < %d", len(output), len(input1)+len(input2))
		}
		lines := lineEndingRegexp.Split(string(output), -1)
		for _, line := range lines {
			if len(line) > int(maxLineLength) {
				t.Fatalf("output contained line with more than %d bytes: %q", maxLineLength, line)
			}
		}
		if utf8.Valid(append(input1, input2...)) && !utf8.Valid(output) {
			t.Fatal("input is valid UTF-8 but output is not")
		}
	})
}

func FuzzSkipDoublePercentTransformer_Transform(f *testing.F) {
	f.Add([]byte("%"), []byte("%"), true)
	f.Add([]byte("%%"), []byte(""), true)
	f.Add([]byte(""), []byte("%"), true)
	f.Add([]byte(""), []byte("%%"), true)
	f.Fuzz(func(t *testing.T, input1 []byte, input2 []byte, writeEmpty bool) {
		r, w := io.Pipe()
		go func() {
			if len(input1) > 0 || writeEmpty {
				if _, err := w.Write(input1); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if len(input2) > 0 || writeEmpty {
				if _, err := w.Write(input2); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			_ = w.Close()
		}()
		output, err := io.ReadAll(transform.NewReader(r, &SkipDoublePercentTransformer{}))
		if err != nil {
			t.Fatal(err)
		}
		checkReaderOutput(t, &SkipDoublePercentTransformer{}, input1, input2, output)
		if len(output) > len(input1)+len(input2) {
			t.Fatalf("output bigger than input %d > %d", len(output), len(input1)+len(input2))
		}
		// "%%" becomes "%" from left to right, so "%%%" becomes "%%"
		if want := bytes.ReplaceAll(append(append([]byte(nil), input1...), input2...), []byte("%%"), []byte("%")); !bytes.Equal(output, want) {
			t.Fatalf("got %q, want %q", output, want)
		}
	})
}

func FuzzDoublePercentTransformer_Transform(f *testing.F) {
	f.Add([]byte("%"), []byte("%"), true)
	f.Add([]byte("%%"), []byte(""), true)
	f.Add([]byte(""), []byte("%"), true)
	f.Add([]byte(""), []byte("%%"), true)
	f.Fuzz(func(t *testing.T, input1 []byte, input2 []byte, writeEmpty bool) {
		r, w := io.Pipe()
		go func() {
			if len(input1) > 0 || writeEmpty {
				if _, err := w.Write(input1); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if len(input2) > 0 || writeEmpty {
				if _, err := w.Write(input2); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			_ = w.Close()
		}()
		output, err := io.ReadAll(transform.NewReader(r, &DoublePercentTransformer{}))
		if err != nil {
			t.Fatal(err)
		}
		checkReaderOutput(t, &DoublePercentTransformer{}, input1, input2, output)
		if len(output) < len(input1)+len(input2) {
			t.Fatalf("output smaller than input %d < %d", len(output), len(input1)+len(input2))
		}
		input := append(append([]byte(nil), input1...), input2...)
		if want := bytes.ReplaceAll(input, []byte("%"), []byte("%%")); !bytes.Equal(output, want) {
			t.Fatalf("got %q, want %q", output, want)
		}
		// SkipDoublePercentTransformer reverts DoublePercentTransformer
		if back, _, err := transform.Bytes(&SkipDoublePercentTransformer{}, output); err != nil || !bytes.Equal(back, input) {
			t.Fatalf("SkipDoublePercentTransformer(%q) = %q, %v, want %q", output, back, err, input)
		}
	})
}

func FuzzSMTPReplyTransformer_Transform(f *testing.F) {
	f.Add([]byte("\r\n"), []byte(""), true)
	f.Add([]byte("\r"), []byte("\n"), true)
	f.Add([]byte("one\r\ntwo"), []byte(""), true)
	f.Add([]byte("\r"), []byte(""), true)
	f.Add([]byte("one\rtwo"), []byte(""), true)
	f.Add([]byte("\n"), []byte(""), true)
	f.Add([]byte("one\ntwo"), []byte(""), true)
	f.Add([]byte("\r\r\n"), []byte(""), true)
	f.Add([]byte("\r\r"), []byte("\n"), true)
	f.Add([]byte("a long line"), []byte("a long line"), true)
	f.Fuzz(func(t *testing.T, input1 []byte, input2 []byte, writeEmpty bool) {
		// SMTPReplyTransformer needs CR LF line endings (only LF ends a line for it), and it needs to see the end of
		// each line in src: with a transform.Reader a line can be at most 4096 bytes long.
		// FormatResponse prepares its input the same way.
		prepare := func() transform.Transformer {
			return transform.Chain(&CrLfCanonicalizationTransformer{}, &MaximumLineLengthTransformer{MaximumLength: 920})
		}
		r, w := io.Pipe()
		lw := transform.NewWriter(w, prepare())
		go func() {
			if len(input1) > 0 || writeEmpty {
				if _, err := lw.Write(input1); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if len(input2) > 0 || writeEmpty {
				if _, err := lw.Write(input2); err != nil {
					_ = w.CloseWithError(err)
					return
				}
			}
			if err := lw.Close(); err != nil {
				_ = w.CloseWithError(err)
			} else {
				_ = w.Close()
			}
		}()
		output, err := io.ReadAll(transform.NewReader(r, &SMTPReplyTransformer{Code: 300}))
		if err != nil {
			if err == errStartWithLF {
				return
			}
			t.Fatal(err)
		}
		// the input of SMTPReplyTransformer is the prepared input
		split, _, err := transform.Bytes(prepare(), append(append([]byte(nil), input1...), input2...))
		if err != nil {
			t.Fatal(err)
		}
		cut := min(len(input1), len(split))
		checkReaderOutput(t, &SMTPReplyTransformer{Code: 300}, split[:cut], split[cut:], output)
		if len(output) < len(input1)+len(input2) {
			t.Fatalf("output smaller than input %d < %d", len(output), len(input1)+len(input2))
		}
		or := textproto.NewReader(bufio.NewReader(bytes.NewReader(output)))
		if _, _, err := or.ReadResponse(300); err != nil {
			t.Fatalf("not valid SMTP response: %q", output)
		}
	})
}

var fuzzLineBreak = regexp.MustCompile("\r\n|\r|\n")

func FuzzFindEnhancedErrorCodeEnd(f *testing.F) {
	// RFC 3463: class "." subject "." detail, subject and detail are 1-3 digits without leading zeros
	ref := regexp.MustCompile(`^([245])\.(?:0|[1-9][0-9]{0,2})\.(?:0|[1-9][0-9]{0,2}) `)
	f.Add([]byte("5.7.1 rejected"), uint16(550))
	f.Add([]byte("2.0.0 "), uint16(250))
	f.Add([]byte("4.999.999 x"), uint16(450))
	f.Add([]byte("5.7.1 "), uint16(450))
	f.Add([]byte("5.07.1 x"), uint16(550))
	f.Add([]byte("5.7.01 x"), uint16(550))
	f.Add([]byte("5.1000.1 x"), uint16(550))
	f.Add([]byte("5.7.1000 x"), uint16(550))
	f.Add([]byte("5..1 x"), uint16(550))
	f.Add([]byte("5.7. x"), uint16(550))
	f.Add([]byte("5.7.1"), uint16(550))
	f.Fuzz(func(t *testing.T, src []byte, code uint16) {
		want := -1
		if m := ref.FindSubmatch(src); m != nil && uint16(m[1][0]-'0') == code/100 {
			want = len(m[0])
		}
		if got := FindEnhancedErrorCodeEnd(src, code); got != want {
			t.Fatalf("FindEnhancedErrorCodeEnd(%q, %d) = %d, want %d", src, code, got, want)
		}
	})
}

func FuzzNulToSpTransformer_Transform(f *testing.F) {
	f.Add([]byte("a\x00b"), uint16(1), uint16(2), uint8(1))
	f.Add([]byte("\x00\x00\x00"), uint16(0), uint16(3), uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, a, b uint16, dstSize uint8) {
		got, err := checkStreaming(t, &NulToSpTransformer{}, data, a, b, dstSize)
		if err != nil {
			t.Fatal(err)
		}
		if want := bytes.ReplaceAll(data, []byte{0}, []byte{' '}); !bytes.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func FuzzNewlineToSpaceTransformer_Transform(f *testing.F) {
	f.Add([]byte("a\r\nb"), uint16(2), uint16(3), uint8(1))
	f.Add([]byte("\r\r\n\n\r"), uint16(1), uint16(2), uint8(0))
	f.Add([]byte("a\rb\nc\x00d"), uint16(2), uint16(4), uint8(2))
	f.Fuzz(func(t *testing.T, data []byte, a, b uint16, dstSize uint8) {
		got, err := checkStreaming(t, &NewlineToSpaceTransformer{}, data, a, b, dstSize)
		if err != nil {
			t.Fatal(err)
		}
		if want := fuzzLineBreak.ReplaceAll(data, []byte(" ")); !bytes.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
		// the helper also replaces NUL
		want := fuzzLineBreak.ReplaceAllString(strings.ReplaceAll(string(data), "\x00", " "), " ")
		if got := NewlineToSpace(string(data)); got != want {
			t.Fatalf("NewlineToSpace(%q) = %q, want %q", data, got, want)
		}

		// no state survives atEOF: re-using the transformer without Reset must give the same result as a fresh one
		chunks := fuzzChunks(data, a, b)
		tr := &NewlineToSpaceTransformer{}
		if _, _, err := transform.Bytes(tr, chunks[0]); err != nil {
			t.Fatal(err)
		}
		rest := append(append([]byte(nil), chunks[1]...), chunks[2]...)
		dst := make([]byte, len(rest)+16)
		nDst, nSrc, err := tr.Transform(dst, rest, true)
		if err != nil || nSrc != len(rest) {
			t.Fatalf("Transform(%q) after EOF = %d, %d, %v", rest, nDst, nSrc, err)
		}
		if want := fuzzLineBreak.ReplaceAll(rest, []byte(" ")); !bytes.Equal(dst[:nDst], want) {
			t.Fatalf("Transform(%q) after transforming %q without Reset = %q, want %q", rest, chunks[0], dst[:nDst], want)
		}
	})
}

// foldHeaderValueReference is a straightforward (non-streaming) implementation of [HeaderValueFoldingTransformer].
func foldHeaderValueReference(s string) string {
	lines := fuzzLineBreak.Split(s, -1)
	out := []string{lines[0]}
	for _, l := range lines[1:] {
		if strings.Trim(l, " \t") == "" {
			continue
		}
		if l[0] != ' ' && l[0] != '\t' {
			l = "\t" + l
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// checkFoldedHeaderValue checks the properties that make s safe to use as a header value.
func checkFoldedHeaderValue(t *testing.T, in, s string) {
	t.Helper()
	if strings.ContainsRune(s, '\r') {
		t.Fatalf("folded %q contains CR: %q", in, s)
	}
	if strings.HasSuffix(s, "\n") {
		t.Fatalf("folded %q ends with LF: %q", in, s)
	}
	for i, l := range strings.Split(s, "\n")[1:] {
		if l == "" || (l[0] != ' ' && l[0] != '\t') {
			t.Fatalf("folded %q: line %d is not a continuation line: %q", in, i+1, s)
		}
		if strings.Trim(l, " \t") == "" {
			t.Fatalf("folded %q: line %d only contains whitespace: %q", in, i+1, s)
		}
	}
	dropWS := func(s string) string {
		return strings.Map(func(r rune) rune {
			switch r {
			case '\r', '\n', ' ', '\t':
				return -1
			}
			return r
		}, s)
	}
	if dropWS(in) != dropWS(s) {
		t.Fatalf("folding %q changed non-whitespace content: %q", in, s)
	}
}

func FuzzHeaderValueFoldingTransformer_Transform(f *testing.F) {
	f.Add([]byte("bare\nX-Evil: yes"), uint16(5), uint16(6), uint8(1))
	f.Add([]byte("crlf\r\n\tfolded"), uint16(5), uint16(6), uint8(0))
	f.Add([]byte("ws\n \t\n only"), uint16(4), uint16(6), uint8(2))
	f.Add([]byte("\n \nleading break"), uint16(1), uint16(2), uint8(0))
	f.Add([]byte("lfcr\n\rX\r"), uint16(5), uint16(9), uint8(3))
	f.Add([]byte("a\x00b\r\n\r\n c\n"), uint16(3), uint16(5), uint8(0))
	f.Fuzz(func(t *testing.T, data []byte, a, b uint16, dstSize uint8) {
		got, err := checkStreaming(t, &HeaderValueFoldingTransformer{}, data, a, b, dstSize)
		if err != nil {
			t.Fatal(err)
		}
		if want := foldHeaderValueReference(string(data)); string(got) != want {
			t.Fatalf("folding %q: got %q, want %q", data, got, want)
		}
		checkFoldedHeaderValue(t, string(data), string(got))

		// FoldHeaderValue additionally replaces NUL with SP
		withoutNul := strings.ReplaceAll(string(data), "\x00", " ")
		folded := FoldHeaderValue(string(data))
		if want := foldHeaderValueReference(withoutNul); folded != want {
			t.Fatalf("FoldHeaderValue(%q) = %q, want %q", data, folded, want)
		}
		if strings.ContainsRune(folded, 0) {
			t.Fatalf("FoldHeaderValue(%q) = %q contains NUL", data, folded)
		}
		checkFoldedHeaderValue(t, withoutNul, folded)

		// no state survives atEOF: re-using the transformer without Reset must give the same result as a fresh one
		chunks := fuzzChunks(data, a, b)
		tr := &HeaderValueFoldingTransformer{}
		if _, _, err := transform.Bytes(tr, chunks[0]); err != nil {
			t.Fatal(err)
		}
		rest := append(append([]byte(nil), chunks[1]...), chunks[2]...)
		dst := make([]byte, 2*len(rest)+16)
		nDst, nSrc, err := tr.Transform(dst, rest, true)
		if err != nil || nSrc != len(rest) {
			t.Fatalf("Transform(%q) after EOF = %d, %d, %v", rest, nDst, nSrc, err)
		}
		if want := foldHeaderValueReference(string(rest)); string(dst[:nDst]) != want {
			t.Fatalf("Transform(%q) after transforming %q without Reset = %q, want %q", rest, chunks[0], dst[:nDst], want)
		}
	})
}

func FuzzSingleLineSMTPReplyTransformer_Transform(f *testing.F) {
	f.Add([]byte("550-5.7.1 a\r\n550 5.7.1 b"), uint16(12), uint16(16), uint8(1), uint16(0))
	f.Add([]byte("550-We do not\n550 like you"), uint16(4), uint16(14), uint8(0), uint16(0))
	f.Add([]byte("550-a\r550 b\r"), uint16(5), uint16(6), uint8(2), uint16(4))
	f.Add([]byte("550-4.7.1 a\r\n550 4.7.1 b"), uint16(3), uint16(9), uint8(0), uint16(5))
	f.Add([]byte("250 "), uint16(1), uint16(2), uint8(0), uint16(0))
	f.Add([]byte("55x OK"), uint16(1), uint16(2), uint8(0), uint16(0))
	f.Add([]byte("\r\n550 OK"), uint16(1), uint16(2), uint8(0), uint16(0))
	f.Fuzz(func(t *testing.T, data []byte, a, b uint16, dstSize uint8, maxLen uint16) {
		tr := &SingleLineSMTPReplyTransformer{MaximumLength: uint(maxLen)}
		got, err := checkStreaming(t, tr, data, a, b, dstSize)
		if err != nil {
			if maxLen != 0 && maxLen < 4 && !errors.Is(err, errWrongMaximumLineLength) {
				t.Fatalf("MaximumLength %d: got error %v, want errWrongMaximumLineLength", maxLen, err)
			}
			if !errors.Is(err, errInvalidSMTPReply) && !errors.Is(err, errWrongMaximumLineLength) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if maxLen != 0 && maxLen < 4 {
			t.Fatalf("MaximumLength %d: no error", maxLen)
		}
		if len(got) < 4 || !isDigit(got[0]) || !isDigit(got[1]) || !isDigit(got[2]) || got[3] != ' ' {
			t.Fatalf("transforming %q: output %q does not start with an SMTP code", data, got)
		}
		if !bytes.Equal(got[:3], data[:3]) {
			t.Fatalf("transforming %q: output %q has a different SMTP code", data, got)
		}
		if bytes.ContainsAny(got, "\r\n") {
			t.Fatalf("transforming %q: output %q is not a single line", data, got)
		}
	})
}

// FuzzSingleLineSMTPReplyTransformer_RoundTrip checks that [SingleLineSMTPReplyTransformer] reverts the
// multi-line formatting that [FormatResponse] does (with a configurable maximum line length).
func FuzzSingleLineSMTPReplyTransformer_RoundTrip(f *testing.F) {
	f.Add(uint16(450), "5.7.1 We do not like you", uint8(0))
	f.Add(uint16(450), "5.7.1 We do not\nlike you\r\nat all", uint8(10))
	f.Add(uint16(350), "4.7.1 a\nb", uint8(0))
	f.Add(uint16(150), "OK", uint8(0))
	f.Add(uint16(450), "", uint8(0))
	f.Add(uint16(450), "\nleading", uint8(0))
	f.Add(uint16(450), "100% sure\x00", uint8(0))
	f.Add(uint16(450), "5.7.1 äöü€ long UTF-8 line that gets split", uint8(4))
	f.Add(uint16(450), "5.7.1 5.7.1 a\n5.7.1 b", uint8(3))
	f.Fuzz(func(t *testing.T, codeIn uint16, reason string, maxLenIn uint8) {
		code := 100 + codeIn%500
		maxLen := uint(DefaultMaximumLineLength)
		if maxLenIn > 0 {
			maxLen = uint(maxLenIn) + 3
		}
		escape := transform.Chain(&NulToSpTransformer{}, &DoublePercentTransformer{}, &CrLfCanonicalizationTransformer{})
		escaped, _, err := transform.String(escape, strings.TrimRight(reason, "\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(escaped, "\r\n")
		// a line whose last part has maxLen-3 bytes or more looks exactly like a line that MaximumLineLengthTransformer split,
		// SingleLineSMTPReplyTransformer joins it with the next line without SP
		for _, l := range lines[:len(lines)-1] {
			split, _, err := transform.String(&MaximumLineLengthTransformer{MaximumLength: maxLen}, l)
			if err != nil {
				t.Fatal(err)
			}
			last := split
			if i := strings.LastIndex(split, "\r\n"); i > -1 {
				last = split[i+2:]
			}
			if uint(len(last)) >= maxLen-3 {
				return
			}
		}
		split, _, err := transform.String(&MaximumLineLengthTransformer{MaximumLength: maxLen}, escaped)
		if err != nil {
			t.Fatal(err)
		}
		reply, _, err := transform.String(&SMTPReplyTransformer{Code: code}, split)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := transform.String(&SingleLineSMTPReplyTransformer{MaximumLength: maxLen}, reply)
		if err != nil {
			t.Fatalf("Transform(%q) error %v", reply, err)
		}
		if want := fmt.Sprintf("%d %s", code, strings.Join(lines, " ")); got != want {
			t.Fatalf("Transform(%q) = %q, want %q", reply, got, want)
		}
		if maxLen == DefaultMaximumLineLength {
			formatted, err := FormatResponse(code, reason)
			if err != nil {
				t.Fatal(err)
			}
			if formatted != reply {
				t.Fatalf("FormatResponse(%d, %q) = %q, want %q", code, reason, formatted, reply)
			}
		}
	})
}
