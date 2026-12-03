package prmetadata

import (
	"regexp"
	"strings"
)

var markdownImageReference = regexp.MustCompile(`^\[((?:\\[\s\S]|[^\[\]\\])*)\]`)

// An inline image description is rendered as alt text, unlike a link label.
// Leave unmatched image delimiters as ordinary prose.
func markdownImageEnd(line string, following []string, references map[string]struct{}) (inlineEnd, bool) {
	source := markdownParagraphSource(line[2:], following)
	labelEnd := imageLabelEnd(source)
	if labelEnd < 0 {
		return inlineEnd{}, false
	}
	if target, found := strings.CutPrefix(source[labelEnd:], "("); found {
		if closing := inlineLinkClosingSuffix(target); closing != "" {
			return inlineEndAt("![" + source[:len(source)-len(closing)+1]), true
		}
	}
	if end, found := imageReferenceEnd(source, labelEnd, references); found {
		return inlineEndAt("![" + source[:end]), true
	}
	return inlineEnd{}, false
}

func imageReferenceEnd(source string, labelEnd int, references map[string]struct{}) (int, bool) {
	if len(references) == 0 {
		return 0, false
	}
	label := source[:labelEnd-1]
	end := labelEnd
	if ref := markdownImageReference.FindStringSubmatch(source[labelEnd:]); len(ref) > 0 {
		end += len(ref[0])
		if ref[1] != "" {
			label = ref[1]
		}
	}
	_, found := references[normalizeReferenceLabel(label)]
	return end, found
}

func imageLabelEnd(source string) int {
	depth := 1
	for i := 0; i < len(source); {
		switch source[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		case '\\':
			i = len(source) - len(afterMarkdownEscape(source[i+1:]))
			continue
		case '`':
			i += closingCodeSpan(source[i:], nil).column
			continue
		case '<':
			i += imageLabelMarkupLength(source[i:])
			continue
		}
		i++
	}
	return -1
}

func imageLabelMarkupLength(source string) int {
	if rest, found := strings.CutPrefix(source, "<!--"); found {
		if end := shortInlineCommentEnd(rest); end > 0 {
			return len("<!--") + end
		}
		if end := markdownInlineCommentEnd(rest); end > 0 {
			return len("<!--") + end
		}
	}
	if link := markdownAutolink.FindString(source); link != "" {
		return len(link)
	}
	if tag := markdownHTMLTag.FindString(source); tag != "" {
		return len(tag)
	}
	return 1
}
