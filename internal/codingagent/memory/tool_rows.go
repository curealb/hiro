package memory

import (
	"encoding/json/jsontext"
	"io"
	"strings"
)

// compactToolRows factors repeated JSON Lines keys out of the copy sent to
// session memory. Keep the values in order, including duplicates and errors.
func compactToolRows(text string) string {
	if len(text) < 256 || !strings.Contains(text, "{") || !strings.Contains(text, "\n") {
		return text
	}
	var out, table strings.Builder
	var columns string
	var start, pos, copied, rows int
	flush := func() {
		if rows >= 4 {
			// Keep the last line ending (including CRLF) with the surrounding text.
			end := start + len(strings.TrimRight(text[start:pos], "\r\n"))
			if table.Len()+2 < end-start {
				out.WriteString(text[copied:start])
				out.WriteString(table.String())
				out.WriteString(`]}`)
				copied = end
			}
		}
		table.Reset()
		rows = 0
	}
	for line := range strings.Lines(text) {
		keys, values := toolJSONRow(line)
		if keys != columns {
			flush()
			columns, start = keys, pos
		}
		if keys != "" {
			if rows == 0 {
				table.WriteString(`{"columns":`)
				table.WriteString(keys)
				table.WriteString(`,"rows":[`)
			} else {
				table.WriteByte(',')
			}
			table.WriteString(values)
			rows++
		}
		pos += len(line)
	}
	flush()
	if copied == 0 {
		return text
	}
	out.WriteString(text[copied:])
	return out.String()
}

// toolJSONRow returns two JSON arrays. The strict decoder rejects duplicate
// names, and ReadValue preserves number precision and escape sequences.
func toolJSONRow(line string) (string, string) {
	line = strings.Trim(line, " \t\r\n")
	if !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
		return "", ""
	}
	d := jsontext.NewDecoder(strings.NewReader(line))
	if _, err := d.ReadToken(); err != nil || d.PeekKind() == '}' {
		return "", ""
	}
	var keys, values strings.Builder
	keys.WriteByte('[')
	values.WriteByte('[')
	for d.PeekKind() != '}' {
		key, err := d.ReadValue()
		if err != nil {
			return "", ""
		}
		if keys.Len() > 1 {
			keys.WriteByte(',')
			values.WriteByte(',')
		}
		keys.Write(key)
		value, err := d.ReadValue()
		if err != nil {
			return "", ""
		}
		values.Write(value)
	}
	if _, err := d.ReadToken(); err != nil {
		return "", ""
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return "", ""
	}
	keys.WriteByte(']')
	values.WriteByte(']')
	return keys.String(), values.String()
}
