package jsoncompat

import (
	"bytes"
	jsonv1 "encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

type failingReader struct {
	chunks [][]byte
	err    error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if len(r.chunks) > 0 {
		n := copy(p, r.chunks[0])
		r.chunks[0] = r.chunks[0][n:]
		if len(r.chunks[0]) == 0 {
			r.chunks = r.chunks[1:]
		}
		return n, nil
	}
	return 0, r.err
}

func TestMarshalAndIndentPreserveV1Contracts(t *testing.T) {
	type sample struct {
		NilSlice   []string       `json:"nilSlice"`
		EmptySlice []string       `json:"emptySlice"`
		HTML       string         `json:"html"`
		ZeroOmit   string         `json:"zeroOmit,omitempty"`
		Raw        RawMessage     `json:"raw"`
		Extra      map[string]any `json:"extra"`
	}
	v := sample{
		EmptySlice: []string{},
		HTML:       "<a&b>",
		Raw:        RawMessage(`{"z":1,"a":2}`),
		Extra:      map[string]any{"b": 1, "a": "<tag>"},
	}

	gotHTML, err := Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	wantHTML, err := jsonv1.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotHTML, wantHTML) {
		t.Fatalf("Marshal mismatch:\n got: %s\nwant: %s", gotHTML, wantHTML)
	}

	gotNoHTML, err := MarshalNoHTML(v)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	enc := jsonv1.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	wantNoHTML := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if !bytes.Equal(gotNoHTML, wantNoHTML) {
		t.Fatalf("MarshalNoHTML mismatch:\n got: %s\nwant: %s", gotNoHTML, wantNoHTML)
	}

	gotIndent, err := MarshalIndent(v, "  ")
	if err != nil {
		t.Fatal(err)
	}
	wantIndent, err := jsonv1.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotIndent, wantIndent) {
		t.Fatalf("MarshalIndent mismatch:\n got:\n%s\nwant:\n%s", gotIndent, wantIndent)
	}

	gotIndentNoHTML, err := MarshalIndentNoHTML(v, "  ")
	if err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	enc = jsonv1.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	wantIndentNoHTML := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if !bytes.Equal(gotIndentNoHTML, wantIndentNoHTML) {
		t.Fatalf("MarshalIndentNoHTML mismatch:\n got:\n%s\nwant:\n%s", gotIndentNoHTML, wantIndentNoHTML)
	}
}

func TestEncodeWritesSingleLineWithNewline(t *testing.T) {
	var writes [][]byte
	w := writerFunc(func(p []byte) (int, error) {
		writes = append(writes, bytes.Clone(p))
		return len(p), nil
	})
	if err := Encode(w, map[string]any{"x": "<y>"}); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || string(writes[0]) != "{\"x\":\"\\u003cy\\u003e\"}\n" {
		t.Fatalf("unexpected Encode writes: %q", writes)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestUnmarshalStrictAndNumbers(t *testing.T) {
	type target struct {
		Name string `json:"name"`
	}
	var out target
	if err := UnmarshalStrict([]byte(`{"Name":"ok"}`), &out); err != nil || out.Name != "ok" {
		t.Fatalf("UnmarshalStrict should allow case-folded field matching: %v %+v", err, out)
	}
	if err := UnmarshalStrict([]byte(`{"name":"ok","extra":1}`), &out); err == nil {
		t.Fatal("UnmarshalStrict should reject unknown fields")
	}

	var obj map[string]any
	if err := UnmarshalNumber([]byte(`{"n":1e999,"b":true}`), &obj); err != nil {
		t.Fatal(err)
	}
	if num, ok := obj["n"].(Number); !ok || num != "1e999" {
		t.Fatalf("expected Number(1e999), got %T %v", obj["n"], obj["n"])
	}
}

func TestDecodeContracts(t *testing.T) {
	var v any
	if err := Decode(strings.NewReader("   "), &v); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}
	if err := Decode(strings.NewReader(`{"a":`), &v); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("expected io.ErrUnexpectedEOF, got %v", err)
	}
	err := Decode(strings.NewReader(`{bad`), &v)
	var syn *jsonv1.SyntaxError
	if !errors.As(err, &syn) {
		t.Fatalf("expected *SyntaxError, got %T %v", err, err)
	}
	boom := errors.New("read failed")
	if err := Decode(&failingReader{chunks: [][]byte{[]byte(`{"a":`)}, err: boom}, &v); !errors.Is(err, boom) {
		t.Fatalf("expected boom, got %v", err)
	}
	if err := DecodeNumber(strings.NewReader(`{"n":42} trailing`), &v); err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if n, ok := m["n"].(Number); !ok || n != "42" {
		t.Fatalf("expected Number(42), got %T %v", m["n"], m["n"])
	}
}
