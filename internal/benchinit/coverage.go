package benchinit

import (
	"fmt"
	"sort"
)

// VerifyCoverage requires one selected initializer or alias for each named
// package variable, and rejects initialization that the pairing model cannot
// account for. Supply precisely the changed, typed source packages, not the
// generated test main or otherwise opaque packages.
func VerifyCoverage(packages []*Package, covered []Symbol) error {
	expected := make(map[Symbol]bool)
	paths := make(map[string]bool, len(packages))
	for _, pkg := range packages {
		if pkg == nil || paths[pkg.path] {
			return fmt.Errorf("missing or duplicate changed package")
		}
		paths[pkg.path] = true
		if err := inventoryInitializers(pkg, expected); err != nil {
			return err
		}
	}
	for _, symbol := range covered {
		if !expected[symbol] {
			return fmt.Errorf("duplicate or unexpected initializer %s", symbol.String())
		}
		delete(expected, symbol)
	}
	if len(expected) == 0 {
		return nil
	}
	var missing []string
	for symbol := range expected {
		missing = append(missing, symbol.String())
	}
	sort.Strings(missing)
	return fmt.Errorf("%w: changed initializer inventory has uncovered symbols: %v", ErrHarnessChanged, missing)
}

func inventoryInitializers(pkg *Package, expected map[Symbol]bool) error {
	if len(pkg.initFunctions) != 0 {
		return fmt.Errorf("%w: changed package %s has explicit init functions", ErrHarnessChanged, pkg.path)
	}
	if len(pkg.info.InitOrder) != len(pkg.initializers) {
		return fmt.Errorf("%w: changed package %s has blank or multi-target initialization", ErrHarnessChanged, pkg.path)
	}
	for _, name := range pkg.variables {
		if _, ok := pkg.initializers[name]; !ok {
			return fmt.Errorf("%w: changed package %s has unsupported implicit zero initialization for %s", ErrHarnessChanged, pkg.path, name)
		}
		expected[Symbol{Package: pkg.path, Name: name}] = true
	}
	return nil
}
