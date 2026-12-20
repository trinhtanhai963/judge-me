// Package migrate moves data from a Django `dumpdata` snapshot into the Go
// PostgreSQL schema, and generates mock data large enough to benchmark against.
package migrate

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// Record is one entry of Django's dumpdata array.
type Record struct {
	Model  string          `json:"model"`
	PK     json.Number     `json:"pk"`
	Fields json.RawMessage `json:"fields"`
}

// IntPK returns the primary key as an int32. Django emits numeric PKs for
// every model we care about.
func (r Record) IntPK() (int32, error) {
	v, err := r.PK.Int64()
	if err != nil {
		return 0, fmt.Errorf("non-numeric pk %q for %s: %w", r.PK.String(), r.Model, err)
	}
	return int32(v), nil
}

// StreamDump reads a dumpdata file element by element and calls fn for each
// record. Production dumps can be gigabytes, so the whole array is never held
// in memory at once.
func StreamDump(path string, fn func(Record) error) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open dump: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("read opening token: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return fmt.Errorf("expected a JSON array, got %v", tok)
	}

	for dec.More() {
		var rec Record
		if err := dec.Decode(&rec); err != nil {
			return fmt.Errorf("decode record: %w", err)
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
	return nil
}

// Dump is a dumpdata file grouped by model name, which is what the importers
// need: they run in FK order, not file order.
type Dump struct {
	byModel map[string][]Record
}

func LoadDump(path string) (*Dump, error) {
	d := &Dump{byModel: make(map[string][]Record)}
	err := StreamDump(path, func(rec Record) error {
		d.byModel[rec.Model] = append(d.byModel[rec.Model], rec)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Models returns records for a Django model name, e.g. "judge.problem".
func (d *Dump) Models(name string) []Record { return d.byModel[name] }

// Counts reports how many records exist per model, for the verify step.
func (d *Dump) Counts() map[string]int {
	out := make(map[string]int, len(d.byModel))
	for model, recs := range d.byModel {
		out[model] = len(recs)
	}
	return out
}

// decodeFields unmarshals a record's fields into v.
func decodeFields(rec Record, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(rec.Fields)))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode fields of %s pk=%s: %w", rec.Model, rec.PK.String(), err)
	}
	return nil
}

// --- Django value coercion ---
//
// dumpdata is loosely typed: nullable columns come through as null, booleans
// are sometimes null, and timestamps are RFC3339 strings. These helpers turn
// that into values PostgreSQL will accept.

// DjangoTime parses a dumpdata timestamp. Returns the zero time for null.
func DjangoTime(s *string) (time.Time, bool) {
	if s == nil || *s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999Z", "2006-01-02"} {
		if t, err := time.Parse(layout, *s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// NullableString turns a possibly-null Django char field into a value plus a
// validity flag, collapsing "" to invalid when emptyIsNull is set.
func NullableString(s *string, emptyIsNull bool) (string, bool) {
	if s == nil {
		return "", false
	}
	if *s == "" && emptyIsNull {
		return "", false
	}
	return *s, true
}

// StringOrEmpty is for NOT NULL text columns that Django may leave null.
func StringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// BoolOrFalse is for NOT NULL boolean columns that Django may leave null
// (problem_data.unicode and .nobigmath both do this).
func BoolOrFalse(b *bool) bool { return b != nil && *b }

// Truncate cuts a string to a column's character limit. Several Django text
// fields are wider than the Go schema's VARCHAR, most notably
// submission_test_cases.feedback at 50 characters.
func Truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	// Cut on a rune boundary so we never write invalid UTF-8.
	runes := []rune(s)
	for len(string(runes)) > maxLen {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

// ParseINET validates a Django IP string for a PostgreSQL inet column.
// Django stores "" for "no IP", which inet rejects, so that becomes NULL.
func ParseINET(s *string) (string, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return "", false
	}
	return strings.TrimSpace(*s), true
}
