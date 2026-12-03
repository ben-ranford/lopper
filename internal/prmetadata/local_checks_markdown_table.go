package prmetadata

import (
	"regexp"
	"strings"
)

const markdownTableSpace = " \t\v\f"

var markdownTableDelimiter = regexp.MustCompile(`^\|?[ \t\v\f]*:?-+:?(?:[ \t\v\f]*\|[ \t\v\f]*:?-+:?)*[ \t\v\f]*\|?[ \t\v\f]*$`)

func startsMarkdownTable(header, delimiter string) bool {
	// A bare line of dashes is a Setext underline.
	if !strings.ContainsAny(delimiter, "|:") || indentedMarkdownCode(delimiter) {
		return false
	}
	delimiter = strings.Trim(delimiter, markdownTableSpace)
	return markdownTableDelimiter.MatchString(delimiter) &&
		markdownTableColumns(header) == markdownTableColumns(delimiter)
}

func markdownTableColumns(row string) int {
	row = strings.Trim(row, markdownTableSpace)
	row, _ = strings.CutPrefix(row, "|")
	if row == "" {
		return 0
	}
	columns := 1
	for i := 0; i < len(row); i++ {
		switch row[i] {
		case '\\':
			if i+1 < len(row) && (row[i+1] == '\\' || row[i+1] == '|') {
				i++
			}
		case '|':
			if i+1 < len(row) {
				columns++
			}
		}
	}
	return columns
}

func (b *markdownBlock) continueTable(line string) bool {
	b.table = b.table && markdownTableDataLine(line)
	return b.table
}

func markdownTableDataLine(line string) bool {
	if breaksMarkdownParagraph(line) || indentedMarkdownCode(line) || standaloneHTMLTag(line) {
		return false
	}
	_, listStart := listItemContentStart(expandContainerTabs(line), false)
	return listStart == 0
}

func (b *markdownBlock) startsTable(line string, following []string) bool {
	if len(following) == 0 || breaksMarkdownParagraph(line) {
		return false
	}
	delimiter, continued := b.contentWithinContainers(strings.TrimSuffix(following[0], "\r"))
	return continued == len(b.containers) && startsMarkdownTable(line, delimiter)
}

func endsInlineParagraph(line string, following []string) bool {
	return breaksMarkdownParagraph(line) ||
		len(following) != 0 && startsMarkdownTable(line, strings.TrimSuffix(following[0], "\r"))
}
