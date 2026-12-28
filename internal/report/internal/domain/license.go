package domain

import (
	"sort"

	"github.com/ben-ranford/lopper/internal/report/model"
)

const (
	LicenseSourceUnknown = "unknown"
)

func NormalizeDependencyLicenses(dependencies []model.DependencyReport) {
	for i := range dependencies {
		if dependencies[i].License != nil {
			continue
		}
		dependencies[i].License = &model.DependencyLicense{
			Source:     LicenseSourceUnknown,
			Confidence: "low",
			Unknown:    true,
		}
	}
}

func ApplyLicensePolicy(dependencies []model.DependencyReport, denyList []string) {
	normalizedDeny := normalizeDenyList(denyList)
	if len(normalizedDeny) == 0 {
		return
	}

	for i := range dependencies {
		license := dependencies[i].License
		if license == nil {
			continue
		}
		license.Denied = spdxExpressionContainsDenied(license.SPDX, normalizedDeny)
	}
}

func CountDeniedLicenses(dependencies []model.DependencyReport) int {
	count := 0
	for _, dep := range dependencies {
		if dep.License != nil && dep.License.Denied {
			count++
		}
	}
	return count
}

func normalizeDenyList(values []string) map[string]struct{} {
	normalized := make(map[string]struct{}, len(values))
	for _, value := range values {
		id := NormalizeSPDXID(value)
		if id == "" {
			continue
		}
		normalized[id] = struct{}{}
	}
	return normalized
}

// NormalizeSPDXID retains ASCII letters, digits, hyphens, dots, and plus signs,
// and uppercases ASCII letters. It normalizes an identifier, not an expression.
func NormalizeSPDXID(value string) string {
	out := make([]rune, 0, len(value))
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			out = append(out, r-'a'+'A')
		case r >= 'A' && r <= 'Z':
			out = append(out, r)
		case r >= '0' && r <= '9':
			out = append(out, r)
		case r == '-', r == '.', r == '+':
			out = append(out, r)
		default:
			// Skip separators and punctuation.
		}
	}
	return string(out)
}

func spdxExpressionContainsDenied(expression string, deny map[string]struct{}) bool {
	if len(deny) == 0 {
		return false
	}
	token := make([]rune, 0, len(expression))
	flush := func() bool {
		if len(token) == 0 {
			return false
		}
		id := NormalizeSPDXID(string(token))
		token = token[:0]
		if id == "" {
			return false
		}
		_, denied := deny[id]
		return denied
	}

	for _, r := range expression {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-',
			r == '.',
			r == '+':
			token = append(token, r)
		default:
			if flush() {
				return true
			}
		}
	}
	return flush()
}

func SortedDenyList(values []string) []string {
	seen := normalizeDenyList(values)
	items := make([]string, 0, len(seen))
	for value := range seen {
		items = append(items, value)
	}
	sort.Strings(items)
	return items
}
