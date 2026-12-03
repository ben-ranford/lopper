package prmetadata

import (
	"regexp"
	"strings"
)

var markdownListMarker = regexp.MustCompile(`^ {0,3}([-+*]|[0-9]{1,9}[.)])( +|$)`)
var markdownThematicBreak = regexp.MustCompile(`^ {0,3}(?:\*(?:[ \t]*\*){2,}|-(?:[ \t]*-){2,}|_(?:[ \t]*_){2,})[ \t]*$`)
var markdownQuoteMarker = regexp.MustCompile(`^ {0,3}> ?`)

type markdownContainer struct {
	indent int
	quote  bool
}

// containerContent removes the active list or quote markers from a line.
func (b *markdownBlock) containerContent(line string) string {
	if len(b.containers) == 0 {
		return line
	}
	content, continued := b.contentWithinContainers(line)
	if continued < len(b.containers) && (!b.paragraph || breaksMarkdownParagraph(content) || markdownListMarker.MatchString(content)) {
		b.endContainerBlock(continued)
		b.containers = b.containers[:continued]
	}
	return content
}

func (b *markdownBlock) contentWithinContainers(line string) (string, int) {
	content := expandContainerTabs(line)
	for i, container := range b.containers {
		if next, continued := container.continuation(content); continued {
			content = next
			continue
		}
		if i == 0 {
			return line, 0
		}
		return content, i
	}
	return content, len(b.containers)
}

// Inline Markdown inside a container can span a continuation without its marker.
func (b *markdownBlock) inlineContainerLines(following []string) []string {
	if len(b.containers) == 0 {
		return following
	}
	var lines []string
	for _, line := range following {
		content, _ := b.contentWithinContainers(strings.TrimSuffix(line, "\r"))
		if breaksMarkdownParagraph(content) {
			break
		}
		lines = append(lines, content)
	}
	return lines
}

func (c *markdownContainer) continuation(line string) (string, bool) {
	if c.quote {
		if prefix := markdownQuoteMarker.FindStringIndex(line); len(prefix) > 0 {
			return line[prefix[1]:], true
		}
		return line, false
	}
	if len(line) >= c.indent && strings.Count(line[:c.indent], " ") == c.indent {
		return line[c.indent:], true
	}
	return line, markdownBlankLine(line)
}

func (b *markdownBlock) endContainerBlock(remaining int) {
	b.fence, b.rawText, b.rawHTMLEnd = "", "", ""
	b.ordinaryHTML, b.paragraph, b.table = false, false, false
	b.inlineLiteral, b.referenceLines = inlineEnd{}, 0
	for len(b.preformatted) > 0 && b.preformatted[len(b.preformatted)-1] > remaining {
		b.preformatted = b.preformatted[:len(b.preformatted)-1]
	}
	if b.rawComment && b.comment {
		// A rendered HTML comment can extend beyond its Markdown container.
		b.rawComment, b.comment, b.danglingComment = false, false, true
	}
}

func (b *markdownBlock) startContainers(line string) string {
	expanded := expandContainerTabs(line)
	for {
		container, position := openingContainer(expanded, b.paragraph)
		if position == 0 {
			return line
		}
		b.containers = append(b.containers, container)
		b.paragraph = false
		expanded = expanded[position:]
		line = expanded
	}
}

func openingContainer(line string, paragraph bool) (markdownContainer, int) {
	if prefix := markdownQuoteMarker.FindStringIndex(line); len(prefix) > 0 {
		return markdownContainer{quote: true}, prefix[1]
	}
	columns, position := listItemContentStart(line, paragraph)
	return markdownContainer{indent: columns}, position
}

func listItemContentStart(line string, paragraph bool) (columns, position int) {
	match := markdownListMarker.FindStringSubmatch(line)
	if len(match) == 0 || markdownThematicBreak.MatchString(line) {
		return 0, 0
	}
	marker := match[1]
	position = len(match[0])
	if paragraph && (markdownBlankLine(line[position:]) || len(marker) > 1 && marker != "1." && marker != "1)") {
		return 0, 0
	}
	switch spaces := len(match[2]); {
	case spaces == 0:
		return position + 1, position
	case spaces > 4:
		position -= spaces - 1
	}
	return position, position
}

func expandContainerTabs(line string) string {
	if !strings.ContainsRune(line, '\t') {
		return line
	}
	var expanded strings.Builder
	for _, char := range line {
		if char == '\t' {
			expanded.WriteString(strings.Repeat(" ", 4-expanded.Len()%4))
		} else {
			expanded.WriteRune(char)
		}
	}
	return expanded.String()
}
