package swift

import (
	"bytes"
	"iter"
	"strings"
	"unicode"
	"unicode/utf8"
)

type swiftStatement struct {
	text   string
	line   int
	offset int
}

// Split only after masking literals and comments so offsets refer to the original source.
func swiftStatements(content []byte) iter.Seq[swiftStatement] {
	return func(yield func(swiftStatement) bool) {
		row := 1
		for line := range strings.SplitSeq(blankSwiftStringsAndComments(content), "\n") {
			offset := 0
			for part := range strings.SplitSeq(line, ";") {
				if !yield(swiftStatement{text: part, line: row, offset: offset}) {
					return
				}
				offset += len(part) + 1
			}
			row++
		}
	}
}

func blankSwiftStringsAndComments(content []byte) string {
	builder := strings.Builder{}
	builder.Grow(len(content))

	state := swiftStringScanState{}
	for index := 0; index < len(content); {
		if state.inString {
			index = consumeSwiftStringContent(content, index, &builder, &state)
			continue
		}
		if state.blockDepth > 0 {
			index = consumeSwiftBlockCommentContent(content, index, &builder, &state)
			continue
		}
		index = consumeSwiftCodeContent(content, index, &builder, &state)
	}
	return builder.String()
}

func blankSwiftCommentsPreservingStrings(content string) string {
	builder := strings.Builder{}
	builder.Grow(len(content))

	bytes := []byte(content)
	state := swiftStringScanState{}
	for index := 0; index < len(bytes); {
		if state.inString {
			index = consumeSwiftStringContentPreservingContent(bytes, index, &builder, &state)
			continue
		}
		if state.blockDepth > 0 {
			index = consumeSwiftBlockCommentContent(bytes, index, &builder, &state)
			continue
		}
		if startsSwiftLineComment(bytes, index) {
			index = blankSwiftLineComment(bytes, index, &builder)
			continue
		}
		if startsSwiftBlockComment(bytes, index) {
			state.blockDepth = 1
			builder.WriteString("  ")
			index += 2
			continue
		}
		hashCount, nextIndex, isMultiline, ok := detectSwiftStringStart(bytes, index)
		if ok {
			builder.WriteString(content[index:nextIndex])
			state.inString = true
			state.multiline = isMultiline
			state.rawHashCount = hashCount
			state.escaped = false
			index = nextIndex
			continue
		}

		builder.WriteByte(bytes[index])
		index++
	}
	return builder.String()
}

func consumeSwiftStringContent(content []byte, index int, builder *strings.Builder, state *swiftStringScanState) int {
	if !state.escaped && matchesSwiftStringDelimiter(content, index, state.rawHashCount, state.multiline) {
		delimiterLen := swiftStringDelimiterLength(state.rawHashCount, state.multiline)
		builder.WriteString(strings.Repeat(" ", delimiterLen))
		resetSwiftStringScanState(state)
		return index + delimiterLen
	}

	ch := content[index]
	if ch == '\n' {
		builder.WriteByte('\n')
		state.escaped = false
		return index + 1
	}
	if !state.escaped {
		if end := swiftStringEscapeEnd(content, index, state.rawHashCount); end > index {
			state.escaped = true
			builder.WriteString(strings.Repeat(" ", end-index))
			return end
		}
	}

	state.escaped = false
	builder.WriteByte(' ')
	return index + 1
}

