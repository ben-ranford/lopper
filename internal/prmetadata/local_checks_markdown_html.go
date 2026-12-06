package prmetadata

import (
	"regexp"
	"strings"
)

var inlineHTMLDeclaration = regexp.MustCompile(`^<![A-Z]+(?:[ \t]|$)`)

// Inline special HTML ends at a complete delimiter outside its content.
var markdownInlineSpecialHTML = regexp.MustCompile(`^<(?:\?(?:[^?\x00]|\?[^>\x00])*\?>|!\[CDATA\[(?:[^\]\x00]|\][^\]\x00]|\]\][^>\x00])*\]\]>|![A-Z]+[[:space:]][^>\x00]*>)`)
var preformattedTag = regexp.MustCompile(`(?i)^<(/?)pre(?:[ \t\r\f\v>/]|$)`)

func markdownBlankLine(line string) bool {
	return strings.Trim(line, " \t") == ""
}

func standaloneHTMLTag(line string) bool {
	source := strings.TrimLeft(line, " ")
	tag := markdownHTMLTag.FindString(source)
	return tag != "" && markdownBlankLine(source[len(tag):])
}

func specialHTMLEnd(line string) string {
	switch {
	case strings.HasPrefix(line, "<?"):
		return "?>"
	case strings.HasPrefix(line, "<![CDATA["):
		return "]]>"
	case len(line) > 2 && strings.HasPrefix(line, "<!") && line[2] >= 'A' && line[2] <= 'Z':
		return ">"
	default:
		return ""
	}
}

func markdownSpecialHTMLEnd(line string) string {
	if indentedMarkdownCode(line) {
		return ""
	}
	return specialHTMLEnd(strings.TrimLeft(line, " "))
}

func (b *markdownBlock) startSpecialHTMLBlock(line string) bool {
	b.rawHTMLEnd = markdownSpecialHTMLEnd(line)
	if b.rawHTMLEnd == "" {
		return false
	}
	b.skipSpecialHTMLBlock(line)
	return true
}

func (b *markdownBlock) skipSpecialHTMLBlock(line string) {
	if _, after, closed := strings.Cut(line, b.rawHTMLEnd); closed {
		b.rawHTMLEnd = ""
		b.skipRawHTMLLine(after, nil)
	}
}

type htmlLookahead struct {
	lines []string
	block *markdownBlock
}

func (h *htmlLookahead) content(index int) string {
	line := strings.TrimSuffix(h.lines[index], "\r")
	if h.block != nil && len(h.block.containers) > 0 {
		line, _ = h.block.contentWithinContainers(line)
	}
	return line
}

func (h *htmlLookahead) endsParagraph(line string, index int) bool {
	return breaksMarkdownParagraph(line) ||
		index+1 < len(h.lines) && startsMarkdownTable(line, h.content(index+1))
}

func (b *markdownBlock) closingInlineHTML(line string, following []string) (inlineEnd, bool) {
	view := htmlLookahead{lines: following, block: b}
	if end, found := closingSpecialHTML(line, view, false); found {
		return end, true
	}
	return closingInlineTag(line, view)
}

func closingInlineTag(line string, following htmlLookahead) (inlineEnd, bool) {
	if !markdownHTMLTagStart.MatchString(line) {
		return inlineEnd{}, false
	}
	if tag := markdownHTMLTag.FindString(line); tag != "" {
		return inlineEnd{column: len(tag)}, true
	}
	var search htmlTagSearch
	if _, stopped := search.endColumn(line[1:]); stopped {
		return inlineEnd{}, false
	}
	for i := range following.lines {
		next := following.content(i)
		if following.endsParagraph(next, i) {
			break
		}
		column, stopped := search.endColumn(next)
		if !stopped {
			continue
		}
		if column > 0 && following.completeTag(line, i, next[:column]) {
			return inlineEnd{line: i + 1, column: column}, true
		}
		break
	}
	return inlineEnd{}, false
}

type htmlTagSearch struct {
	quote      byte
	needsValue bool
}

// Stop at a closing delimiter or syntax that cannot continue a tag. Build the
// candidate only after finding its end, then validate its attributes together.
func (s *htmlTagSearch) endColumn(line string) (int, bool) {
	for i := 0; i < len(line); i++ {
		char := line[i]
		if s.quote != 0 {
			if char == s.quote {
				s.quote = 0
			}
			continue
		}
		switch char {
		case '>':
			return i + 1, true
		case '<':
			return 0, true
		case '\'', '"':
			if !s.needsValue {
				return 0, true
			}
			s.quote, s.needsValue = char, false
		case '=':
			s.needsValue = true
		case ' ', '\t', '\r', '\f', '\v':
		default:
			s.needsValue = false
		}
	}
	return 0, false
}

