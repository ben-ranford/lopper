package prmetadata

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var markdownReferenceLabel = regexp.MustCompile(`^ {0,3}\[((?:\\[\s\S]|[^\[\]\\])+)\]:`)
var markdownAngleDestination = regexp.MustCompile(`^<(?:\\[^\r\n]|[^<>\r\n\\])*>`)
var markdownLinkTitle = regexp.MustCompile(`^(?:"(?:\\[\s\S]|[^"\\])*"|'(?:\\[\s\S]|[^'\\])*'|\((?:\\[\s\S]|[^()\\])*\))`)

// markdownLinkReferenceEnd recognizes a complete reference definition. A title
// on a separate line remains visible if it has trailing non-space text.
func markdownLinkReferenceEnd(line string, following []string) (int, string) {
	if !strings.HasPrefix(strings.TrimLeft(line, " "), "[") {
		return 0, ""
	}
	source := markdownParagraphSource(line, following)
	label := markdownReferenceLabel.FindStringSubmatch(source)
	if len(label) == 0 || strings.TrimSpace(label[1]) == "" || utf8.RuneCountInString(label[1]) > 999 {
		return 0, ""
	}
	destination := skipReferenceSpace(source[len(label[0]):])
	length := markdownLinkDestinationLength(destination)
	if length == 0 {
		return 0, ""
	}
	if end, found := referenceDefinitionEnd(source, destination[length:]); found {
		return end, normalizeReferenceLabel(label[1])
	}
	return 0, ""
}

func normalizeReferenceLabel(label string) string {
	return strings.ToUpper(strings.Join(strings.Fields(label), " "))
}

func skipReferenceSpace(source string) string {
	source = strings.TrimLeft(source, " \t")
	if rest, found := strings.CutPrefix(source, "\n"); found {
		return strings.TrimLeft(rest, " \t")
	}
	return source
}

func markdownLinkDestinationLength(source string) int {
	if strings.HasPrefix(source, "<") {
		return len(markdownAngleDestination.FindString(source))
	}
	depth := 0
	length := 0
	for length < len(source) && source[length] > ' ' && source[length] != 127 {
		switch source[length] {
		case '\\':
			if length+1 < len(source) && strings.ContainsRune("()\\", rune(source[length+1])) {
				length++
			}
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return length
			}
			depth--
		}
		length++
	}
	if depth != 0 {
		return 0
	}
	return length
}

func referenceDefinitionEnd(source, remainder string) (int, bool) {
	if title := skipReferenceSpace(remainder); len(title) < len(remainder) {
		if match := markdownLinkTitle.FindString(title); match != "" && referenceLineIsBlank(title[len(match):]) {
			return strings.Count(source[:len(source)-len(title)+len(match)], "\n"), true
		}
	}
	if !referenceLineIsBlank(remainder) {
		return 0, false
	}
	return strings.Count(source[:len(source)-len(remainder)], "\n"), true
}

func referenceLineIsBlank(source string) bool {
	line, _, _ := strings.Cut(source, "\n")
	return strings.Trim(line, " \t") == ""
}

// markdownInlineLinkEnd skips the destination and title after a label. The
// label itself remains ordinary visible text.
func markdownInlineLinkEnd(line string, following []string) (inlineEnd, bool) {
	source := markdownParagraphSource(line[1:], following)
	closing := inlineLinkClosingSuffix(source)
	if closing == "" {
		return inlineEnd{}, false
	}
	return inlineEndAt("(" + source[:len(source)-len(closing)+1]), true
}

func inlineLinkClosingSuffix(source string) string {
	destination := skipReferenceSpace(source)
	remainder := destination[markdownLinkDestinationLength(destination):]
	closing := skipReferenceSpace(remainder)
	if strings.HasPrefix(closing, ")") {
		return closing
	}
	if len(closing) < len(remainder) {
		return inlineTitleClosingSuffix(closing)
	}
	return ""
}

func inlineTitleClosingSuffix(source string) string {
	if title := markdownLinkTitle.FindString(source); title != "" {
		if closing := skipReferenceSpace(source[len(title):]); strings.HasPrefix(closing, ")") {
			return closing
		}
	}
	return ""
}
