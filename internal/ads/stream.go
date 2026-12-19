package ads

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

func errorsAs(err error, target any) bool { return errors.As(err, target) }

// DecodeStream decodes a searchStream response: a JSON array of batches, each
// {"results":[...],"fieldMask":...}. Batches are decoded one at a time. Only
// the first keep rows are flattened and returned (keep <= 0 keeps all); the
// rest are counted and dropped, so a capped read of a huge result set does not
// hold it in memory. total is the number of rows in the whole stream. A
// top-level object is rejected. Numbers are kept verbatim (int64 values arrive
// as strings and stay strings; micros are never converted).
func DecodeStream(r io.Reader, keep int) (rows []map[string]any, total int, err error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	tok, err := d.Token()
	if err != nil {
		return nil, 0, fmt.Errorf("decode stream: %w", err)
	}
	if tok != json.Delim('[') {
		return nil, 0, fmt.Errorf("decode stream: expected an array of batches")
	}
	for d.More() {
		if err := decodeBatch(d, keep, &rows, &total); err != nil {
			return nil, 0, err
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, 0, fmt.Errorf("decode stream: %w", err)
	}
	return rows, total, nil
}

// decodeBatch walks one batch object token by token so that rows past keep are
// skipped without being built into maps.
func decodeBatch(d *json.Decoder, keep int, rows *[]map[string]any, total *int) error {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return fmt.Errorf("decode stream batch: expected an object")
	}
	for d.More() {
		kt, err := d.Token()
		if err != nil {
			return fmt.Errorf("decode stream batch: %w", err)
		}
		switch kt {
		case "results":
			if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
				return fmt.Errorf("decode stream batch: results is not an array")
			}
			for d.More() {
				if keep <= 0 || len(*rows) < keep {
					var res map[string]any
					if err := d.Decode(&res); err != nil {
						return fmt.Errorf("decode stream batch: %w", err)
					}
					*rows = append(*rows, Flatten(res))
				} else {
					var skip struct{}
					if err := d.Decode(&skip); err != nil {
						return fmt.Errorf("decode stream batch: %w", err)
					}
				}
				*total++
			}
			if _, err := d.Token(); err != nil {
				return fmt.Errorf("decode stream batch: %w", err)
			}
		case "error":
			var e streamErr
			if err := d.Decode(&e); err != nil {
				return fmt.Errorf("decode stream batch: %w", err)
			}
			return MapHTTPError(e.Code, mustJSON(map[string]any{"error": e}))
		default:
			var skip json.RawMessage
			if err := d.Decode(&skip); err != nil {
				return fmt.Errorf("decode stream batch: %w", err)
			}
		}
	}
	if _, err := d.Token(); err != nil {
		return fmt.Errorf("decode stream batch: %w", err)
	}
	return nil
}

type streamErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// Flatten turns nested objects into dotted keys: {"campaign":{"id":"1"}} ->
// {"campaign.id":"1"}. Arrays and scalars are kept as returned.
func Flatten(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	flattenInto(out, "", m)
	return out
}

func flattenInto(out map[string]any, prefix string, m map[string]any) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		name := k
		if prefix != "" {
			name = prefix + "." + k
		}
		if sub, ok := m[k].(map[string]any); ok && len(sub) > 0 {
			flattenInto(out, name, sub)
			continue
		}
		out[name] = m[k]
	}
}

// ValidFieldPrefix (callers validate identifiers instead of escaping strings
// into GAQL) reports whether s is a safe GAQL resource/field prefix.
func ValidFieldPrefix(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range strings.ToLower(s) {
		if r != '_' && r != '.' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}
