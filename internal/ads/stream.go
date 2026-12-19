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
// {"results":[...],"fieldMask":...}. Batches are decoded one at a time and each
// row is flattened. A top-level object (one batch, or an error envelope) is
// accepted too. Numbers are kept verbatim (int64 values arrive as strings and
// stay strings; micros are never converted).
func DecodeStream(r io.Reader) ([]map[string]any, error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	tok, err := d.Token()
	if err != nil {
		return nil, fmt.Errorf("decode stream: %w", err)
	}
	var rows []map[string]any
	switch tok {
	case json.Delim('['):
		for d.More() {
			var batch streamBatch
			if err := d.Decode(&batch); err != nil {
				return nil, fmt.Errorf("decode stream batch: %w", err)
			}
			if batch.Error != nil {
				return nil, MapHTTPError(batch.Error.Code, mustJSON(map[string]any{"error": batch.Error}))
			}
			for _, res := range batch.Results {
				rows = append(rows, Flatten(res))
			}
		}
		if _, err := d.Token(); err != nil {
			return nil, fmt.Errorf("decode stream: %w", err)
		}
	case json.Delim('{'):
		return nil, fmt.Errorf("decode stream: expected an array of batches")
	default:
		return nil, fmt.Errorf("decode stream: unexpected token %v", tok)
	}
	return rows, nil
}

type streamBatch struct {
	Results []map[string]any `json:"results"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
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
