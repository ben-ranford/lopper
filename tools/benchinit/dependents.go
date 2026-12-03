package main

import (
	"fmt"
	"maps"
	"slices"
)

// A package's selected files can stay identical while its imported constants,
// types or functions change. Include each transitive importer in the same
// typed proof as the changed dependency. Test main has its own startup proof.
func withAffectedImporters(side *compilerSide, generated string, changed []string) ([]string, error) {
	importers := make(map[string][]string)
	for variant, pkg := range side.variants {
		for _, dependency := range pkg.Imports {
			importers[dependency] = append(importers[dependency], variant)
		}
	}
	affected := make(map[string]bool)
	pending := slices.Clone(changed)
	for len(pending) > 0 {
		variant := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if affected[variant] || variant == generated {
			continue
		}
		if len(side.variants[variant].Opaque) > 0 {
			return nil, fmt.Errorf("cannot compare opaque importer %s of a changed dependency", variant)
		}
		affected[variant] = true
		pending = append(pending, importers[variant]...)
	}
	return slices.Sorted(maps.Keys(affected)), nil
}
