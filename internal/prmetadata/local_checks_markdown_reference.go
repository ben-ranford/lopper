package prmetadata

import (
	"regexp"
	"strings"
	"unicode"
)

// GitHub's PR renderer accepts up to 1000 bytes between the brackets.
const maxReferenceLabelBytes = 1000
const maxReferenceLabelSource = maxReferenceLabelBytes + len("[]")

var markdownReferenceUse = regexp.MustCompile(`^\[((?:\\[\s\S]|[^\[\]\\])*)\]`)
var unfinishedReferenceLabel = regexp.MustCompile(`^(?:\\[\s\S]|[^\[\]\\])*\\?$`)
var markdownReferenceLabel = regexp.MustCompile(`^ {0,3}\[((?:\\[\s\S]|[^\[\]\\])+)\]:`)
var markdownAngleDestination = regexp.MustCompile(`^<(?:\\[^\r\n]|[^<>\r\n\\])*>`)
var markdownLinkTitle = regexp.MustCompile(`^(?:"(?:\\[\s\S]|[^"\\])*"|'(?:\\[\s\S]|[^'\\])*'|\((?:\\[\s\S]|[^()\\])*\))`)

// markdownLinkReferenceEnd recognizes a complete reference definition. A title
// on a separate line remains visible if it has trailing non-space text.
func (b *markdownBlock) markdownLinkReferenceEnd(line string, following []string) (int, string) {
	if !strings.HasPrefix(strings.TrimLeft(line, " "), "[") {
		return 0, ""
	}
	source := markdownParagraphSource(line, b.inlineContainerLines(following))
	label := markdownReferenceLabel.FindStringSubmatch(source)
	if len(label) == 0 || strings.TrimSpace(label[1]) == "" || len(label[1]) > maxReferenceLabelBytes {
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
	var folded strings.Builder
	for _, char := range strings.Join(strings.Fields(label), " ") {
		if expansion := referenceFoldExpansions[char]; expansion != "" {
			for _, part := range expansion {
				folded.WriteRune(simpleFoldKey(part))
			}
		} else {
			folded.WriteRune(simpleFoldKey(char))
		}
	}
	return folded.String()
}

// The smallest member gives every rune in a simple-fold cycle the same key.
func simpleFoldKey(char rune) rune {
	key := char
	for next := unicode.SimpleFold(char); next != char; next = unicode.SimpleFold(next) {
		key = min(key, next)
	}
	return key
}

type markdownLinkLabel struct {
	text      string
	closeLine int
	closeTail int
}

func (b *markdownBlock) openingLinkLabel(line string, following []string) markdownLinkLabel {
	label, end, found := b.referenceUseLabel(line, following)
	if !found {
		return markdownLinkLabel{}
	}
	closeLine := line
	if end.line > 0 {
		closeLine, _ = b.contentWithinContainers(strings.TrimSuffix(following[end.line-1], "\r"))
	}
	// Bind a shortcut candidate to its own closing bracket. Inline code
	// and HTML can make an earlier raw bracket literal.
	return markdownLinkLabel{text: label, closeLine: b.sourceLine + end.line, closeTail: len(closeLine) - end.column}
}

func (b *markdownBlock) afterReferenceLink(line string, following []string, label markdownLinkLabel) string {
	text := ""
	if label.closeLine == b.sourceLine && label.closeTail == len(line) {
		text = label.text
	}
	ref, end, explicit := b.referenceUseLabel(line, following)
	if ref != "" {
		text = ref
	}
	if !referenceLabelResolves(text, b.references) {
		return line
	}
	// A link inside an active label makes every enclosing link inactive.
	// Its already-scanned text stays visible. Only the explicit reference
	// suffix is skipped.
	b.linkLabels = b.linkLabels[:0]
	if explicit {
		return b.afterInlineRange(line, end)
	}
	return line
}

func (b *markdownBlock) referenceUseLabel(line string, following []string) (string, inlineEnd, bool) {
	if len(b.references) == 0 || !strings.HasPrefix(line, "[") {
		return "", inlineEnd{}, false
	}
	source := line[:min(len(line), maxReferenceLabelSource)]
	if len(following) > 0 && len(source)+1 < maxReferenceLabelSource && unfinishedReferenceLabel.MatchString(source[1:]) {
		source = b.extendReferenceLabel(source, following)
	}
	label := markdownReferenceUse.FindStringSubmatch(source)
	if len(label) == 0 || len(label[1]) > maxReferenceLabelBytes {
		return "", inlineEnd{}, false
	}
	return label[1], inlineEndAt(label[0]), true
}

func (b *markdownBlock) extendReferenceLabel(first string, following []string) string {
	var source strings.Builder
	source.WriteString(first)
	for i, rawLine := range following {
		line, _ := b.contentWithinContainers(strings.TrimSuffix(rawLine, "\r"))
		remaining := maxReferenceLabelSource - source.Len() - 1
		if remaining <= 0 || breaksMarkdownParagraph(line) || b.startsTable(line, following[i+1:]) {
			break
		}
		line = line[:min(len(line), remaining)]
		source.WriteByte('\n')
		source.WriteString(line)
		if !unfinishedReferenceLabel.MatchString(line) {
			break
		}
	}
	return source.String()
}

func referenceLabelResolves(label string, references map[string]struct{}) bool {
	if label == "" || len(label) > maxReferenceLabelBytes {
		return false
	}
	_, found := references[normalizeReferenceLabel(label)]
	return found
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
