package main

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

func retainedBasicStorage(ctx context.Context, before, after *compilerSide, affected []string) (map[benchinit.Symbol]string, []benchinit.StorageIdentity, error) {
	storage := make(map[benchinit.Symbol]string)
	var identities []benchinit.StorageIdentity
	for _, variant := range affected {
		left := before.variants[variant]
		right, exists := after.variants[variant]
		if !exists || !recordsEqual(left, right) {
			continue
		}
		base, err := before.loadPackage(ctx, variant)
		if err != nil {
			return nil, nil, fmt.Errorf("base importer %s: %w", variant, err)
		}
		head, err := after.loadPackage(ctx, variant)
		if err != nil {
			return nil, nil, fmt.Errorf("head importer %s: %w", variant, err)
		}
		items, err := benchinit.CompareRetainedBasicStorage(base, head)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range items {
			storage[item.Symbol] = item.Type
		}
		identities = append(identities, items...)
	}
	return storage, identities, nil
}

// verifyEmbeds binds the compiler's selected embed names to the bytes in the
// exact revision. Empty embedded files are valid inputs.
func (cs *compilerSide) verifyEmbeds(ctx context.Context, pkg compilerPackage, entry packageRecord) error {
	var names []string
	for _, input := range entry.Inputs {
		if input.Kind != "embed" {
			continue
		}
		name := input.Path
		if !fs.ValidPath(name) || !filepath.IsLocal(name) || name == "." || strings.Contains(name, "\\") {
			return fmt.Errorf("invalid embed path %q in %s", name, entry.Variant)
		}
		data, err := cs.readGitInput(ctx, pkg.Dir, name, 0)
		if err != nil {
			return fmt.Errorf("embed %s: %w", name, err)
		}
		if sha256Digest(data) != input.SHA256 {
			return fmt.Errorf("embed bytes differ for %s", name)
		}
		names = append(names, name)
	}
	if !sameSet(pkg.EmbedFiles, names) {
		return fmt.Errorf("selected embed files differ for %s", entry.Variant)
	}
	return nil
}
