package report

import "github.com/ben-ranford/lopper/internal/report/internal/domain"

// SortedUniqueTrimmedStrings trims, deduplicates, and sorts report text.
// Empty input returns nil. Nonempty all-blank input returns an empty slice.
func SortedUniqueTrimmedStrings(values []string) []string {
	return domain.SortedUniqueTrimmedStrings(values)
}
