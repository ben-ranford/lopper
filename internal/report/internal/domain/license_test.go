package domain

import (
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/report/model"
)

const reportTestGPL30OnlyLower = "GPL-3.0-only"

func TestNormalizeDependencyLicenses(t *testing.T) {
	deps := []model.DependencyReport{
		{Name: "a"},
		{Name: "b", License: &model.DependencyLicense{SPDX: "MIT", Source: "package.json"}},
	}
	NormalizeDependencyLicenses(deps)
	if deps[0].License == nil || !deps[0].License.Unknown || deps[0].License.Source != "unknown" {
		t.Fatalf("expected unknown placeholder license, got %#v", deps[0].License)
	}
	if deps[1].License == nil || deps[1].License.SPDX != "MIT" {
		t.Fatalf("expected existing license to remain unchanged, got %#v", deps[1].License)
	}
}

func TestApplyLicensePolicyAndCountDenied(t *testing.T) {
	deps := []model.DependencyReport{
		{Name: "a", License: &model.DependencyLicense{SPDX: "MIT OR Apache-2.0"}},
		{Name: "b", License: &model.DependencyLicense{SPDX: reportTestGPL30OnlyLower}},
		{Name: "c", License: &model.DependencyLicense{SPDX: "AGPL-3.0-only WITH GCC-exception-3.1"}},
	}

	ApplyLicensePolicy(deps, []string{reportTestGPL30OnlyLower, "agpl-3.0-only"})
	if deps[0].License.Denied {
		t.Fatalf("did not expect MIT/Apache to be denied")
	}
	if !deps[1].License.Denied || !deps[2].License.Denied {
		t.Fatalf("expected denied licenses to be flagged: %#v", deps)
	}
	if got := CountDeniedLicenses(deps); got != 2 {
		t.Fatalf("expected denied count 2, got %d", got)
	}
}

func TestApplyLicensePolicyPreservesDeniedWhenNoDenyList(t *testing.T) {
	deps := []model.DependencyReport{
		{Name: "x", License: &model.DependencyLicense{SPDX: reportTestGPL30OnlyLower, Denied: true}},
		{Name: "y", License: &model.DependencyLicense{SPDX: "MIT", Denied: false}},
		{Name: "z", License: nil},
	}
	ApplyLicensePolicy(deps, nil)
	if !deps[0].License.Denied {
		t.Fatalf("expected upstream denied flag to remain set when denylist is empty")
	}
	if deps[1].License.Denied {
		t.Fatalf("expected non-denied licenses to remain unchanged")
	}
	if deps[2].License != nil {
		t.Fatalf("expected nil license to remain untouched")
	}
}

func TestNormalizeSPDXIDAndSortedDenyList(t *testing.T) {
	values := SortedDenyList([]string{" gpl-3.0-only ", "agpl-3.0-only", "GPL-3.0-only", "##"})
	if strings.Join(values, ",") != "AGPL-3.0-ONLY,GPL-3.0-ONLY" {
		t.Fatalf("unexpected sorted deny list: %#v", values)
	}
}

func TestSPDXExpressionContainsDeniedTokens(t *testing.T) {
	deny := map[string]struct{}{
		"GPL-2.0-ONLY": {},
	}
	if !spdxExpressionContainsDenied("(MIT OR GPL-2.0-only)", deny) {
		t.Fatalf("expected denied token match in expression")
	}
	if spdxExpressionContainsDenied("MIT OR Apache-2.0", deny) {
		t.Fatalf("did not expect denied token match")
	}
	if spdxExpressionContainsDenied("", nil) {
		t.Fatalf("did not expect denied match for empty expression/denylist")
	}
}

func TestLicenseAdditionalBranches(t *testing.T) {
	deps := []model.DependencyReport{
		{Name: "nil-license"},
		{Name: "set", License: &model.DependencyLicense{Denied: true}},
	}
	ApplyLicensePolicy(deps, nil)
	if !deps[1].License.Denied {
		t.Fatalf("expected deny flag to remain set when deny list is empty")
	}

	if got := SortedDenyList([]string{"###"}); len(got) != 0 {
		t.Fatalf("expected invalid deny list to normalize to nil, got %#v", got)
	}

	deny := map[string]struct{}{"GPL-2.0-ONLY": {}}
	if !spdxExpressionContainsDenied("MIT / GPL-2.0-only", deny) {
		t.Fatalf("expected denied token match after delimiter flush")
	}

	ApplyLicensePolicy(deps, []string{reportTestGPL30OnlyLower})
	if deps[0].License != nil {
		t.Fatalf("expected nil license to remain untouched when deny list is set")
	}
}

func TestNormalizeSPDXIDContract(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"", ""},
		{" \t\n!_()", ""},
		{" gPl-2.0+ ", "GPL-2.0+"},
		{"Apache-2.0", "APACHE-2.0"},
		{"aZ09-.+", "AZ09-.+"},
		{"mïtéKİß", "MT"},
		{"MIT OR Apache-2.0", "MITORAPACHE-2.0"},
		{"mit\xff", "MIT"},
	}
	for _, test := range cases {
		t.Run(test.input, func(t *testing.T) {
			if got := NormalizeSPDXID(test.input); got != test.want {
				t.Fatalf("NormalizeSPDXID(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}