func (h *htmlLookahead) completeTag(first string, lastIndex int, last string) bool {
	var tag strings.Builder
	tag.WriteString(first)
	for i := 0; i < lastIndex; i++ {
		tag.WriteByte('\n')
		tag.WriteString(h.content(i))
	}
	tag.WriteByte('\n')
	tag.WriteString(last)
	return len(markdownHTMLTag.FindString(tag.String())) == tag.Len()
}

func closingSpecialHTML(line string, following htmlLookahead, raw bool) (inlineEnd, bool) {
	delimiter := specialHTMLEnd(line)
	if delimiter == "" || delimiter == ">" && !raw && !inlineHTMLDeclaration.MatchString(line) {
		return inlineEnd{}, false
	}
	if at := strings.Index(line, delimiter); at >= 0 {
		return inlineEnd{column: at + len(delimiter)}, true
	}
	for i := range following.lines {
		next := following.content(i)
		if markdownBlankLine(next) || !raw && following.endsParagraph(next, i) {
			break
		}
		if at := strings.Index(next, delimiter); at >= 0 {
			return inlineEnd{line: i + 1, column: at + len(delimiter)}, true
		}
	}
	return inlineEnd{}, false
}

func (b *markdownBlock) startRawText(line string, following []string) bool {
	tag := markdownRawTextStart.FindStringSubmatch(line)
	if len(tag) == 0 {
		return false
	}
	b.rawText = strings.ToLower(tag[1])
	tagLine := strings.TrimLeft(line, " ")
	content := ""
	if end, found := closingRawTag(tagLine, following); found {
		b.trackPreformattedTag(tagLine)
		if end.line > 0 {
			b.inlineLiteral = end
			return true
		}
		content = tagLine[end.column:]
	}
	b.scanRawText(line, content, following)
	return true
}

func (b *markdownBlock) skipRawTextLine(line string, following []string) bool {
	skip := b.rawText != "pre" || len(b.preformatted) > 0
	b.scanRawText(line, line, following)
	return skip || b.danglingComment
}

func (b *markdownBlock) scanRawText(line, content string, following []string) {
	if b.rawText == "pre" {
		b.skipRawHTMLLine(content, following)
	}
	if markdownRawTextEnd.MatchString(line) {
		b.rawText = ""
	}
}

// GFM ends the raw block at any raw-text closing delimiter. The rendered pre
// element only closes when the HTML scanner finds an actual closing tag.
func (b *markdownBlock) trackPreformattedTag(line string) {
	tag := preformattedTag.FindStringSubmatch(line)
	if len(tag) == 0 {
		return
	}
	if tag[1] == "" {
		b.preformatted = append(b.preformatted, len(b.containers))
	} else if len(b.preformatted) > 0 {
		b.preformatted = b.preformatted[:len(b.preformatted)-1]
	}
}

func (b *markdownBlock) startRawCommentBlock(line string, following []string) bool {
	_, rest, _ := strings.Cut(line, "<!--")
	b.rawComment = shortInlineCommentEnd(rest) == 0
	return b.skipRawCommentBlock(line, following)
}

// A raw Markdown comment block and a rendered HTML comment can close on
// different lines. After an abrupt HTML close the remaining source is still raw.
func (b *markdownBlock) skipRawCommentBlock(line string, following []string) bool {
	if strings.Contains(line, "-->") {
		b.rawComment = false
	}
	return b.skipRawHTMLLine(line, following)
}

// In an ordinary HTML block, Markdown fences and links are literal text.
// Track actual HTML tags and comments while allowing visible text lines.
func (b *markdownBlock) skipRawHTMLLine(line string, following []string) bool {
	skip := b.danglingComment
	for line != "" {
		if b.danglingComment {
			var found bool
			line, found = nextHTMLCommentClose(line)
			b.danglingComment = !found
			continue
		}
		at := strings.IndexByte(line, '<')
		if at < 0 {
			break
		}
		line = line[at:]
		if rest, opened := strings.CutPrefix(line, "<!--"); opened {
			end := shortInlineCommentEnd(rest)
			line, b.danglingComment, skip = rest[end:], end == 0, true
			continue
		}
		if b.rawText == "" && b.startRawText(line, following) {
			return true
		}
		view := htmlLookahead{lines: following}
		if end, found := closingSpecialHTML(line, view, true); found {
			line = b.afterInlineRange(line, end)
			continue
		}
		line = b.afterRawTag(line, following)
	}
	return skip || b.unfinishedRawTag
}

func (b *markdownBlock) afterRawTag(line string, following []string) string {
	if end, found := closingRawTag(line, following); found {
		b.trackPreformattedTag(line)
		return b.afterInlineRange(line, end)
	}
	if b.ordinaryHTML && markdownHTMLTagStart.MatchString(line) {
		// An opener in a raw block can consume the remaining rendered text.
		b.unfinishedRawTag = true
		return ""
	}
	return line[1:]
}
