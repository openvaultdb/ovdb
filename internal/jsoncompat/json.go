// Package jsoncompat preserves the module's existing JSON wire, number, and error
// contracts using encoding/json/v2 and encoding/json/jsontext.
package jsoncompat

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
)

// Preserve standard concrete types expected by contracts and callers.
type RawMessage = jsonv1.RawMessage
type Number = jsonv1.Number

var rawNumbers = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(unmarshalNumber))

func unmarshalNumber(d *jsontext.Decoder, value *any) error {
	if d.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	token, err := d.ReadToken()
	if err != nil {
		return err
	}
	*value = Number(token.String())
	return nil
}

func withV1(opts []jsonv2.Options) []jsonv2.Options {
	all := make([]jsonv2.Options, 0, len(opts)+1)
	all = append(all, jsonv1.DefaultOptionsV1())
	return append(all, opts...)
}

func Marshal(v any, opts ...jsonv2.Options) ([]byte, error) {
	return jsonv2.Marshal(v, withV1(opts)...)
}

func MarshalNoHTML(v any) ([]byte, error) {
	return Marshal(v, jsontext.EscapeForHTML(false))
}

func MarshalIndent(v any, indent string, opts ...jsonv2.Options) ([]byte, error) {
	data, err := Marshal(v, opts...)
	if err != nil {
		return nil, err
	}
	return jsontext.AppendFormat(nil, data,
		jsonv1.ReportErrorsWithLegacySemantics(true),
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
		jsontext.PreserveRawStrings(true),
		jsontext.Multiline(true),
		jsontext.WithIndent(indent),
	)
}

func MarshalIndentNoHTML(v any, indent string) ([]byte, error) {
	return MarshalIndent(v, indent, jsontext.EscapeForHTML(false))
}

func Encode(w io.Writer, v any, opts ...jsonv2.Options) error {
	data, err := Marshal(v, opts...)
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

func Unmarshal(data []byte, v any, opts ...jsonv2.Options) error {
	return jsonv2.Unmarshal(data, v, withV1(opts)...)
}

func UnmarshalStrict(data []byte, v any) error {
	return Unmarshal(data, v, jsonv2.RejectUnknownMembers(true))
}

func UnmarshalNumber(data []byte, v any, opts ...jsonv2.Options) error {
	return Unmarshal(data, v, append([]jsonv2.Options{rawNumbers}, opts...)...)
}

// Decode reads and decodes the first JSON value from r while preserving reader errors,
// io.EOF / io.ErrUnexpectedEOF, and legacy SyntaxError details.
func Decode(r io.Reader, v any, opts ...jsonv2.Options) error {
	input := &recordingReader{reader: r}
	data, err := jsontext.NewDecoder(input, jsonv1.DefaultOptionsV1()).ReadValue()
	if err == nil {
		return Unmarshal(data, v, opts...)
	}
	if err == io.EOF {
		return io.EOF
	}
	var readErr *readerError
	if errors.As(err, &readErr) {
		if readErr.err.Error() == "unexpected end of JSON input" {
			return io.ErrUnexpectedEOF
		}
		return readErr.err
	}
	var discarded any
	if syntaxErr := Unmarshal(input.data, &discarded); syntaxErr != nil {
		if syntaxErr.Error() == "unexpected end of JSON input" {
			return io.ErrUnexpectedEOF
		}
		return syntaxErr
	}
	return err
}

func DecodeNumber(r io.Reader, v any) error {
	return Decode(r, v, rawNumbers)
}

type readerError struct{ err error }

func (e *readerError) Error() string { return e.err.Error() }
func (e *readerError) Unwrap() error { return e.err }

type recordingReader struct {
	reader io.Reader
	data   []byte
}

func (r *recordingReader) Read(p []byte) (int, error) {
	if r.data == nil {
		r.data = make([]byte, 0, bytes.MinRead)
	}
	n, err := r.reader.Read(p)
	r.data = append(r.data, p[:n]...)
	if err != nil && err != io.EOF {
		err = &readerError{err: err}
	}
	return n, err
}
