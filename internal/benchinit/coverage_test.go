package benchinit

import (
	"errors"
	"go/importer"
	"strings"
	"testing"
)

func TestVerifyCompleteChangedInitializerCoverage(t *testing.T) {
	pkg := checked(t, "fixture", "package fixture\nvar first=1; var second=2", importer.Default())
	first, second := Symbol{"fixture", "first"}, Symbol{"fixture", "second"}
	tests := []struct {
		name string
		locs []Symbol
		want string
	}{
		{"complete", []Symbol{first, second}, ""},
		{"incomplete", []Symbol{first}, "uncovered symbols: [fixture.second]"},
		{"duplicate", []Symbol{first, first, second}, "duplicate or unexpected initializer"},
		{"extra", []Symbol{first, second, {"fixture", "third"}}, "duplicate or unexpected initializer"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := VerifyCoverage([]*Package{pkg}, test.locs)
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("wanted %q, got %v", test.want, err)
			}
		})
	}
}

func TestVerifyCoverageRejectsUnsupportedPackageInitialization(t *testing.T) {
	for _, test := range []struct{ src, want string }{
		{"var _ = 1", "blank or multi-target"},
		{"func f()(int,int){ return 1,2 }; var x,y=f()", "blank or multi-target"},
		{"var value string", "implicit zero initialization"},
		{"func init(){}", "explicit init functions"},
	} {
		pkg := checked(t, "fixture", "package fixture\n"+test.src, importer.Default())
		err := VerifyCoverage([]*Package{pkg}, nil)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("wanted %q for %q, got %v", test.want, test.src, err)
		}
		if errors.Is(err, ErrHarnessChanged) {
			t.Fatalf("unsupported initialization %q was classified as a verified change: %v", test.src, err)
		}
	}
}
