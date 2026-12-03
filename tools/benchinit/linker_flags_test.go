package main

import (
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

func reviewedCaption() movePlan {
	old := benchinit.Symbol{Package: "example.org/reviewed/report", Name: "Caption"}
	moved := benchinit.Symbol{Package: "example.org/reviewed/labels", Name: "Caption"}
	return movePlan{
		Initializers: []benchinit.Pair{{Before: old, After: moved}},
		BaseAliases:  []alias{{Alias: benchinit.Symbol{Package: old.Package, Name: "Heading"}, Target: old}},
		HeadAliases:  []alias{{Alias: benchinit.Symbol{Package: old.Package, Name: "Title"}, Target: moved}},
	}
}

func TestReviewedLinkerAssignments(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"no flags", "", ""},
		{"normal report metadata", "-X github.com/ben-ranford/lopper/internal/version.buildChannel=dev", ""},
		{"qualified unrelated metadata", `all=-w --X "example.org/reviewed/report.Channel=standard build"`, ""},
		{"unrelated empty value", "-X=example.org/reviewed/report.Channel=", ""},
		{"external quoted option", `-extldflags "-X external.link=metadata"`, ""},
		{"old name", "-X example.org/reviewed/report.Caption=Weekly", "reviewed initializer example.org/reviewed/report.Caption"},
		{"moved name", "-X=example.org/reviewed/labels.Caption=Weekly", "reviewed initializer example.org/reviewed/labels.Caption"},
		{"whole flag quoted", `-s '-X=example.org/reviewed/labels.Caption=Weekly report'`, "reviewed initializer example.org/reviewed/labels.Caption"},
		{"qualified base alias", "example.org/reviewed/...=-w\t--X=example.org/reviewed/report.Heading=Weekly", "reviewed initializer example.org/reviewed/report.Heading"},
		{"qualified head alias", "all=-X 'example.org/reviewed/report.Title=Weekly report'", "reviewed initializer example.org/reviewed/report.Title"},
		{"missing package pattern", "=\t-s", "invalid Go linker package pattern"},
		{"unclosed input quote", `-X 'example.org/reviewed/report.Caption=Weekly`, "unclosed Go linker flag quote"},
		{"missing string assignment", "-X", "linker -X requires importpath.name=value"},
		{"no variable name", "-X example.org/reviewed/report.=Weekly", "linker -X requires importpath.name=value"},
		{"flag terminator", "-w --", ""},
		{"double dash as build identity", "-buildid -- -X example.org/reviewed/labels.Caption=Weekly", "reviewed initializer example.org/reviewed/labels.Caption"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyLinkerAssignments(tc.raw, reviewedCaption())
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unrelated or empty linker flags rejected: %v", err)
				}
				return
			}
			wantEvidenceError(t, err, tc.want)
		})
	}
}

func TestMoveProofRequiresLinkerAssignmentsDisjointFromReviewedInitializers(t *testing.T) {
	inventory := initInventory{LinkerFlags: "-X example.org/reviewed/labels.Caption=Weekly"}
	base := &compilerSide{input: sideInput{revision: strings.Repeat("a", 40)}, inventory: inventory}
	head := &compilerSide{input: sideInput{revision: strings.Repeat("b", 40)}, inventory: inventory}
	proof, err := proveMoveContext(t.Context(), reviewedCaption(), "reviewed", base, head)
	wantEvidenceError(t, err, "linker -X targets reviewed initializer example.org/reviewed/labels.Caption")
	if proof.Schema != "" {
		t.Fatal("an incompatible linker setting yielded a move proof")
	}
}
