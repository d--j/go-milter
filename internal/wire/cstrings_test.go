package wire

import (
	"bytes"
	"errors"
	"reflect"
	"runtime"
	"testing"
)

func TestDecodeCStrings(t *testing.T) {
	tests := []struct {
		name       string
		data       []byte
		maxStrings int
		want       []string
		wantErr    bool
	}{
		{"single string", []byte("one\u0000"), 10, []string{"one"}, false},
		{"two strings", []byte("one\u0000two\u0000"), 10, []string{"one", "two"}, false},
		{"last empty", []byte("one\u0000\u0000"), 10, []string{"one", ""}, false},
		{"first empty", []byte("\u0000two\u0000"), 10, []string{"", "two"}, false},
		{"all empty", []byte("\u0000\u0000"), 10, []string{"", ""}, false},
		{"nil in nil out", nil, 10, nil, false},
		{"empty ok", []byte{}, 10, nil, false},
		{"missing last null", []byte("one"), 10, []string{"one"}, false},
		{"exactly max", []byte("one\u0000two\u0000"), 2, []string{"one", "two"}, false},
		{"exactly max without last null", []byte("one\u0000two"), 2, []string{"one", "two"}, false},
		{"too many", []byte("one\u0000two\u0000three\u0000"), 2, nil, true},
		{"too many empty strings", bytes.Repeat([]byte{0}, 1000), 2, nil, true},
		{"zero max", []byte("one"), 0, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ltt := tt
			t.Parallel()
			got, err := DecodeCStrings(ltt.data, ltt.maxStrings)
			if (err != nil) != ltt.wantErr {
				t.Fatalf("DecodeCStrings() error = %v, wantErr %v", err, ltt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrTooManyStrings) {
				t.Errorf("DecodeCStrings() error = %v, want ErrTooManyStrings", err)
			}
			if !reflect.DeepEqual(got, ltt.want) {
				t.Errorf("DecodeCStrings() = %v, want %v", got, ltt.want)
			}
		})
	}
}

func TestDecodeCStrings_doesNotAllocatePerNul(t *testing.T) {
	// 1 MiB of NUL bytes would be split into a slice of 1M strings (16 MiB of string headers)
	data := make([]byte, 1024*1024)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if _, err := DecodeCStrings(data, 2); err == nil {
		t.Fatal("expected an error")
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 64*1024 {
		t.Errorf("DecodeCStrings() allocated %d bytes for a %d byte packet", n, len(data))
	}
}

func TestAppendCString(t *testing.T) {
	type args struct {
		dest []byte
		s    string
	}
	tests := []struct {
		name string
		args args
		want []byte
	}{
		{"append to nil", args{nil, "append"}, []byte("append\u0000")},
		{"append to empty", args{[]byte{}, "append"}, []byte("append\u0000")},
		{"append", args{[]byte("one\u0000"), "append"}, []byte("one\u0000append\u0000")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ltt := tt
			t.Parallel()
			if got := AppendCString(ltt.args.dest, ltt.args.s); !reflect.DeepEqual(got, ltt.want) {
				t.Errorf("AppendCString() = %v, want %v", got, ltt.want)
			}
		})
	}
}

func TestReadCString(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"simple", []byte("simple\u0000"), "simple"},
		{"trailing", []byte("simple\u0000other data"), "simple"},
		{"no null", []byte("simple"), "simple"},
		{"empty", []byte("\u0000"), ""},
		{"nil", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ltt := tt
			t.Parallel()
			if got := ReadCString(ltt.data); got != ltt.want {
				t.Errorf("ReadCString() = %v, want %v", got, ltt.want)
			}
		})
	}
}

// Benchmark for AppendCString function
func BenchmarkAppendCString(b *testing.B) {
	dest := make([]byte, 0, 100)
	testString := "test string value"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dest = dest[:0]
		_ = AppendCString(dest, testString)
	}
}

// Benchmark for DecodeCStrings function
func BenchmarkDecodeCStrings(b *testing.B) {
	testData := []byte("string1\x00string2\x00string3\x00string4\x00")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DecodeCStrings(testData, 1024)
	}
}

// Benchmark for ReadCString function
func BenchmarkReadCString(b *testing.B) {
	testData := []byte("test string\x00remaining data")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ReadCString(testData)
	}
}
