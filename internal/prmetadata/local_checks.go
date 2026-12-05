package prmetadata

import (
	"fmt"
	"regexp"
	"strings"
)

const localChecksPrefix = "Local-Checks: make ci @ "
const markdownDelimiterChars = "<`\\[]!"

// CommonMark angle autolinks keep punctuation in the URI or email literal.
const autolinkURI = `[A-Za-z][A-Za-z0-9.+-]{1,31}:[^\x00-\x20\x7f<>]*`
const autolinkEmailLabel = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`
const autolinkEmail = `[A-Za-z0-9.!#$%&'*+/=?^_\x60{|}~-]+@` + autolinkEmailLabel + `(?:\.` + autolinkEmailLabel + `)*`

var markdownAutolink = regexp.MustCompile(`^<(?:` + autolinkURI + `|` + autolinkEmail + `)>`)
var fullHeadSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
var markdownCommentBlock = regexp.MustCompile("^ {0,3}<!--")
var markdownFence = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
var markdownATXHeading = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]|$)`)
var markdownParagraphMarker = regexp.MustCompile(`^ {0,3}(?:>|(?:[-+*]|1[.)])[ \t]+[^ \t]|(?:=+|-+)[ \t]*$)`)
var markdownRawTextStart = regexp.MustCompile(`(?i)^ {0,3}<(pre|script|style|textarea)(?:[ \t>]|$)`)
var markdownRawTextEnd = regexp.MustCompile(`(?i)</(?:pre|script|style|textarea)>`)
var markdownHTMLTagStart = regexp.MustCompile(`^</?[A-Za-z][A-Za-z0-9-]*(?:[ \t/>]|$)`)
var markdownHTMLTag = regexp.MustCompile(`^<(?:/[A-Za-z][A-Za-z0-9-]*[[:space:]]*|` +
	`[A-Za-z][A-Za-z0-9-]*(?:[[:space:]]+[A-Za-z_:][A-Za-z0-9_.:-]*` +
	`(?:[[:space:]]*=[[:space:]]*(?:[^[:space:]"'\x60=<>]+|'[^']*'|"[^"]*"))?)*[[:space:]]*/?)>`)
var markdownHTMLBlockStart = regexp.MustCompile(`(?i)^ {0,3}</?(?:` +
	`address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|` +
	`fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|` +
	`menuitem|nav|noframes|ol|optgroup|option|p|param|section|source|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul` +
	`)(?:[ \t>]|/>|$)`)

// ValidateLocalChecks checks the contributor's declaration against the event head.
func ValidateLocalChecks(body, headSHA string) error {
	if !fullHeadSHA.MatchString(headSHA) {
		return fmt.Errorf("local checks validation requires a full lowercase PR head SHA")
	}
	lines := localCheckDeclarations(body)
	if len(lines) != 1 {
		return fmt.Errorf("add exactly one Local-Checks declaration outside code blocks and comments using %s<current head SHA>", localChecksPrefix)
	}
	declared, ok := strings.CutPrefix(lines[0], localChecksPrefix)
	if !ok || !fullHeadSHA.MatchString(declared) {
		return fmt.Errorf("invalid Local-Checks declaration. Use %s followed by the full lowercase SHA from git rev-parse HEAD", strings.TrimSpace(localChecksPrefix))
	}
	if declared != headSHA {
		return fmt.Errorf("the Local-Checks declaration is stale. Run make ci on %s and update the declaration", headSHA)
	}
	return nil
}

func localCheckDeclarations(body string) []string {
	references := make(map[string]struct{})
	sourceLines := strings.Split(body, "\n")
	lines := scanLocalCheckDeclarations(sourceLines, references)
	if len(references) > 0 {
		// A reference can be defined after the link or image that uses it.
		return scanLocalCheckDeclarations(sourceLines, references)
	}
	return lines
}

func scanLocalCheckDeclarations(sourceLines []string, references map[string]struct{}) []string {
	var lines []string
	block := markdownBlock{references: references}
	for i, rawLine := range sourceLines {
		block.sourceLine = i
		line := strings.TrimSuffix(rawLine, "\r")
		if !block.skip(line, sourceLines[i+1:]) && strings.HasPrefix(line, "Local-Checks:") {
			lines = append(lines, line)
		}
	}
	return lines
}

type markdownBlock struct {
	fence           string
	containers      []markdownContainer
	comment         bool
	rawComment      bool
	danglingComment bool
	inlineLiteral   inlineEnd
	paragraph       bool
	rawText         string
	preformatted    []int
	rawHTMLEnd      string
	ordinaryHTML    bool
	table           bool
	referenceLines  int
	references      map[string]struct{}
	linkLabels      []markdownLinkLabel
	sourceLine      int
}

func (b *markdownBlock) skip(line string, following []string) bool {
	// A verified definition can include lazy continuation lines without container markers.
	if b.referenceLines > 0 {
		b.referenceLines--
		return true
	}
	content := b.containerContent(line)
	preformatted := len(b.preformatted) > 0
	if markdownBlankLine(content) {
		b.ordinaryHTML = false
	}
	if b.skipContinuingBlock(line, content, following) {
		return true
	}
	if b.rawText != "" {
		return b.skipRawTextLine(line, following)
	}
	if b.ordinaryHTML {
		return b.skipRawHTMLLine(content, following) || preformatted
	}
	if b.continueTable(content) {
		return preformatted || b.danglingComment
	}
	if !b.comment {
		content = b.startContainers(content)
	}
	if !b.paragraph || breaksMarkdownParagraph(content) {
		b.linkLabels = b.linkLabels[:0]
	}
	if !b.comment && b.startLiteralBlock(content, following) {
		b.paragraph = false
		return true
	}
	return b.skipInlineParagraph(content, following) || preformatted
}

func (b *markdownBlock) skipInlineParagraph(line string, following []string) bool {
	if !b.comment && b.startsTable(line, following) {
		// The declaration must occupy its own source line. Inline markup
		// in a table cell cannot affect that declaration on another row.
		b.table, b.paragraph = true, false
		return b.danglingComment
	}
	startsComment := markdownCommentBlock.MatchString(line)
	b.paragraph = !b.rawComment && !startsComment && !markdownBlankLine(line) && !markdownParagraphBreak(line)
	if markdownATXHeading.MatchString(line) {
		following = nil
	}
	return b.skipComments(line, following, startsComment)
}

func (b *markdownBlock) skipContinuingBlock(line, content string, following []string) bool {
	if b.inlineLiteral.line > 0 {
		b.inlineLiteral.line--
		if b.inlineLiteral.line == 0 {
			if b.inlineLiteral.relative {
				line = content
			}
			b.resumeAfterInlineLiteral(line, following)
		}
		return true
	}
	if b.fence != "" {
		if closesMarkdownFence(content, b.fence) {
			b.fence = ""
		}
		return true
	}
	if b.rawHTMLEnd != "" {
		b.skipSpecialHTMLBlock(line)
		return true
	}
	return false
}

func (b *markdownBlock) resumeAfterInlineLiteral(line string, following []string) {
	content := line[b.inlineLiteral.column:]
	switch {
	case b.rawText != "":
		b.scanRawText(line, content, following)
	case b.ordinaryHTML:
		b.skipRawHTMLLine(content, following)
	default:
		b.skipComments(content, following, false)
	}
}

func (b *markdownBlock) startLiteralBlock(line string, following []string) bool {
	if !b.paragraph && indentedMarkdownCode(line) {
		return true
	}
	if b.startRawText(line, following) {
		return true
	}
	if b.startSpecialHTMLBlock(line) {
		return true
	}
	if markdownHTMLBlockStart.MatchString(line) || !b.paragraph && standaloneHTMLTag(line) {
		b.ordinaryHTML = true
		b.skipRawHTMLLine(line, following)
		return true
	}
	b.fence = openingMarkdownFence(line)
	if b.fence != "" {
		return true
	}
	if b.paragraph {
		return false
	}
	lines, label := b.markdownLinkReferenceEnd(line, following)
	b.referenceLines = lines
	if label == "" {
		return false
	}
	b.references[label] = struct{}{}
	return true
}

func (b *markdownBlock) skipComments(line string, following []string, startsBlock bool) bool {
	if !b.comment {
		b.rawComment = startsBlock
	}
	endsBlock := b.rawComment && strings.Contains(line, "-->")
	sawComment := b.comment || b.danglingComment
	for {
		rest, found := b.nextCommentDelimiter(line, following)
		if !found {
			break
		}
		sawComment = true
		b.comment = !b.comment
		b.danglingComment = false
		line = rest
	}
	if endsBlock {
		// A second comment on the raw block's closing line can remain open
		// in the rendered HTML. Only another HTML comment can close it.
		b.danglingComment = b.comment
		b.comment = false
		b.rawComment = false
	}
	return sawComment
}

func (b *markdownBlock) nextCommentDelimiter(line string, following []string) (string, bool) {
	if b.comment {
		if b.rawComment {
			return nextRawHTMLComment(line, true)
		}
		return nextInlineCommentClose(line)
	}
	if b.rawComment {
		_, rest, found := strings.Cut(line, "<!--")
		return rest, found
	}
	for at := strings.IndexAny(line, markdownDelimiterChars); at >= 0; at = strings.IndexAny(line, markdownDelimiterChars) {
		line = line[at:]
		if rest, found := strings.CutPrefix(line, "<!--"); found {
			if end := shortInlineCommentEnd(rest); end > 0 {
				line = rest[end:]
				continue
			}
			if hasMarkdownInlineCommentEnd(rest, b.inlineContainerLines(following)) {
				return rest, true
			}
		}
		line = b.afterInlineLiteral(line, following)
		if b.inlineLiteral.line > 0 {
			b.inlineLiteral.relative = true
		}
	}
	return "", false
}

func (b *markdownBlock) afterInlineLiteral(line string, following []string) string {
	var end inlineEnd
	switch line[0] {
	case '`':
		end = closingCodeSpan(line, b.inlineContainerLines(following))
	case '\\':
		return afterMarkdownEscape(line[1:])
	case '[':
		b.linkLabels = append(b.linkLabels, b.openingLinkLabel(line, following))
		return line[1:]
	case ']':
		return b.afterLinkLabel(line[1:], following)
	case '!':
		return b.afterImage(line, following)
	default:
		if link := markdownAutolink.FindString(line); link != "" {
			return line[len(link):]
		}
		var found bool
		if end, found = b.closingInlineHTML(line, following); !found {
			return line[1:]
		}
		b.trackPreformattedTag(line)
	}
	return b.afterInlineRange(line, end)
}

