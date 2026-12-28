package prmetadata

import "strings"

// A raw HTML block uses HTML attribute syntax, even when the same tag would
// not qualify as an inline Markdown tag. Return the extent of an unfinished
// tag as well, since its source does not render as visible text.
func closingRawTag(line string, following []string, blankEndsBlock bool) (inlineEnd, bool) {
	if !markdownHTMLTagStart.MatchString(line) {
		return inlineEnd{}, false
	}
	var state rawTagAttributes
	if column := state.endColumn(line); column > 0 {
		return inlineEnd{column: column}, true
	}
	end := inlineEnd{column: len(line)}
	for i, next := range following {
		next = strings.TrimSuffix(next, "\r")
		// A blank ends an ordinary Markdown HTML block. A quote already
		// open in the rendered HTML still encloses later source.
		if blankEndsBlock && state.quote == 0 && markdownBlankLine(next) {
			break
		}
		if column := state.endColumn(next); column > 0 {
			return inlineEnd{line: i + 1, column: column}, true
		}
		end = inlineEnd{line: i + 1, column: len(next)}
	}
	return end, false
}

type rawTagAttributes struct {
	quote       byte
	beforeValue bool
	unquoted    bool
}

func (s *rawTagAttributes) endColumn(line string) int {
	// A physical newline separates unquoted attributes.
	s.unquoted = false
	for i := 0; i < len(line); i++ {
		char := line[i]
		switch {
		case s.quote != 0:
			if char == s.quote {
				s.quote = 0
			}
		case char == '>':
			return i + 1
		case char == ' ' || char == '\t' || char == '\f' || char == '\r':
			s.unquoted = false
		case s.beforeValue:
			s.beforeValue = false
			if char == '"' || char == '\'' {
				s.quote = char
			} else {
				s.unquoted = true
			}
		case char == '=' && !s.unquoted:
			s.beforeValue = true
		}
	}
	return 0
}
