// Package datarights validates the opt-in publication contract. No URL is fetched.
package datarights

import (
	"bytes"
	"encoding/hex"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openvaultdb/openvaultdb-go/pkg/license"
	"github.com/openvaultdb/ovdb/internal/publisher/rules"
)

const Format = "ovdb-data-rights/1"
const ProvenanceFormat = "ovdb-source-rights/1"
const MaxDocumentBytes = 256 << 10

// Reference is provider-local, or explicitly pinned to another repository.
// A local reference inherits the selected provider revision; it cannot self-pin.
type Reference struct {
	Repository string `json:"repository,omitempty"`
	Revision   string `json:"revision,omitempty"`
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
}

type Profile struct {
	Format     string                         `json:"format"`
	Server     *Reference                     `json:"server,omitempty"`
	Database   *license.Declaration           `json:"database,omitempty"`
	Recordsets map[string]license.Declaration `json:"recordsets"`
	Provenance Reference                      `json:"provenance"`
}

// Provenance describes source metadata; validation does not certify its truth.
type Provenance struct {
	Format          string          `json:"format"`
	Attribution     license.Notice  `json:"attribution"`
	FreeSource      *license.Notice `json:"freeSource,omitempty"`
	Transformations []string        `json:"transformations"`
	Inputs          []Reference     `json:"inputs"`
	Terms           []Reference     `json:"terms"`
	CapturedAt      string          `json:"capturedAt,omitempty"`
}

var fullRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (r Reference) Validate() error {
	if !rules.IsRepositoryPath(r.Path) {
		return fmt.Errorf("invalid immutable reference path")
	}
	hash, err := hex.DecodeString(r.SHA256)
	if err != nil || len(hash) != 32 || r.SHA256 != strings.ToLower(r.SHA256) {
		return fmt.Errorf("reference requires a lowercase SHA256")
	}
	if r.Bytes < 0 || r.Bytes > 16<<20 {
		return fmt.Errorf("reference bytes must be between 0 and 16 MiB")
	}
	if r.Repository != "" || r.Revision != "" {
		if _, ok := rules.RepositoryKey(r.Repository); !ok || !fullRevision.MatchString(r.Revision) {
			return fmt.Errorf("external reference requires a repository URL and full revision")
		}
	}
	return nil
}

// Decode rejects invalid UTF-8, duplicate keys, and noncanonical struct keys
// before decoding. Raw messages and map keys are checked by their own parsers.
func Decode(data []byte, target any) error {
	if len(data) > MaxDocumentBytes {
		return fmt.Errorf("rights document exceeds 256 KiB")
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("rights document is not valid UTF-8")
	}
	d := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowInvalidUTF8(false))
	if err := walk(d, 0, reflect.TypeOf(target)); err != nil {
		return err
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return fmt.Errorf("rights document must contain one JSON value")
	}
	return jsonv2.Unmarshal(data, target, jsonv1.DefaultOptionsV1(), jsonv2.MatchCaseInsensitiveNames(false), jsonv2.RejectUnknownMembers(true))
}
func walk(d *jsontext.Decoder, depth int, target reflect.Type) error {
	for target != nil && target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target == reflect.TypeFor[jsonv1.RawMessage]() {
		target = nil
	}
	if depth > 64 {
		return fmt.Errorf("rights nesting exceeds 64")
	}
	token, err := d.ReadToken()
	if err != nil {
		return err
	}
	switch token.Kind() {
	case '{':
		for d.PeekKind() != '}' {
			key, err := d.ReadToken()
			if err != nil {
				return err
			}
			child, err := fieldType(target, key.String())
			if err != nil {
				return err
			}
			if err := walk(d, depth+1, child); err != nil {
				return err
			}
		}
		_, err = d.ReadToken()
		return err
	case '[':
		var child reflect.Type
		if target != nil && (target.Kind() == reflect.Slice || target.Kind() == reflect.Array) {
			child = target.Elem()
		}
		for d.PeekKind() != ']' {
			if err := walk(d, depth+1, child); err != nil {
				return err
			}
		}
		_, err = d.ReadToken()
		return err
	default:
		return nil
	}
}

// fieldType uses exact JSON tags. encoding/json's case folding must never
// turn an unknown authored key into a supplied canonical declaration field.
func fieldType(target reflect.Type, key string) (reflect.Type, error) {
	if target == nil {
		return nil, nil
	}
	switch target.Kind() {
	case reflect.Struct:
		for i := 0; i < target.NumField(); i++ {
			field := target.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == key {
				return field.Type, nil
			}
		}
		return nil, fmt.Errorf("unknown or noncanonical rights key %q", key)
	case reflect.Map:
		return target.Elem(), nil
	default:
		return nil, nil // The final typed decode refuses a wrong value shape.
	}
}