func (b *markdownBlock) afterImage(line string, following []string) string {
	if strings.HasPrefix(line, "![") {
		if end, found := markdownImageEnd(line, b.inlineContainerLines(following), b.references); found {
			return b.afterInlineRange(line, end)
		}
	}
	return line[1:]
}

func (b *markdownBlock) afterLinkLabel(line string, following []string) string {
	if len(b.linkLabels) == 0 {
		return line
	}
	label := b.linkLabels[len(b.linkLabels)-1]
	b.linkLabels = b.linkLabels[:len(b.linkLabels)-1]
	if strings.HasPrefix(line, "(") {
		if end, found := markdownInlineLinkEnd(line, b.inlineContainerLines(following)); found {
			b.linkLabels = b.linkLabels[:0]
			return b.afterInlineRange(line, end)
		}
	}
	return b.afterReferenceLink(line, following, label)
}

func (b *markdownBlock) afterInlineRange(line string, end inlineEnd) string {
	if end.line == 0 {
		return line[end.column:]
	}
	b.inlineLiteral = end
	return ""
}

func afterMarkdownEscape(line string) string {
	if len(line) > 0 && strings.ContainsRune(markdownDelimiterChars, rune(line[0])) {
		return line[1:]
	}
	return line
}

func breaksMarkdownParagraph(line string) bool {
	return strings.Trim(line, " \t") == "" || openingMarkdownFence(line) != "" ||
		markdownCommentBlock.MatchString(line) || markdownRawTextStart.MatchString(line) ||
		markdownSpecialHTMLEnd(line) != "" ||
		markdownHTMLBlockStart.MatchString(line) || markdownParagraphBreak(line)
}