func consumeSwiftCodeContent(content []byte, index int, builder *strings.Builder, state *swiftStringScanState) int {
	if startsSwiftLineComment(content, index) {
		return blankSwiftLineComment(content, index, builder)
	}
	if startsSwiftBlockComment(content, index) {
		state.blockDepth = 1
		builder.WriteString("  ")
		return index + 2
	}

	contextEnd := state.lastCodeEnd
	if !swiftHorizontalSpace(content[index]) {
		state.lastCodeEnd = index + 1
	}
	if content[index] == '/' {
		if end := swiftBareRegexEnd(content, index, builder.String()[:contextEnd]); end > index {
			blankSwiftLiteral(content[index:end], builder)
			return end
		}
	}

	if content[index] == '#' {
		hashes := 1
		for index+hashes < len(content) && content[index+hashes] == '#' {
			hashes++
		}
		if index+hashes < len(content) && content[index+hashes] == '/' {
			return blankSwiftExtendedRegex(content, index, hashes, builder)
		}
	}

	hashCount, nextIndex, isMultiline, ok := detectSwiftStringStart(content, index)
	if ok {
		builder.WriteString(strings.Repeat(" ", nextIndex-index))
		state.inString = true
		state.multiline = isMultiline
		state.rawHashCount = hashCount
		state.escaped = false
		return nextIndex
	}

	builder.WriteByte(content[index])
	return index + 1
}

// A bare slash may open a regex in expression position, not after an operand.
func swiftBareRegexPosition(content []byte, maskedPrefix string) bool {
	pos := len(maskedPrefix)
	if pos == 0 {
		return true
	}
	switch content[pos-1] {
	case '\n', '\r', '=', '(', '[', '{', ',', ':', ';', '?', '&', '|':
		return true
	case '!':
		return swiftBangIntroducesRegex(maskedPrefix)
	}
	end := pos
	for pos > 0 && swiftRegexContextWordByte(content[pos-1]) {
		pos--
	}
	switch string(content[pos:end]) {
	case "return", "throw", "case", "in":
		return true
	default:
		return false
	}
}

func swiftBangIntroducesRegex(prefix string) bool {
	bang := len(prefix) - 1
	start := bang
	// Swift can split a prefix operator from the first slash of a regex.
	for start > 0 {
		ch, size := utf8.DecodeLastRuneInString(prefix[:start])
		if !strings.ContainsRune("=-+!*%<>&|^~?.", ch) && !unicode.Is(swiftNonASCIIOperatorCharacters, ch) {
			break
		}
		start -= size
	}

	return start == 0 || strings.ContainsRune(" \t\r\n\v\f\x00([{,;:", rune(prefix[start-1])) ||
		(start == bang && followsSwiftTryKeyword(prefix[:start]))
}

// Swift's operator-character grammar also admits combining marks and selectors.
var swiftNonASCIIOperatorCharacters = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x00A1, Hi: 0x00A7, Stride: 1},
		{Lo: 0x00A9, Hi: 0x00AB, Stride: 2},
		{Lo: 0x00AC, Hi: 0x00AE, Stride: 2},
		{Lo: 0x00B0, Hi: 0x00B1, Stride: 1},
		{Lo: 0x00B6, Hi: 0x00B6, Stride: 1},
		{Lo: 0x00BB, Hi: 0x00BF, Stride: 4},
		{Lo: 0x00D7, Hi: 0x00F7, Stride: 32},
		{Lo: 0x0300, Hi: 0x036F, Stride: 1},
		{Lo: 0x1DC0, Hi: 0x1DFF, Stride: 1},
		{Lo: 0x2016, Hi: 0x2017, Stride: 1},
		{Lo: 0x2020, Hi: 0x2027, Stride: 1},
		{Lo: 0x2030, Hi: 0x203E, Stride: 1},
		{Lo: 0x2041, Hi: 0x2053, Stride: 1},
		{Lo: 0x2055, Hi: 0x205E, Stride: 1},
		{Lo: 0x20D0, Hi: 0x20FF, Stride: 1},
		{Lo: 0x2190, Hi: 0x23FF, Stride: 1},
		{Lo: 0x2500, Hi: 0x2775, Stride: 1},
		{Lo: 0x2794, Hi: 0x2BFF, Stride: 1},
		{Lo: 0x2E00, Hi: 0x2E7F, Stride: 1},
		{Lo: 0x3001, Hi: 0x3003, Stride: 1},
		{Lo: 0x3008, Hi: 0x3020, Stride: 1},
		{Lo: 0x3030, Hi: 0x3030, Stride: 1},
		{Lo: 0xFE00, Hi: 0xFE0F, Stride: 1},
		{Lo: 0xFE20, Hi: 0xFE2F, Stride: 1},
	},
	R32: []unicode.Range32{{Lo: 0xE0100, Hi: 0xE01EF, Stride: 1}},
}

