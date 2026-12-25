package rules

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

func compactJSON(text string) (string, bool) {
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(text)) != nil {
		return "", false
	}
	return buf.String(), true
}

// Preserve values as raw JSON so 64-bit IDs, nulls, escapes and nested values
// do not pass through floating point or an unordered map.
type jsonRow struct {
	keys   []string
	values []json.RawMessage
}

func parseRow(raw []byte) (jsonRow, bool) {
	var row jsonRow
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return row, false
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		var value json.RawMessage
		if err != nil || !ok || seen[key] || d.Decode(&value) != nil {
			return row, false
		}
		seen[key] = true
		row.keys = append(row.keys, key)
		row.values = append(row.values, value)
	}
	_, err := d.Token()
	return row, err == nil && len(row.keys) > 0
}

// Accept an array or a single array field in a metadata envelope. The wrapper
// stays byte-for-byte compact JSON around the table.
func tableRange(compact string) (int, int, bool) {
	if strings.HasPrefix(compact, "[") {
		return 0, len(compact), true
	}
	d := json.NewDecoder(strings.NewReader(compact))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return 0, 0, false
	}
	seen := map[string]bool{}
	start, end := 0, 0
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		var value json.RawMessage
		if err != nil || !ok || seen[key] || d.Decode(&value) != nil {
			return 0, 0, false
		}
		seen[key] = true
		if value[0] == '[' {
			if end != 0 {
				return 0, 0, false
			}
			end = int(d.InputOffset())
			start = end - len(value)
		}
	}
	return start, end, end > 0
}

func encodeTable(compact string) (string, bool) {
	start, end, ok := tableRange(compact)
	if !ok || !utf8.ValidString(compact) {
		return "", false
	}
	var rows []json.RawMessage
	if json.Unmarshal([]byte(compact[start:end]), &rows) != nil || len(rows) < 2 || len(rows) > 10000 {
		return "", false
	}
	var buf bytes.Buffer
	var columns []byte
	for i, raw := range rows {
		row, ok := parseRow(raw)
		if !ok {
			return "", false
		}
		keys, _ := json.Marshal(row.keys)
		if i == 0 {
			columns = keys
			buf.WriteString(`{"columns":`)
			buf.Write(keys)
			buf.WriteString(`,"rows":[`)
		} else if !bytes.Equal(keys, columns) {
			return "", false
		} else {
			buf.WriteByte(',')
		}
		buf.WriteByte('[')
		for j, v := range row.values {
			if j > 0 {
				buf.WriteByte(',')
			}
			buf.Write(v)
		}
		buf.WriteByte(']')
	}
	buf.WriteString(`]}`)
	if restored, ok := expandTable(buf.Bytes()); !ok || restored != compact[start:end] {
		return "", false
	}
	return compact[:start] + buf.String() + compact[end:], true
}

func expandTable(table []byte) (string, bool) {
	var t struct {
		Columns []json.RawMessage
		Rows    [][]json.RawMessage
	}
	if json.Unmarshal(table, &t) != nil || len(t.Columns) == 0 {
		return "", false
	}
	var b bytes.Buffer
	b.WriteByte('[')
	for i, row := range t.Rows {
		if len(row) != len(t.Columns) {
			return "", false
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('{')
		for j, value := range row {
			if j > 0 {
				b.WriteByte(',')
			}
			b.Write(t.Columns[j])
			b.WriteByte(':')
			b.Write(value)
		}
		b.WriteByte('}')
	}
	b.WriteByte(']')
	return b.String(), true
}
