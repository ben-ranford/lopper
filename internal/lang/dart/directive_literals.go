package dart

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// dartQuote records the delimiter so collection and binding scans agree on
// closing quotes, including a triple-quoted string continued on another line.
type dartQuote struct {
	mark string
	raw  bool
}

func dartQuoteAt(s string, i int) (dartQuote, int) {
	raw := i < len(s) && (s[i] == 'r' || s[i] == 'R') && (i == 0 || !isDartIdentifierByte(s[i-1]))
	if raw {
		i++
	}
	if i >= len(s) || (s[i] != '\'' && s[i] != '"') {
		return dartQuote{}, i
	}
	width := 1
	if i+2 < len(s) && s[i] == s[i+1] && s[i] == s[i+2] {
		width = 3
	}
	return dartQuote{mark: s[i : i+width], raw: raw}, i + width
}

// end returns the offset after the closing delimiter, or the boundary where
// scanning stopped. Single-line strings cannot cross a line break.
func (q *dartQuote) end(s string, i int) (int, bool) {
	for i < len(s) {
		switch {
		case strings.HasPrefix(s[i:], q.mark):
			return i + len(q.mark), true
		case len(q.mark) == 1 && (s[i] == '\n' || s[i] == '\r'):
			return i, false
		case !q.raw && s[i] == '\\' && i+1 < len(s) && s[i+1] != '\n' && s[i+1] != '\r':
			i += 2
		default:
			i++
		}
	}
	return i, false
}

func readDirectiveString(s string) (string, int, bool) {
	var value directiveStringValue
	end := 0
	for {
		i := len(s) - len(strings.TrimLeftFunc(s[end:], unicode.IsSpace))
		q, content := dartQuoteAt(s, i)
		if q.mark == "" {
			value.flushSurrogate()
			return value.text.String(), end, end > 0
		}
		next, closed := q.end(s, content)
		if !closed || !q.appendValue(&value, s[content:next-len(q.mark)]) {
			return "", 0, false
		}
		end = next
	}
}

func (q *dartQuote) appendValue(value *directiveStringValue, body string) bool {
	if len(q.mark) == 3 {
		body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
		if first, rest, ok := strings.Cut(body, "\n"); ok && q.blankFirstLine(first) {
			body = rest
		}
	}
	if q.raw {
		value.appendText(body)
		return true
	}
	for {
		i := strings.IndexAny(body, "\\$")
		if i < 0 {
			value.appendText(body)
			return true
		}
		value.appendText(body[:i])
		if body[i] == '$' {
			return false // Directive URI and equality literals prohibit interpolation.
		}
		character, n := directiveEscape(body[i+1:])
		if n == 0 {
			return false
		}
		value.appendRune(character)
		body = body[i+1+n:]
	}
}

func (q *dartQuote) blankFirstLine(line string) bool {
	for i := 0; i < len(line); i++ {
		if !q.raw && line[i] == '\\' {
			i++
			if i == len(line) {
				return true // The backslash prefixes the line break.
			}
		}
		if line[i] != ' ' && line[i] != '\t' {
			return false
		}
	}
	return true
}

// Dart string literals concatenate UTF-16 code units, even across adjacent segments.
type directiveStringValue struct {
	text          strings.Builder
	highSurrogate rune
}

func (v *directiveStringValue) flushSurrogate() {
	if v.highSurrogate != 0 {
		v.text.WriteRune(utf8.RuneError)
		v.highSurrogate = 0
	}
}

func (v *directiveStringValue) appendText(s string) {
	if s != "" {
		v.flushSurrogate()
		v.text.WriteString(s)
	}
}

func (v *directiveStringValue) appendRune(r rune) {
	if v.highSurrogate != 0 && r >= 0xdc00 && r <= 0xdfff {
		v.text.WriteRune(utf16.DecodeRune(v.highSurrogate, r))
		v.highSurrogate = 0
		return
	}
	v.flushSurrogate()
	if r >= 0xd800 && r <= 0xdbff {
		v.highSurrogate = r
		return
	}
	v.text.WriteRune(r)
}

func directiveEscape(s string) (rune, int) {
	if s == "" {
		return 0, 0
	}
	if i := strings.IndexByte("nrfbtv", s[0]); i >= 0 {
		return rune("\n\r\f\b\t\v"[i]), 1
	}
	if s[0] != 'x' && s[0] != 'u' {
		return utf8.DecodeRuneInString(s)
	}
	start, end := 1, 3
	if s[0] == 'u' {
		end = 5
	}
	if strings.HasPrefix(s, "u{") {
		start, end = 2, strings.IndexByte(s, '}')
		if end <= start || end-start > 6 {
			return 0, 0
		}
	}
	if end > len(s) {
		return 0, 0
	}
	n, err := strconv.ParseUint(s[start:end], 16, 32)
	if err != nil || n > utf8.MaxRune {
		return 0, 0
	}
	if start == 2 {
		end++
	}
	return rune(n), end
}

// span skips one literal or its continuation in a line of source.
func (q *dartQuote) span(s string, i int) (int, bool) {
	content := i
	if q.mark == "" {
		*q, content = dartQuoteAt(s, i)
		if q.mark == "" {
			return i, false
		}
	}
	end, closed := q.end(s, content)
	if closed || len(q.mark) == 1 {
		*q = dartQuote{}
	}
	return end, true
}