func ParseProfile(data []byte, profile license.Profile, names []string) (*Profile, error) {
	// Raw fields preserve explicit null, which a pointer alone would mistake for inheritance.
	var raw struct {
		Format     string                       `json:"format"`
		Server     jsonv1.RawMessage            `json:"server"`
		Database   jsonv1.RawMessage            `json:"database"`
		Recordsets map[string]jsonv1.RawMessage `json:"recordsets"`
		Provenance jsonv1.RawMessage            `json:"provenance"`
	}
	if err := Decode(data, &raw); err != nil {
		return nil, err
	}
	if raw.Format != Format || raw.Recordsets == nil || len(raw.Provenance) == 0 {
		return nil, fmt.Errorf("data_rights requires format, recordsets and provenance")
	}
	out := &Profile{Format: Format, Recordsets: map[string]license.Declaration{}}
	if len(raw.Server) > 0 {
		out.Server = new(Reference)
		if err := Decode(raw.Server, out.Server); err != nil {
			return nil, err
		}
		// Reference.UnmarshalJSON already requires every field, validates its
		// value, and rejects explicit null.
	}
	if len(raw.Database) > 0 {
		d, err := license.ParseJSON(raw.Database, profile)
		if err != nil {
			return nil, err
		}
		out.Database = &d
	}
	if err := Decode(raw.Provenance, &out.Provenance); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, name := range names {
		if known[name] {
			return nil, fmt.Errorf("duplicate native recordset name")
		}
		known[name] = true
	}
	for name, value := range raw.Recordsets {
		if !known[name] {
			return nil, fmt.Errorf("override names an unlisted native recordset")
		}
		d, err := license.ParseJSON(value, profile)
		if err != nil {
			return nil, err
		}
		out.Recordsets[name] = d
	}
	return out, nil
}

func ParseProvenance(data []byte) (*Provenance, error) {
	var p Provenance
	// Notice fields get supplied-field validation via closed raw object checks.
	var raw struct {
		Format          string            `json:"format"`
		Attribution     jsonv1.RawMessage `json:"attribution"`
		FreeSource      jsonv1.RawMessage `json:"freeSource"`
		Transformations []string          `json:"transformations"`
		Inputs          []Reference       `json:"inputs"`
		Terms           []Reference       `json:"terms"`
		CapturedAt      jsonv1.RawMessage `json:"capturedAt"`
	}
	if err := Decode(data, &raw); err != nil {
		return nil, err
	}
	p.Format = raw.Format
	p.Transformations = raw.Transformations
	p.Inputs = raw.Inputs
	p.Terms = raw.Terms
	if p.Format != ProvenanceFormat || p.Transformations == nil || p.Inputs == nil || p.Terms == nil {
		return nil, fmt.Errorf("source provenance requires format, transformations, inputs and terms")
	}
	notice := func(value []byte, requiredURL bool) (*license.Notice, error) {
		var n license.Notice
		if err := Decode(value, &n); err != nil {
			return nil, err
		}
		if _, err := license.ParseJSON([]byte(fmt.Sprintf(`{"text":%s}`, quote(n.Text))), license.Directory); err != nil {
			return nil, err
		}
		var fields map[string]jsonv1.RawMessage
		_ = jsonv2.Unmarshal(value, &fields, jsonv1.DefaultOptionsV1())
		if _, ok := fields["url"]; ok || n.URL != "" {
			// Decode already checked the field type; presence keeps null/blank
			// explicit URLs distinct from an omitted optional URL.
			if err := license.ValidateURL(n.URL); err != nil {
				return nil, err
			}
		} else if requiredURL {
			return nil, fmt.Errorf("freeSource requires URL")
		}
		return &n, nil
	}
	n, err := notice(raw.Attribution, false)
	if err != nil {
		return nil, err
	}
	p.Attribution = *n
	if len(raw.FreeSource) > 0 {
		p.FreeSource, err = notice(raw.FreeSource, true)
		if err != nil {
			return nil, err
		}
	}
	for _, text := range p.Transformations {
		if _, err := license.ParseJSON([]byte(fmt.Sprintf(`{"text":%s}`, quote(text))), license.Directory); err != nil {
			return nil, err
		}
	}
	// Every decoded Reference was validated by its closed UnmarshalJSON.
	if len(raw.CapturedAt) > 0 {
		if err := jsonv2.Unmarshal(raw.CapturedAt, &p.CapturedAt, jsonv1.DefaultOptionsV1()); err != nil {
			return nil, err
		}
		if _, err := time.Parse("2006-01-02", p.CapturedAt); err != nil {
			return nil, fmt.Errorf("capturedAt must be a calendar date")
		}
	}
	return &p, nil
}
func quote(s string) string { b, _ := jsonv2.Marshal(s, jsonv1.DefaultOptionsV1()); return string(b) }

// UnmarshalJSON preserves presence and rejects null/missing reference fields.
func (r *Reference) UnmarshalJSON(data []byte) error {
	type plain Reference
	var out plain
	if err := Decode(data, &out); err != nil {
		return err
	}
	var fields map[string]jsonv1.RawMessage
	_ = jsonv2.Unmarshal(data, &fields, jsonv1.DefaultOptionsV1()) // Decode already checked this exact JSON value.
	for _, key := range []string{"path", "sha256", "bytes"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("reference requires nonnull %s", key)
		}
	}
	for _, key := range []string{"repository", "revision"} {
		if value, ok := fields[key]; ok {
			var s string
			if err := jsonv2.Unmarshal(value, &s, jsonv1.DefaultOptionsV1()); err != nil || s == "" {
				return fmt.Errorf("explicit reference %s must be nonblank", key)
			}
		}
	}
	*r = Reference(out)
	return r.Validate()
}