func followsSwiftTryKeyword(prefix string) bool {
	before, found := strings.CutSuffix(prefix, "try")
	if !found || (len(before) > 0 && swiftRegexContextWordByte(before[len(before)-1])) {
		return false
	}
	// After a dot, try names a member. Comments in the prefix are already masked.
	return !strings.HasSuffix(strings.TrimRight(before, " \t\r\n\v\f"), ".")
}

func swiftRegexContextWordByte(ch byte) bool {
	return ch >= 0x80 || ch == '_' || ('0' <= ch && ch <= '9') ||
		('A' <= ch && ch <= 'Z') || ('a' <= ch && ch <= 'z')
}

func swiftHorizontalSpace(ch byte) bool {
	return ch == ' ' || ch == '\t'
}

func swiftBareRegexEnd(content []byte, start int, maskedPrefix string) int {
	first := start + 1
	if first >= len(content) || swiftHorizontalSpace(content[first]) || !swiftBareRegexPosition(content, maskedPrefix) {
		return start
	}

	depth := swiftRegexBracketDepth{}
	pos := first
	for ; pos < len(content) && content[pos] != '/'; pos++ {
		switch content[pos] {
		case '\n', '\r':
			return start
		case '\\':
			if pos+1 == len(content) || content[pos+1] == '\n' || content[pos+1] == '\r' {
				return start
			}
			pos++
		default:
			if !depth.consumeBracket(content[pos]) {
				return start
			}
		}
	}
	if pos < len(content) && pos > first && depth.groups == 0 && depth.classes == 0 && !swiftHorizontalSpace(content[pos-1]) {
		return pos + 1
	}
	return start
}

type swiftRegexBracketDepth struct {
	groups  int
	classes int
}

// Parentheses inside character classes do not affect group depth.
func (d *swiftRegexBracketDepth) consumeBracket(ch byte) bool {
	switch ch {
	case '[':
		d.classes++
	case ']':
		if d.classes > 0 {
			d.classes--
		}
	case '(':
		if d.classes == 0 {
			d.groups++
		}
	case ')':
		if d.classes == 0 {
			if d.groups == 0 {
				return false
			}
			d.groups--
		}
	}
	return true
}

// Swift's extended regex delimiters use matching runs of pound signs, even across lines.
func blankSwiftExtendedRegex(content []byte, start, hashes int, builder *strings.Builder) int {
	end := start + hashes + 1
	// A newline after optional horizontal whitespace opens a multiline literal.
	limit := len(content)
	body := bytes.TrimLeft(content[end:], " \t")
	if len(body) > 0 && body[0] != '\n' && body[0] != '\r' {
		if newline := bytes.IndexAny(content[end:], "\r\n"); newline >= 0 {
			limit = end + newline
		}
	}
	for end < limit {
		ch := content[end]
		end++
		if ch == '\\' && end < limit {
			end++ // An escaped slash cannot close the pattern.
			continue
		}
		if ch != '/' {
			continue
		}
		hashStart := end
		for end < limit && content[end] == '#' {
			end++
		}
		if end-hashStart == hashes {
			break
		}
	}
	blankSwiftLiteral(content[start:end], builder)
	return end
}

func blankSwiftLiteral(content []byte, builder *strings.Builder) {
	for _, ch := range content {
		if ch == '\n' || ch == '\r' {
			builder.WriteByte(ch)
		} else {
			builder.WriteByte(' ')
		}
	}
}

