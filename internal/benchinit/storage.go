package benchinit

import (
	"fmt"
	"go/types"
	"maps"
	"slices"
)

// StorageIdentity identifies a variable without an initializing expression.
// The caller binds identical compiler input records, including embed file bytes.
type StorageIdentity struct {
	Symbol Symbol
	Type   string
}

func CompareRetainedBasicStorage(before, after *Package) ([]StorageIdentity, error) {
	if before.path != after.path || !maps.EqualFunc(before.sources, after.sources, func(a, b Source) bool { return a.SHA256 == b.SHA256 }) {
		return nil, fmt.Errorf("retained basic storage requires identical selected sources")
	}
	var result []StorageIdentity
	for _, name := range slices.Sorted(maps.Keys(before.variables)) {
		if _, explicit := before.initializers[name]; explicit {
			continue
		}
		left, ok := types.Unalias(before.variables[name]).(*types.Basic)
		if !ok || left.Kind() == types.UnsafePointer || slices.Contains(before.imports, "unsafe") {
			return nil, fmt.Errorf("unsupported retained storage for %s.%s", before.path, name)
		}
		if !types.Identical(left, after.variables[name]) {
			return nil, fmt.Errorf("%w: retained storage type differs for %s.%s", ErrHarnessChanged, before.path, name)
		}
		result = append(result, StorageIdentity{Symbol: Symbol{Package: before.path, Name: name}, Type: left.Name()})
	}
	return result, nil
}
