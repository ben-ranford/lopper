package prmetadata

import (
	"slices"
	"strings"
	"testing"
)

func TestRawHTMLCaptionVisibility(t *testing.T) {
	for _, test := range []struct {
		name   string
		source string
		want   []string
	}{
		{"unfinished tag", "Lead\n\n<div\nCaption alpha", nil},
		{"unfinished quoted tag", "Lead\n\n<div title=\"caption\nCaption alpha", nil},
		{"blank ends raw block", "<div\nCaption before blank\n\nCaption after blank", []string{"Caption after blank"}},
		{"blank ends tag before blockquote", "<div\nCaption before blank\n\nCaption after blank\n\n> Last paragraph.", []string{"Caption after blank"}},
		{"blank ends tag before later tag", "<div\nCaption before blank\n\nCaption after blank\n\n<div>End</div>", []string{"Caption after blank"}},
		{"quoted attribute continues past blank", "<div title=\"alpha\nCaption before blank\n\nCaption after blank\n\n<p>Next</p>", nil},
		{"unfinished pre tag", "Lead\n\n<pre\nCaption gamma", nil},
		{"unfinished tag in raw comment block", "Lead\n\n<!-- note --!>\n<div\nCaption gamma", nil},
		{"unfinished inline tag", "Lead <span\nCaption after angle", []string{"Caption after angle"}},
		{"complete multiline tag", "<div\n class=\"decorative\">\nCaption after tag\n</div>", []string{"Caption after tag"}},
		{"abrupt comment close", "<!-- note --!>\n**Caption after comment**\n-->", []string{"**Caption after comment**"}},
		{"short comment close", "<!-->\nCaption after comment\n-->", []string{"Caption after comment"}},
		{"second comment stays open", "<!-- note --!><!-- second\nCaption held in second comment\n-->", nil},
		{"ordinary comment hides text", "<!-- note\nCaption alpha\n-->", nil},
		{"ordinary comment closes", "<!-- note -->\nCaption alpha", []string{"Caption alpha"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			lines := strings.Split(test.source, "\n")
			var block markdownBlock
			var captions []string
			for i, line := range lines {
				block.sourceLine = i
				if !block.skip(line, lines[i+1:]) && strings.Contains(line, "Caption ") {
					captions = append(captions, line)
				}
			}
			if !slices.Equal(captions, test.want) {
				t.Errorf("visible captions = %q, want %q", captions, test.want)
			}
		})
	}
}
