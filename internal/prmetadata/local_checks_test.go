package prmetadata

import (
	"strings"
	"testing"
)

func TestValidateLocalChecks(t *testing.T) {
	const head = "00000000000000000000000000000000000000ab"
	const declaration = "Local-Checks: make ci @ " + head
	const stale = "Local-Checks: make ci @ 00000000000000000000000000000000000000cd"
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "exact", body: "## Validation\n\n" + declaration + "\n"},
		{name: "CRLF", body: declaration + "\r\n"},
		{name: "missing", body: "Tests pass", want: "exactly one"},
		{name: "duplicate", body: declaration + "\n" + stale, want: "exactly one"},
		{name: "malformed", body: "Local-Checks: go test @ " + head, want: "invalid Local-Checks"},
		{name: "uppercase", body: "Local-Checks: make ci @ " + strings.ToUpper(head), want: "invalid Local-Checks"},
		{name: "stale", body: stale, want: "declaration is stale"},
		{name: "quoted", body: "> " + declaration, want: "exactly one"},
		{name: "unclosed raw comment in blockquote hides later lines", body: "> <!--\n> note\n>\n" + declaration, want: "exactly one"},
		{name: "closed raw comment in blockquote keeps later lines visible", body: "> <!--\n> note\n> -->\n\n" + declaration},
		{name: "comment in nested quote stays hidden", body: "> > <!--\n> > note\n>\n" + declaration, want: "exactly one"},
		{name: "quoted literal fence does not open a comment", body: "> ~~~\n> <!--\n> ~~~\n\n" + declaration},
		{name: "raw list comment within a quote can end outside it", body: "> - <!--\n>   note\n\nOutside <!-- end -->\n\n" + declaration},
		{name: "raw quoted comment within a list hides later lines", body: "- > <!--\n  > note\n\n" + declaration, want: "exactly one"},
		{name: "unmarked line continues ordinary quote prose", body: "> Example\n" + declaration},
		{name: "inline quote comment spans an unmarked continuation", body: "> Example <!-- note\n> detail\n" + declaration + "\n> end -->", want: "exactly one"},
		{name: "blank line ends an inline quote comment candidate", body: "> Example <!-- note\n> detail\n" + declaration + "\n\n> end -->"},
		{name: "inline code in a quote spans an unmarked continuation", body: "> Example `note\n> detail\n" + declaration + "\n> end `", want: "exactly one"},
		{name: "inline link metadata in a quote spans an unmarked continuation", body: "> [example](/docs \"\n> note\n" + declaration + "\n> end \")", want: "exactly one"},
		{name: "line outside a quoted fence stays visible", body: "> Example\n> ```\n> note\n" + declaration},
		{name: "indented", body: "    " + declaration, want: "exactly one"},
		{name: "indented example ends before declaration", body: "Example:\n\n    <!--\n" + declaration + "\n-->"},
		{name: "tab-indented example ends before declaration", body: "Example:\n\n\t<!--\n" + declaration + "\n-->"},
		{name: "hanging indent continues a paragraph", body: "Example:\n    <!-- note\n" + declaration + "\n-->", want: "exactly one"},
		{name: "raw pre block contains literal fence", body: "<pre>\n```\n</pre>\n\n" + declaration},
		{name: "list raw pre block contains literal fence", body: "- <pre>\n  ```\n  </pre>\n\n" + declaration},
		{name: "ordered list raw HTML contains literal fence", body: "2) <div>\n   ~~~\n   </div>\n\n" + declaration},
		{name: "list HTML instruction ends with outdent", body: "- <?example\n  ~~~\n\n" + declaration},
		{name: "list pre text ends with outdent", body: "- <pre>\n  ```\n\n" + declaration},
		{name: "list HTML comment hides text past outdent", body: "- <!--\n  note\n\n" + declaration + "\n\n-->", want: "exactly one"},
		{name: "multiline attributes in list HTML keep source offsets", body: "- <pre title=\"\n  note\">\n  ```\n  </pre>\n\n" + declaration},
		{name: "ordinary raw HTML block contains literal fence", body: "<div>\n```\n</div>\n\n" + declaration},
		{name: "HTML instruction hides declaration", body: "<?example\n" + declaration + "\n?>", want: "exactly one"},
		{name: "HTML declaration hides line", body: "<!DOCTYPE\n" + declaration + "\n>", want: "exactly one"},
		{name: "CDATA hides declaration", body: "<![CDATA[\n" + declaration + "\n]]>", want: "exactly one"},
		{name: "line follows HTML instruction", body: "<?example\ntext\n?>\n" + declaration},
		{name: "HTML instruction ends on a new comment", body: "<?example\n?> <!-- note\n" + declaration + "\n-->", want: "exactly one"},
		{name: "lowercase declaration remains visible prose", body: "<!doctype\n" + declaration + "\n>"},
		{name: "inline HTML instruction hides declaration", body: "Example <?example\n" + declaration + "\n?>", want: "exactly one"},
		{name: "unclosed inline instruction remains prose", body: "Example <?example\n" + declaration},
		{name: "complete inline instruction stays hidden", body: "Example <?example?>\n" + declaration},
		{name: "blank line ends inline instruction lookahead", body: "Example <?example\n\n" + declaration + "\n\n?>"},
		{name: "instruction inside raw HTML hides declaration", body: "<div>\n<?example\n" + declaration + "\n?>\n</div>", want: "exactly one"},
		{name: "standalone HTML tag begins a raw block", body: "<span>\n~~~\n</span>\n\n" + declaration},
		{name: "raw HTML permits a visible declaration", body: "<div>\n" + declaration + "\n</div>"},
		{name: "raw pre inside another HTML element", body: "<div>\n<pre>\n" + stale + "\n</pre>\n</div>\n\n" + declaration},
		{name: "less-than sign inside raw HTML remains text", body: "<div>\n1 < 2\n" + declaration + "\n</div>"},
		{name: "actual comment inside ordinary raw HTML hides declaration", body: "<div>\n<!--\n" + declaration + "\n-->\n</div>", want: "exactly one"},
		{name: "unclosed HTML comment inside pre hides declaration", body: "<PRE class=\"example\">\n<!--\n</PRE>\n\n" + declaration, want: "exactly one"},
		{name: "mismatched raw delimiter keeps rendered pre open", body: "<pre>\n</script>\n\n" + declaration + "\n\n</pre>", want: "exactly one"},
		{name: "pre closing tag inside a comment stays text", body: "<pre>\n<!-- </pre> -->\n" + declaration + "\n</pre>", want: "exactly one"},
		{name: "pre closing tag inside an attribute stays text", body: "<pre title=\"</pre>\">\n" + declaration + "\n</pre>", want: "exactly one"},
		{name: "fenced closing tag leaves rendered pre open", body: "<pre>\n</script>\n\n~~~\n</pre>\n~~~\n\n" + declaration, want: "exactly one"},
		{name: "real inline closing tag ends rendered pre", body: "<pre>\n</script>\n\nOutput </pre>\n\n" + declaration},
		{name: "closing pre with whitespace ends the rendered element", body: "<pre>\n</pre >\n" + declaration},
		{name: "closing tag after the end of a comment ends rendered pre", body: "<pre>\n<!-- note\n--> </pre>\n\n" + declaration},
		{name: "mismatched delimiter inside a list pre closes at item end", body: "- <pre>\n  </style>\n\n" + declaration},
		{name: "closed HTML comment inside pre", body: "<pre>\n<!-- note -->\n</pre>\n\n" + declaration},
		{name: "raw pre block hides declaration", body: "<pre>\n" + declaration + "\n</pre>", want: "exactly one"},
		{name: "multiline HTML attribute is not declaration text", body: "<div title=\"\n" + declaration + "\n\">Example</div>", want: "exactly one"},
		{name: "single-quoted multiline HTML attribute", body: "Example <span title='\n" + declaration + "\n'>label</span>", want: "exactly one"},
		{name: "multiline HTML can contain greater-than signs inside its attribute", body: "Example <span title='text > value\n" + declaration + "\n'>label</span>", want: "exactly one"},
		{name: "inline HTML attributes can put the assignment on a new line", body: "Example <span title=\n\"\n" + declaration + "\n\">label</span>", want: "exactly one"},
		{name: "incomplete inline tags leave a declaration visible", body: "Example <span title=\"\n<span title=\"\n<span title=\"\n" + declaration},
		{name: "quoted inline attribute spans an unmarked line", body: "> Example <span title=\"\n> note\n" + declaration + "\n> \">label</span>", want: "exactly one"},
		{name: "mixed punctuation stays in multiline HTML attribute", body: "Example <span title=\"\n-_*\n" + declaration + "\n\">label</span>", want: "exactly one"},
		{name: "empty ordered marker stays in an inline HTML attribute", body: "Example <span title=\"\n1.\n" + declaration + "\n\">label</span>", want: "exactly one"},
		{name: "empty ordered marker with a tab stays in an inline HTML attribute", body: "Example <span title=\"\n1)\t\n" + declaration + "\n\">label</span>", want: "exactly one"},
		{name: "empty bullet marker with whitespace stays in an inline HTML attribute", body: "Example <span title=\"\n+ \t\n" + declaration + "\n\">label</span>", want: "exactly one"},
		{name: "empty asterisk marker stays in an inline HTML attribute", body: "Example <span title=\"\n*\n" + declaration + "\n\">label</span>", want: "exactly one"},
		{name: "empty marker inside a quote stays in an inline HTML attribute", body: "> Example <span title=\"\n> +\n" + declaration + "\n> \">label</span>", want: "exactly one"},
		{name: "empty marker outside a quote ends the current container", body: "> Example <span title=\"\n+\n" + declaration + "\n> \">label</span>"},
		{name: "empty marker inside a list stays in an inline HTML attribute", body: "1. Example <span title=\"\n   2.\n" + declaration + "\n   \">label</span>", want: "exactly one"},
		{name: "empty sibling item ends the current list paragraph", body: "1. Example <span title=\"\n2.\n" + declaration + "\n   \">label</span>"},
		{name: "setext underline ends an inline HTML attribute candidate", body: "Example <span title=\"\n- \t\n" + declaration + "\n\">label</span>"},
		{name: "a nonempty list item interrupts an inline HTML attribute candidate", body: "Example <span title=\"\n+ item\n" + declaration + "\n\">label</span>"},
		{name: "real thematic break ends an inline HTML attribute candidate", body: "Example <span title=\"\n_\t_ _\n" + declaration + "\n\">label</span>"},
		{name: "mixed punctuation stays in quoted inline code", body: "> Example `start\n> _-*\n" + declaration + "\n> end `", want: "exactly one"},
		{name: "blank line ends inline HTML tag search", body: "Example <span title=\"\n\n" + declaration + "\n\n\">label</span>"},
		{name: "bare inline HTML element is also limited to a paragraph", body: "<span title=\"\n\n" + declaration + "\n\n\">label</span>"},
		{name: "raw HTML block attribute can span a blank line", body: "<div title=\"\n\n" + declaration + "\n\n\">label</div>", want: "exactly one"},
		{name: "declaration follows a multiline HTML tag", body: "<div title=\"it contains > and\n<!-- markers\">Example</div>\n\n" + declaration},
		{name: "quoted delimiters in raw pre opening tag", body: "<pre title=\"it contains > and\n<!-- markers\">\n```\n</pre>\n\n" + declaration},
		{name: "quoted reference title with lazy content", body: "> [ref]: /url \"\n" + declaration + "\n> \"", want: "exactly one"},
		{name: "nested quote and list reference title", body: "> - [ref]: /url \"\n" + declaration + "\n>   \"", want: "exactly one"},
		{name: "list reference title with lazy content", body: "- [ref]: /url \"\n" + declaration + "\n  \"", want: "exactly one"},
		{name: "quote reference stops at blank line", body: "> [ref]: /url \"\n\n" + declaration + "\n> \""},
		{name: "incomplete quote reference title", body: "> [ref]: /url \"\n" + declaration + "\n> \" trailing"},
		{name: "new quote paragraph after reference title", body: "> [ref]: /url \"\ninside\n> \"\n\n" + declaration + ""},
		{name: "list item interrupts reference title", body: "> [ref]: /url \"\n- new list\n" + declaration + "\n> \""},
		{name: "link reference title hides declaration", body: "[example]: https://example.com \"\n" + declaration + "\n\"", want: "exactly one"},
		{name: "inline link title hides declaration", body: "See [example](https://example.com \"\n" + declaration + "\n\")", want: "exactly one"},
		{name: "inline link has balanced destination", body: "See [example](https://example.com/(docs) '\n" + declaration + "\n')", want: "exactly one"},
		{name: "inline link label is visible", body: "See [example\n" + declaration + "\n](https://example.com)"},
		{name: "complete inline image description is not visible declaration text", body: "![example\n" + declaration + "\n](https://example.com/image.png)", want: "exactly one"},
		{name: "image label honors an escaped bracket", body: "![example \\] as prose\n" + declaration + "\n](/image.png)", want: "exactly one"},
		{name: "image label preserves a non-punctuation escape", body: "![example \\q\n" + declaration + "\n](/image.png)", want: "exactly one"},
		{name: "brackets in image label code remain literal", body: "![example `]`\n" + declaration + "\n](/image.png)", want: "exactly one"},
		{name: "inline comment short close keeps the next image bracket active", body: "![Example <!--> ]\n" + declaration + "\n --> tail](/image.png)"},
		{name: "brackets in an image label's HTML comment remain literal", body: "![example <!-- ] -->\n" + declaration + "\n](/image.png)", want: "exactly one"},
		{name: "brackets in an image label's HTML attribute remain literal", body: "![example <span title=\"]\">text</span>\n" + declaration + "\n](/image.png)", want: "exactly one"},
		{name: "literal less-than sign in image label", body: "![example 1 < 2\n" + declaration + "\n](/image.png)", want: "exactly one"},
		{name: "unclosed image label remains prose", body: "![example\n" + declaration},
		{name: "unfinished image description is ordinary text", body: "![example\n" + declaration + "\n](/image.png"},
		{name: "escaped image marker leaves a link label visible", body: "\\![example\n" + declaration + "\n](https://example.com/image.png)"},
		{name: "nested brackets do not end the inline image description", body: "![example [label]\n" + declaration + "\n](https://example.com/image.png)", want: "exactly one"},
		{name: "image can use a later reference definition", body: "![example\n" + declaration + "\n][sample]\n\n[SAMPLE]: https://example.com/image.png", want: "exactly one"},
		{name: "unresolved image reference is visible prose", body: "![example\n" + declaration + "\n][missing]\n\n[sample]: https://example.com/image.png"},
		{name: "collapsed image references use their description label", body: "![example\n" + declaration + "\n][]\n\n[example " + declaration + "]: https://example.com/image.png", want: "exactly one"},
		{name: "escaped text does not open an inline link", body: "See \\[example](https://example.com \"\n" + declaration + "\n\")"},
		{name: "blank line ends an inline link title", body: "See [example](https://example.com \"\n\n" + declaration + "\n\n\")"},
		{name: "multiline link reference label hides declaration", body: "[example\n" + declaration + "\n]: https://example.com", want: "exactly one"},
		{name: "link reference title may follow the destination", body: "[example]: <https://example.com>\n(\n" + declaration + "\n)", want: "exactly one"},
		{name: "link reference cannot interrupt prose", body: "Example\n[example]: https://example.com \"\n" + declaration + "\n\""},
		{name: "reference title cannot cross a blank line", body: "[example]: https://example.com \"\n\n" + declaration + "\n\n\""},
		{name: "trailing text invalidates a reference title", body: "[example]: https://example.com \"\n" + declaration + "\n\" visible"},
		{name: "unmatched parenthesis invalidates link destination", body: "[example]: /a(b\n" + declaration},
		{name: "trailing prose invalidates the entire definition", body: "[example]: /example prose\n" + declaration},
		{name: "escaped parenthesis in inline link destination", body: "See [example](/example\\(name \"\n" + declaration + "\n\")", want: "exactly one"},
		{name: "inline link title may follow an empty angle destination", body: "See [example](<> \"\n" + declaration + "\n\")", want: "exactly one"},
		{name: "link title without a destination remains prose", body: "See [example]( \"\n" + declaration + "\n\")"},
		{name: "fence after raw block still hides declaration", body: "<pre>\n```\n</pre>\n\n~~~\n" + declaration + "\n~~~", want: "exactly one"},
		{name: "commented", body: "<!--\n" + declaration + "\n-->", want: "exactly one"},
		{name: "after comment", body: "<!--\n" + stale + "\n-->\n" + declaration},
		{name: "after inline comment", body: "<!-- note -->\n" + declaration},
		{name: "open after inline comment", body: "<!-- first --> <!-- second\n" + declaration + "\n-->", want: "exactly one"},
		{name: "reopen multiline comment", body: "intro <!-- first\n--> text <!-- second\n" + stale + "\n-->\n\n" + declaration},
		{name: "plain closing text after raw block", body: "<!-- first --> <!-- second\nignored\n-->\n\n" + declaration, want: "exactly one"},
		{name: "new raw comment closes dangling block", body: "<!-- first --> <!-- second\n" + stale + "\n<!-- end -->\n\n" + declaration},
		{name: "inline HTML closes dangling block", body: "<!-- first --> <!-- second\n" + stale + "\ntext <!-- end -->\n\n" + declaration},
		{name: "fenced closing text stays hidden", body: "<!-- first --> <!-- second\n~~~\n<!-- end -->\n~~~\n" + declaration, want: "exactly one"},
		{name: "several closed comments", body: "<!-- first --> <!-- second -->\n" + declaration},
		{name: "comment markers inside fence", body: "~~~\n<!-- first --> <!-- second\n~~~\n" + declaration},
		{name: "inline code containing comment opener", body: "The parser handles `` text `<!-- markers.``\n\n" + declaration},
		{name: "long inline code span", body: "Examples include ```` ```<!-- ````\n\n" + declaration},
		{name: "triple tick span at start of line", body: "``` literal <!-- ```\n\n" + declaration},
		{name: "escaped comment opener", body: "Example: \\<!--\n\n" + declaration},
		{name: "unclosed prose marker is literal", body: "The chapter discusses the spelling <!-- in examples.\n\n" + declaration},
		{name: "inline comment short close does not hide the next line", body: "Example <!-->\n" + declaration + "\n-->"},
		{name: "inline comment short dash close does not hide the next line", body: "Example <!--->\n" + declaration + "\n-->"},
		{name: "inline comment empty standard close does not hide the next line", body: "Example <!---->\n" + declaration + "\n-->"},
		{name: "inline comment after a short tag still hides its content", body: "Example <!--> <!-- note\n" + declaration + "\n-->", want: "exactly one"},
		{name: "inline comment permits greater than after whitespace", body: "Example <!-- >\n" + declaration + "\n-->", want: "exactly one"},
		{name: "inline comment permits an arrow after a newline", body: "Example <!--\n-> details\n" + declaration + "\n-->", want: "exactly one"},
		{name: "inline comment permits internal repeated dashes", body: "Example <!-- note--details\n" + declaration + "\n-->", want: "exactly one"},
		{name: "inline comment does not recognize three dashes at the only closer", body: "Example <!-- note\n" + declaration + "\n--->"},
		{name: "inline comment recognizes a five dash closer", body: "Example <!-- note\n" + declaration + "\n----->", want: "exactly one"},
		{name: "inline comment rendered closure can occur before the Markdown closer", body: "Example <!-- note --->\n" + declaration + "\n-->"},
		{name: "inline comment rendered closure can include a bang", body: "Example <!-- note --!>\n" + declaration + "\n-->"},
		{name: "raw comment block keeps its existing closure rule", body: "<!-- note\n\n" + declaration + "\n--->", want: "exactly one"},
		{name: "inline comment cannot close after blank line", body: "Example: <!-- note\n\n" + declaration + "\n-->"},
		{name: "real comment block persists over blank line", body: "<!-- note\n\n" + declaration, want: "exactly one"},
		{name: "even backslashes leave opener active", body: "Example: \\\\<!--\n" + declaration + "\n-->", want: "exactly one"},
		{name: "escaped tick leaves comment active", body: "Example: \\`<!-- note `\n" + declaration + "\n-->", want: "exactly one"},
		{name: "escaped tick before active code span", body: "Example: \\``<!--`\n\n" + declaration},
		{name: "backslash inside inline code is literal", body: "Example: `<!--\\`\n\n" + declaration},
		{name: "unmatched inline opener leaves comment active", body: "Example: ``<!-- note `\n" + declaration + "\n-->", want: "exactly one"},
		{name: "comment opener in multiline inline code", body: "Example: ``start\ntext <!-- end``\n\n" + declaration},
		{name: "URI autolink", body: "Example <https://example.com/`start>\n" + declaration + "\nend `"},
		{name: "email autolink", body: "Example <a`start@example.com>\n" + declaration + "\nend `"},
		{name: "short URI scheme", body: "Example <a:`start>\n" + declaration + "\nend `", want: "exactly one"},
		{name: "long URI scheme", body: "Example <aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa:`start>\n" + declaration + "\nend `", want: "exactly one"},
		{name: "space within URI", body: "Example <https://example.com/a `start>\n" + declaration + "\nend `", want: "exactly one"},
		{name: "invalid domain label", body: "Example <a`start@-example.com>\n" + declaration + "\nend `", want: "exactly one"},
		{name: "content after URI", body: "Example <https://example.com/`url> `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "escaped angle bracket", body: "Example \\<ab:`start>\n" + declaration + "\nend `", want: "exactly one"},
		{name: "autolink bracket inside image description", body: "![alt <ab:test]x>\n" + declaration + "\nremaining](image.png)", want: "exactly one"},
		{name: "declaration inside multiline inline code", body: "Example: `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "ATX heading does not open multiline inline code", body: "## Example `start\n" + declaration + "\nend `"},
		{name: "ATX heading does not open a multiline inline comment", body: "### Example <!-- start\n" + declaration + "\nend -->"},
		{name: "indented ATX heading does not open a multiline HTML attribute", body: " ## Example <span title=\"start\n" + declaration + "\nend\">example</span>"},
		{name: "ATX heading inside a quote does not open multiline inline code", body: "> ## Example `start\n" + declaration + "\n> end `"},
		{name: "ATX heading inside a list does not open multiline inline code", body: "- ## Example `start\n" + declaration + "\n  end `"},
		{name: "seven hash marks allow multiline inline code", body: "####### Example `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "hash marks without a space allow multiline inline code", body: "##Example `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "completed inline code inside an ATX heading keeps the next declaration visible", body: "## Example `<!--`\n" + declaration},
		{name: "ATX heading inside a raw comment does not expose its text", body: "<!-- details\n## Example\n" + declaration + "\n-->", want: "exactly one"},
		{name: "GFM table header cannot span rows with inline code", body: "| Example `start |\n| --- |\n" + declaration + "\nend `"},
		{name: "GFM table can have a plain one column header", body: "Example `start\n| --- |\n" + declaration + "\nend `"},
		{name: "GFM table interrupts an earlier inline span", body: "Example `start\n| Heading |\n| --- |\n" + declaration + "\nend `"},
		{name: "GFM table body cannot span rows with inline code", body: "| Heading |\n| --- |\n| Example `start |\n" + declaration + "\nend `"},
		{name: "GFM table body cannot span rows with an inline comment", body: "| Heading |\n| --- |\n| Example <!--start |\n" + declaration + "\nend -->"},
		{name: "GFM table body cannot span rows with an HTML attribute", body: "| Heading |\n| --- |\n| Example <span title=\"start |\n" + declaration + "\nend\">"},
		{name: "GFM table cell closes a pre element in that cell", body: "| Heading |\n| --- |\n| Example <pre> |\n" + declaration + "\n| </pre> |"},
		{name: "GFM table ends at fenced code", body: "| Heading |\n| --- |\n```text\n" + declaration + "\n```", want: "exactly one"},
		{name: "GFM table header can contain escaped pipes in code", body: "| Example `value \\| start |\n| :---: |\n" + declaration + "\nend `"},
		{name: "GFM table with no closing pipe still renders its rows", body: "Example `start | other\n--- | ---\n" + declaration + "\nend `"},
		{name: "GFM table with missing delimiter column remains prose", body: "Example `start | Source\n| --- |\n" + declaration + "\nend `", want: "exactly one"},
		{name: "GFM table counts unescaped pipes in code", body: "| Example `value | start |\n| --- |\n" + declaration + "\nend `", want: "exactly one"},
		{name: "GFM table counts unescaped pipes in angle brackets", body: "| Example <a|b> `start |\n| --- |\n" + declaration + "\nend `", want: "exactly one"},
		{name: "GFM table preserves exact standalone declaration syntax", body: "| Heading |\n| --- |\n| " + declaration + " |", want: "exactly one"},
		{name: "GFM table ends when its quote ends", body: "> | Heading |\n> | --- |\n> | Example `start |\n" + declaration + "\n> end `"},
		{name: "GFM table does not start in fenced code", body: "```text\n| Heading |\n| --- |\n" + declaration + "\n```", want: "exactly one"},
		{name: "GFM table delimiter recognizes even backslashes before a pipe", body: "| Example `start \\\\| source |\n| --- |\n" + declaration + "\nend `", want: "exactly one"},
		{name: "GFM table with a left aligned bare delimiter starts without pipes", body: "Example `start\n:---\n" + declaration + "\nend `"},
		{name: "GFM table ends before standalone raw HTML", body: "| Heading |\n| --- |\n<span>\n<!-- comment\n" + declaration + "\n-->\n</span>", want: "exactly one"},
		{name: "GFM table ends at a blank line", body: "| Heading |\n| --- |\n\nExample `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "GFM table ends before an indented code block", body: "| Heading |\n| --- |\n    Example\n    " + declaration, want: "exactly one"},
		{name: "GFM table ends at a list beginning with two", body: "| Heading |\n| --- |\n2. Example `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "GFM table ends before an empty bullet item", body: "| Heading |\n| --- |\n+\nExample `start\n" + declaration + "\nend `", want: "exactly one"},
		{name: "blank line ends inline span search", body: "Example: `note\n\n" + declaration + "\nend `"},
		{name: "fence interrupts inline span search", body: "Example: `note\n~~~\n" + declaration + "\n~~~\nend `", want: "exactly one"},
		{name: "backticks on raw closing line stay literal", body: "<!-- first --> `<!--`\n" + declaration, want: "exactly one"},
		{name: "inline code does not close dangling raw comment", body: "<!-- first --> <!-- second\ntext `<!-- literal -->`\n\n" + declaration, want: "exactly one"},
		{name: "backtick fenced", body: "```sh\n" + declaration + "\n```", want: "exactly one"},
		{name: "tilde fenced", body: "~~~text\n" + declaration + "\n~~~", want: "exactly one"},
		{name: "after longer fence", body: "  ````\n```\n~~~~\n````text\n" + stale + "\n  `````\n" + declaration},
		{name: "after fence opening on a bullet", body: "- ```text\n  example\n  ```\n\n" + declaration},
		{name: "fence in an ordered item ends on outdent", body: "9) ~~~text\n   example\n" + declaration},
		{name: "tab continues list fence", body: "-\t~~~text\n\texample\n\t~~~\n" + declaration},
		{name: "nested list fence", body: "- 1. ~~~text\n     example\n     ~~~\n" + declaration},
		{name: "real fence follows list outdent", body: "- ~~~\n  example\n~~~\n" + declaration + "\n~~~", want: "exactly one"},
		{name: "opening list indent is significant", body: "-     ~~~\n    example\n    ~~~\n\n" + declaration},
		{name: "fence under previous list marker ends on outdent", body: "- Example\n\n  ~~~\n  code\n" + declaration},
		{name: "fence follows a list paragraph's lazy continuation", body: "- Example\nContinued prose\n\n  ~~~\n  code\n" + declaration},
		{name: "outdent returns to the parent list item", body: "- Example\n  - <pre>\n    ~~~\n  </pre>\n\n" + declaration},
		{name: "ordered list beginning at two does not interrupt prose", body: "Example\n2. notation\n" + declaration},
		{name: "continuation after an empty list marker", body: "-\n  ~~~\n  code\n" + declaration},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertLocalChecksResult(t, ValidateLocalChecks(tc.body, head), tc.want)
		})
	}
}

func TestValidateLocalChecksRejectsInvalidEventHead(t *testing.T) {
	assertLocalChecksResult(t, ValidateLocalChecks("", "short"), "full lowercase PR head SHA")
}

func assertLocalChecksResult(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("validation failed: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("validation error = %v, want %q", err, want)
	}
}

func TestValidateLocalChecksNestedReferenceLinks(t *testing.T) {
	const head = "00000000000000000000000000000000000000ab"
	const declaration = "Local-Checks: make ci @ " + head
	const outerDestination = "(/outer \"\n" + declaration + "\n\")"
	const inner = "\n\n[inner]: /inner"
	const multiword = "\n\n[some ref]: /inner"
	tests := []struct {
		name    string
		body    string
		visible bool
	}{
		{"late shortcut", "[outer [inner]]" + outerDestination + inner, true},
		{"early case-insensitive shortcut", "[inner]: /inner\n\n[outer [INNER]]" + outerDestination, true},
		{"collapsed reference", "[outer [inner][]]" + outerDestination + inner, true},
		{"explicit reference", "[outer [words][inner]]" + outerDestination + inner, true},
		{"explicit multiline reference", "[outer [words][some\n ref]]" + outerDestination + multiword, true},
		{"multiline shortcut", "[outer [some\n ref]]" + outerDestination + multiword, true},
		{"explicit reference with nested link text", "[outer [words [literal]][inner]]" + outerDestination + inner, true},
		{"undefined shortcut", "[outer [missing]]" + outerDestination + inner, false},
		{"undefined explicit does not use shortcut", "[outer [inner][missing]]" + outerDestination + inner, false},
		{"actual reference label remains visible", "[link\n" + declaration + "\n][inner]" + inner, true},
		{"reference image preserves enclosing link", "[outer ![image][inner]]" + outerDestination + inner, false},
		{"unrelated later link stays active", "[inner] [outer]" + outerDestination + inner, false},
		{"escaped inner brackets", `[outer \[inner\]]` + outerDestination + inner, false},
		{"all enclosing links become inactive", "[first [second [inner]]]" + outerDestination + inner, true},
		{"inline destination takes precedence", "[inner]" + outerDestination + inner, false},
		{"literal code bracket cannot close a candidate", "[outer [foo `]`]]" + outerDestination + "\n\n[foo `]: /inner", false},
		{"Unicode reference at GitHub byte limit", "[outer [" + strings.Repeat("😀", 250) + "]]" + outerDestination + "\n\n[" + strings.Repeat("😀", 250) + "]: /inner", true},
		{"Unicode reference above GitHub byte limit", "[outer [" + strings.Repeat("😀", 251) + "]]" + outerDestination + "\n\n[" + strings.Repeat("😀", 251) + "]: /inner", false},
		{"spaced reference at GitHub byte limit", "[outer [a" + strings.Repeat(" ", 998) + "b]]" + outerDestination + "\n\n[a b]: /inner", true},
		{"spaced reference above GitHub byte limit", "[outer [a" + strings.Repeat(" ", 999) + "b]]" + outerDestination + "\n\n[a b]: /inner", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateLocalChecks(test.body, head)
			if test.visible && err != nil {
				t.Fatalf("expected visible declaration, got %v", err)
			}
			if !test.visible && (err == nil || !strings.Contains(err.Error(), "exactly one")) {
				t.Fatalf("expected hidden declaration to fail validation, got %v", err)
			}
		})
	}
}
