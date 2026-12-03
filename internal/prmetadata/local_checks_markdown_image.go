package prmetadata

import (
	"strings"
)

// An inline image description is rendered as alt text, unlike a link label.
// Leave unmatched image delimiters as ordinary prose.
func markdownImageEnd(line string, following []string, references map[string]struct{}) (inlineEnd, bool) {
	source := markdownParagraphSource(line[2:], following)
	labelEnd := imageLabelEnd(source, references)
	if labelEnd < 0 {
		return inlineEnd{}, false
	}
	if end, found := imageLinkTargetEnd(source, labelEnd, references); found {
		return inlineEndAt("![" + source[:end]), true
	}
	return inlineEnd{}, false
}

func imageLinkTargetEnd(source string, labelEnd int, references map[string]struct{}) (int, bool) {
	if target, found := strings.CutPrefix(source[labelEnd:], "("); found {
		if closing := inlineLinkClosingSuffix(target); closing != "" {
			return len(source) - len(closing) + 1, true
		}
	}
	return imageReferenceEnd(source, labelEnd, references)
}

func imageReferenceEnd(source string, labelEnd int, references map[string]struct{}) (int, bool) {
	if len(references) == 0 {
		return 0, false
	}
	label := source[:labelEnd-1]
	end := labelEnd
	if ref := markdownReferenceUse.FindStringSubmatch(source[labelEnd:]); len(ref) > 0 {
		end += len(ref[0])
		if ref[1] != "" {
			label = ref[1]
		}
	}
	return end, referenceLabelResolves(label, references)
}

type imageLabelBracket struct {
	start int
	image bool
}

type imageLabelStack struct {
	open     []imageLabelBracket
	inactive int
}

func (s *imageLabelStack) afterClose(source string, closeIndex int, references map[string]struct{}) int {
	bracket := s.open[len(s.open)-1]
	active := len(s.open) > s.inactive || bracket.image
	s.open = s.open[:len(s.open)-1]
	s.inactive = min(s.inactive, len(s.open))
	if !active {
		return closeIndex + 1
	}
	end, found := imageLinkTargetEnd(source[bracket.start:], closeIndex+1-bracket.start, references)
	if !found {
		return closeIndex + 1
	}
	// A link deactivates older link openers, but images can still enclose links.
	if !bracket.image {
		s.inactive = len(s.open)
	}
	return bracket.start + end
}

func imageLabelEnd(source string, references map[string]struct{}) int {
	var stack imageLabelStack
	for i := 0; i < len(source); {
		switch source[i] {
		case '!':
			if strings.HasPrefix(source[i:], "![") {
				i++
				stack.open = append(stack.open, imageLabelBracket{start: i + 1, image: true})
			}
		case '[':
			stack.open = append(stack.open, imageLabelBracket{start: i + 1})
		case ']':
			if len(stack.open) == 0 {
				return i + 1
			}
			i = stack.afterClose(source, i, references)
			continue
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
	if node := markdownInlineSpecialHTML.FindString(source); node != "" {
		return len(node)
	}
	if link := markdownAutolink.FindString(source); link != "" {
		return len(link)
	}
	if tag := markdownHTMLTag.FindString(source); tag != "" {
		return len(tag)
	}
	return 1
}
