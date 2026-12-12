package telegram

import (
	"encoding/xml"
	"errors"
	"html"
	"io"
	"strings"
)

// Keep formatting balanced when a chunk boundary falls inside nested tags.
func htmlChunks(input string, limit, parts int) ([]string, error) {
	type tag struct{ open, close string }
	var stack []tag
	var out []string
	var buf strings.Builder

	count := 0
	flush := func() {
		for i := len(stack) - 1; i >= 0; i-- {
			buf.WriteString(stack[i].close)
		}
		out = append(out, buf.String())
		buf.Reset()
		for _, t := range stack {
			buf.WriteString(t.open)
		}
		count = 0
	}

	dec := xml.NewDecoder(strings.NewReader(input))
	for {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("invalid Telegram HTML")
		}

		switch v := tok.(type) {
		case xml.StartElement:
			raw := input[start:dec.InputOffset()]
			buf.WriteString(raw)
			stack = append(stack, tag{raw, "</" + v.Name.Local + ">"})
		case xml.EndElement:
			buf.WriteString(stack[len(stack)-1].close)
			stack = stack[:len(stack)-1]
		case xml.CharData:
			for _, r := range string(v) {
				if count == limit {
					flush()
					if len(out) == parts {
						return out, nil
					}
				}
				buf.WriteString(html.EscapeString(string(r)))
				count++
			}
		default:
			return nil, errors.New("unsupported Telegram HTML markup")
		}
	}

	if count > 0 {
		flush()
	}
	if len(out) == 0 {
		return nil, errors.New("empty Telegram HTML")
	}
	return out, nil
}
