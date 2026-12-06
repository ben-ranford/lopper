package dart

import (
	"strings"
	"testing"
)

func TestStripBlockCommentLineBranches(t *testing.T) {
	if line, depth := stripDartCommentLine("import 'package:http/http.dart';", 0, &dartQuote{}); line != "import 'package:http/http.dart';" || depth != 0 {
		t.Fatalf("expected non-comment line to pass through, got stripped=%q depth=%d", line, depth)
	}

	if commentedLine, depth := stripDartCommentLine("// block comment opener /* ignored", 0, &dartQuote{}); strings.TrimSpace(commentedLine) != "" || len(commentedLine) != len("// block comment opener /* ignored") || depth != 0 {
		t.Fatalf("expected line comment opener to stop block-comment scanning, got stripped=%q depth=%d", commentedLine, depth)
	}

	if blockCommentLine, depth := stripDartCommentLine("  // still inside block comment", 1, &dartQuote{}); depth != 1 || len(blockCommentLine) != len("  // still inside block comment") || strings.TrimSpace(blockCommentLine) != "" {
		t.Fatalf("expected line comment inside block comment to stay stripped, got stripped=%q depth=%d", blockCommentLine, depth)
	}

	if nestedBlockCommentLine, depth := stripDartCommentLine("/* outer /* inner */ tail */", 0, &dartQuote{}); depth != 0 || len(nestedBlockCommentLine) != len("/* outer /* inner */ tail */") || strings.TrimSpace(nestedBlockCommentLine) != "" {
		t.Fatalf("expected nested block comment to balance on one line, got stripped=%q depth=%d", nestedBlockCommentLine, depth)
	}
}
