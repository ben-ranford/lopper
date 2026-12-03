package main

import (
	"bytes"
	"fmt"
	"go/scanner"
	"go/token"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ben-ranford/lopper/internal/safeio"
)

const goLinknameDirective = "//go:linkname"

type linknameScope struct {
	standard, retained   bool
	toolchain, candidate []string
}

// The import graph cannot prove startup for sources that name candidate
// symbols directly. Inspect all selected sources, including retained packages
// outside the callback's reverse import graph.
func verifyLinknameSources(side, other *compilerSide) error {
	var scope linknameScope
	for _, entry := range side.variants {
		prefix := entry.CompilerPath + "."
		if side.graph[entry.Variant].Standard {
			scope.toolchain = append(scope.toolchain, prefix)
		} else {
			scope.candidate = append(scope.candidate, prefix)
		}
	}
	for _, variant := range slices.Sorted(maps.Keys(side.variants)) {
		pkg, entry := side.graph[variant], side.variants[variant]
		previous := other.variants[variant]
		scope.standard = pkg.Standard
		scope.retained = entry.ExportSHA256 != "" && entry.ExportSHA256 == previous.ExportSHA256 && recordsEqual(entry, previous)
		if err := verifyPackageLinknames(pkg, entry, scope); err != nil {
			return fmt.Errorf("%s: %w", variant, err)
		}
	}
	return nil
}

func verifyPackageLinknames(pkg compilerPackage, entry packageRecord, scope linknameScope) error {
	verified := make(map[string]string)
	for _, group := range []struct {
		kind  string
		names []string
	}{{"go", pkg.GoFiles}, {"compiled-go", pkg.CompiledGoFiles}, {"cgo", pkg.CgoFiles}} {
		if err := verifyLinknameGroup(pkg, entry.Inputs, group.kind, group.names, verified, scope); err != nil {
			return err
		}
	}
	return nil
}

func verifyLinknameGroup(pkg compilerPackage, inputs []inputRecord, kind string, names []string, verified map[string]string, scope linknameScope) error {
	index := 0
	for _, record := range inputs {
		if record.Kind != kind {
			continue
		}
		if index >= len(names) {
			return fmt.Errorf("extra linked %s source record", kind)
		}
		name := names[index]
		label, _ := compilerSourceName(pkg.Dir, name, kind, index)
		if label != record.Path {
			return fmt.Errorf("linked %s source path or order differs", kind)
		}
		index++
		if !filepath.IsAbs(name) {
			name = filepath.Join(pkg.Dir, name)
		}
		if verified[name] == record.SHA256 {
			continue
		}
		if err := verifyLinknameFile(name, record.SHA256, scope); err != nil {
			return err
		}
		verified[name] = record.SHA256
	}
	if index != len(names) {
		return fmt.Errorf("missing linked %s source record", kind)
	}
	return nil
}

func verifyLinknameFile(name, digest string, scope linknameScope) error {
	data, err := safeio.ReadRegularFileLimit(name, maxCompilerSource)
	if err != nil {
		return fmt.Errorf("read linked Go source %s: %w", name, err)
	}
	if sha256Digest(data) != digest {
		return fmt.Errorf("linked Go source %s differs from the compiler inventory", name)
	}
	return rejectUnsupportedLinknames(name, data, scope)
}

func rejectUnsupportedLinknames(name string, data []byte, scope linknameScope) error {
	if !bytes.Contains(data, []byte(goLinknameDirective)) {
		return nil
	}
	positions := token.NewFileSet()
	var scan scanner.Scanner
	scan.Init(positions.AddFile(name, -1, len(data)), data, nil, scanner.ScanComments)
	for pos, kind, text := scan.Scan(); kind != token.EOF; pos, kind, text = scan.Scan() {
		if kind == token.COMMENT && unsupportedLinkname(text, scope) {
			return fmt.Errorf("unsupported Go linkname directive at %s", positions.Position(pos))
		}
	}
	return nil
}

func unsupportedLinkname(comment string, scope linknameScope) bool {
	fields := strings.Fields(comment)
	if len(fields) == 0 || (fields[0] != goLinknameDirective && fields[0] != "//go:linknamestd") {
		return false
	}
	if len(fields) < 2 || len(fields) > 3 {
		return true
	}
	if len(fields) == 2 {
		return !scope.standard
	}
	target, err := url.PathUnescape(fields[2])
	if err != nil || hasLinknamePrefix(target, scope.candidate) {
		return true
	}
	// Toolchain source and archive identities must match in the two linked
	// graphs. Their private bindings include runtime's generated test entry.
	// Retained module code (such as platform wrappers) may address the same
	// toolchain symbols when its source inventory and archive also match.
	return !scope.standard && (fields[0] != goLinknameDirective || !scope.retained || !hasLinknamePrefix(target, scope.toolchain))
}

func hasLinknamePrefix(target string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool {
		return strings.HasPrefix(target, prefix)
	})
}
