package prmetadata

import "strings"

func shortInlineCommentEnd(text string) int {
	switch {
	case strings.HasPrefix(text, ">"):
		return 1
	case strings.HasPrefix(text, "->"):
		return 2
	default:
		return 0
	}
}

func markdownInlineCommentEnd(text string) int {
	for from := 0; from < len(text); {
		position := strings.Index(text[from:], "-->")
		if position < 0 {
			break
		}
		start := from + position
		run := start
		for run > from && text[run-1] == '-' {
			run--
		}
		from = start + len("-->")
		// GFM consumes interior runs of three dashes. The final two
		// dashes must remain available to close a Markdown comment.
		if (start-run)%3 == 0 {
			return from
		}
	}
	return 0
}

func hasMarkdownInlineCommentEnd(line string, following []string) bool {
	if markdownInlineCommentEnd(line) > 0 {
		return true
	}
	for i, next := range following {
		next = strings.TrimSuffix(next, "\r")
		if endsInlineParagraph(next, following[i+1:]) {
			break
		}
		if markdownInlineCommentEnd(next) > 0 {
			return true
		}
	}
	return false
}

func nextInlineCommentClose(line string) (string, bool) {
	closeAt := strings.Index(line, "-->")
	// Once Markdown emits the comment, HTML also allows an abrupt close.
	if abrupt := strings.Index(line, "--!>"); abrupt >= 0 && (closeAt < 0 || abrupt < closeAt) {
		return line[abrupt+len("--!>"):], true
	}
	if closeAt < 0 {
		return "", false
	}
	return line[closeAt+len("-->"):], true
}
