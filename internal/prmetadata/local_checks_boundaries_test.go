package prmetadata

import "testing"

func TestRawHTMLTagBoundaries(t *testing.T) {
	for _, tc := range []struct {
		line string
		next []string
		want inlineEnd
		ok   bool
	}{
		{"<div", []string{"@event 123:value=active", ">Content"}, inlineEnd{line: 2, column: 1}, true},
		{"<section data-name=", []string{" \"value > more\">body"}, inlineEnd{line: 1, column: 16}, true},
		{"<div name=unquoted=token", []string{"other >tail"}, inlineEnd{line: 1, column: 7}, true},
		{"<div title='unfinished", nil, inlineEnd{column: len("<div title='unfinished")}, false},
		{"2 < 3", nil, inlineEnd{}, false},
	} {
		got, ok := closingRawTag(tc.line, tc.next, true)
		if got != tc.want || ok != tc.ok {
			t.Errorf("closingRawTag(%q, %q) = (%+v, %t), want (%+v, %t)", tc.line, tc.next, got, ok, tc.want, tc.ok)
		}
	}
}

func TestImageLabelWithNestedLink(t *testing.T) {
	for _, label := range []string{
		"See [diagram](/diagram/]) here",
		"See [diagram](/diagram/[ \"caption ]\") here",
		"See ![diagram [details](/path/])](url/]) here",
		"An ordinary [label] followed by a broken (link",
	} {
		if got := imageLabelEnd(label+"](image.png)", nil); got != len(label)+1 {
			t.Errorf("imageLabelEnd(%q) = %d, want %d", label, got, len(label)+1)
		}
	}
}

func TestSpecialHTMLInImageDescription(t *testing.T) {
	for _, node := range []string{"<?catalog ] ?>", "<![CDATA[item ] text]]>", "<!NOTE item ]>", "<?catalog\n] ?>", "<!NOTE\nitem ]>"} {
		label := "Diagram " + node + " overview"
		if got := imageLabelEnd(label+"](diagram.png)", nil); got != len(label)+1 {
			t.Errorf("image containing %q closed at %d, want %d", node, got, len(label)+1)
		}
	}
	if got := imageLabelMarkupLength("<![CDATA[item ]]]>"); got != 1 {
		t.Errorf("incomplete CDATA consumed %d bytes, want 1", got)
	}
	const incomplete = "Diagram <?catalog ]"
	if got := imageLabelEnd(incomplete+" overview](diagram.png)", nil); got != len(incomplete) {
		t.Errorf("unfinished instruction closed at %d, want %d", got, len(incomplete))
	}
}

func TestNestedLinkDeactivatesOuterLinkInImage(t *testing.T) {
	const label = "chart [outer [inner](/p)](/example/]"
	if got := imageLabelEnd(label+") text](image.png)", nil); got != len(label) {
		t.Errorf("image label closed at %d, want %d", got, len(label))
	}
}

func TestReferenceLabelFold(t *testing.T) {
	for _, pair := range [][2]string{
		{"Straße", "STRASSE"},
		{"x  ﬃ", "X\tFfi"},
		{"İ", "i\u0307"},
		{"ς", "Σ"},
		{"K", "k"},
	} {
		if normalizeReferenceLabel(pair[0]) != normalizeReferenceLabel(pair[1]) {
			t.Errorf("expected equivalent labels %q and %q", pair[0], pair[1])
		}
	}
	if normalizeReferenceLabel("ı") == normalizeReferenceLabel("I") {
		t.Error("default case folding must preserve dotless i")
	}
}