func resetSwiftStringScanState(state *swiftStringScanState) {
	state.inString = false
	state.multiline = false
	state.rawHashCount = 0
	state.escaped = false
}

func consumeSwiftBlockCommentContent(content []byte, index int, builder *strings.Builder, state *swiftStringScanState) int {
	if startsSwiftBlockComment(content, index) {
		state.blockDepth++
		builder.WriteString("  ")
		return index + 2
	}
	if endsSwiftBlockComment(content, index) {
		state.blockDepth--
		builder.WriteString("  ")
		return index + 2
	}
	if ch := content[index]; ch == '\n' || ch == '\r' {
		state.lastCodeEnd = index + 1
		builder.WriteByte(ch)
		return index + 1
	}
	builder.WriteByte(' ')
	return index + 1
}

func consumeSwiftStringContentPreservingContent(content []byte, index int, builder *strings.Builder, state *swiftStringScanState) int {
	if !state.escaped && matchesSwiftStringDelimiter(content, index, state.rawHashCount, state.multiline) {
		delimiterLen := swiftStringDelimiterLength(state.rawHashCount, state.multiline)
		builder.Write(content[index : index+delimiterLen])
		resetSwiftStringScanState(state)
		return index + delimiterLen
	}

	if !state.escaped {
		if end := swiftStringEscapeEnd(content, index, state.rawHashCount); end > index {
			state.escaped = true
			builder.Write(content[index:end])
			return end
		}
	}
	state.escaped = false
	builder.WriteByte(content[index])
	return index + 1
}

// A raw string escape must start with a backslash and the delimiter's hash count.
func swiftStringEscapeEnd(content []byte, index, hashes int) int {
	end := index + 1 + hashes
	if content[index] != '\\' || end >= len(content) {
		return index
	}
	for _, ch := range content[index+1 : end] {
		if ch != '#' {
			return index
		}
	}
	return end
}

func detectSwiftStringStart(content []byte, index int) (int, int, bool, bool) {
	cursor := index
	for cursor < len(content) && content[cursor] == '#' {
		cursor++
	}
	if cursor >= len(content) || content[cursor] != '"' {
		return 0, index, false, false
	}
	hashCount := cursor - index
	if cursor+2 < len(content) && content[cursor+1] == '"' && content[cursor+2] == '"' {
		return hashCount, cursor + 3, true, true
	}
	return hashCount, cursor + 1, false, true
}

func matchesSwiftStringDelimiter(content []byte, index, rawHashCount int, multiline bool) bool {
	delimiterLen := swiftStringDelimiterLength(rawHashCount, multiline)
	if index+delimiterLen > len(content) {
		return false
	}
	quoteCount := 1
	if multiline {
		quoteCount = 3
	}
	for offset := 0; offset < quoteCount; offset++ {
		if content[index+offset] != '"' {
			return false
		}
	}
	for offset := 0; offset < rawHashCount; offset++ {
		if content[index+quoteCount+offset] != '#' {
			return false
		}
	}
	return true
}

func swiftStringDelimiterLength(rawHashCount int, multiline bool) int {
	quoteCount := 1
	if multiline {
		quoteCount = 3
	}
	return quoteCount + rawHashCount
}

func startsSwiftLineComment(content []byte, index int) bool {
	return index+1 < len(content) && content[index] == '/' && content[index+1] == '/'
}

func startsSwiftBlockComment(content []byte, index int) bool {
	return index+1 < len(content) && content[index] == '/' && content[index+1] == '*'
}

func endsSwiftBlockComment(content []byte, index int) bool {
	return index+1 < len(content) && content[index] == '*' && content[index+1] == '/'
}

func blankSwiftLineComment(content []byte, index int, builder *strings.Builder) int {
	for index < len(content) && content[index] != '\n' {
		builder.WriteByte(' ')
		index++
	}
	return index
}
