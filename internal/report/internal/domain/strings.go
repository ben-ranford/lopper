package domain

import (
	"slices"

	"github.com/ben-ranford/lopper/internal/collections"
)

// SortedUniqueTrimmedStrings normalizes report text collections by trimming
// whitespace, discarding blank strings, removing duplicates, and sorting.
// It never mutates values. Empty input returns nil; nonempty all-blank input
// returns a non-nil empty slice.
func SortedUniqueTrimmedStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := collections.UniqueTrimmedStrings(values)
	slices.Sort(out)
	return out
}
