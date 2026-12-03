package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

type harnessSourceDigests struct {
	Base, Head string
}

func verifyHarnessSources(ctx context.Context, approved harnessSourceDigests, before, after *compilerSide) (harnessSourceDigests, error) {
	var observed harnessSourceDigests
	for _, side := range []struct {
		name, expected string
		compiler       *compilerSide
		result         *string
	}{{"base", approved.Base, before, &observed.Base}, {"head", approved.Head, after, &observed.Head}} {
		digest, err := side.compiler.harnessSourcesDigest(ctx)
		if err != nil {
			return observed, fmt.Errorf("%s harness source evidence: %w", side.name, err)
		}
		if digest != side.expected {
			return observed, fmt.Errorf("%s reviewed harness source digest differs (observed %s): %w", side.name, digest, benchinit.ErrHarnessChanged)
		}
		*side.result = digest
	}
	return observed, nil
}

func (cs *compilerSide) harnessSourcesDigest(ctx context.Context) (string, error) {
	var sources []benchinit.HarnessSource
	for variant, entry := range cs.variants {
		if entry.ForTest != cs.inventory.Package {
			continue
		}
		// The loader checks the names selected by the compiler and independently
		// binds their bytes to Git. Changed variants are normally cached already.
		if _, err := cs.loadPackage(ctx, variant); err != nil {
			return "", err
		}
		sources = append(sources, harnessInputs(entry, cs.graph[variant])...)
	}
	if len(sources) == 0 {
		return "", fmt.Errorf("no compiler-selected harness sources")
	}
	return benchinit.HarnessSourcesDigest(sources), nil
}

func harnessInputs(entry packageRecord, pkg compilerPackage) []benchinit.HarnessSource {
	goKind := "compiled-go"
	if len(pkg.CompiledGoFiles) == 0 {
		goKind = "go"
	}
	var sources []benchinit.HarnessSource
	for _, input := range entry.Inputs {
		kind := input.Kind
		switch {
		case kind == goKind && strings.HasSuffix(input.Path, "_test.go"):
			kind = "test"
		case kind == "embed":
		default:
			continue
		}
		sources = append(sources, benchinit.HarnessSource{Variant: entry.Variant, Kind: kind, Path: input.Path, SHA256: input.SHA256})
	}
	return sources
}