func markdownParagraphBreak(line string) bool {
	return markdownATXHeading.MatchString(line) || markdownParagraphMarker.MatchString(line) || markdownThematicBreak.MatchString(line)
}

func markdownParagraphSource(line string, following []string) string {
	var source strings.Builder
	source.WriteString(line)
	for i, next := range following {
		next = strings.TrimSuffix(next, "\r")
		if endsInlineParagraph(next, following[i+1:]) {
			break
		}
		source.WriteByte('\n')
		source.WriteString(next)
	}
	return source.String()
}

type inlineEnd struct {
	line     int
	column   int
	relative bool
}

func inlineEndAt(content string) inlineEnd {
	return inlineEnd{line: strings.Count(content, "\n"), column: len(content) - 1 - strings.LastIndexByte(content, '\n')}
}

func closingCodeSpan(line string, following []string) inlineEnd {
	width := backtickRun(line)
	if column := matchingBackticks(line[width:], width); column >= 0 {
		return inlineEnd{column: width + column}
	}
	for i, next := range following {
		next = strings.TrimSuffix(next, "\r")
		if endsInlineParagraph(next, following[i+1:]) {
			break
		}
		if column := matchingBackticks(next, width); column >= 0 {
			return inlineEnd{line: i + 1, column: column}
		}
	}
	// An unmatched backtick run is ordinary text.
	return inlineEnd{column: width}
}

func matchingBackticks(line string, width int) int {
	for column := 0; column < len(line); {
		at := strings.IndexByte(line[column:], '`')
		if at < 0 {
			break
		}
		column += at
		run := backtickRun(line[column:])
		column += run
		if run == width {
			return column
		}
	}
	return -1
}

func backtickRun(line string) int {
	return len(line) - len(strings.TrimLeft(line, "`"))
}

func indentedMarkdownCode(line string) bool {
	tail := strings.TrimLeft(line, " ")
	return len(line)-len(tail) >= 4 || strings.HasPrefix(tail, "\t")
}

func openingMarkdownFence(line string) string {
	match := markdownFence.FindStringSubmatch(line)
	if len(match) == 0 || match[1][0] == '`' && strings.ContainsRune(line[len(match[0]):], '`') {
		return ""
	}
	return match[1]
}

func closesMarkdownFence(line, fence string) bool {
	match := markdownFence.FindStringSubmatch(line)
	return len(match) > 0 && strings.HasPrefix(match[1], fence) && strings.TrimSpace(line[len(match[0]):]) == ""
}
