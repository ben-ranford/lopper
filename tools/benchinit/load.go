package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ben-ranford/lopper/internal/benchinit"
	"github.com/ben-ranford/lopper/internal/safeio"
)

const (
	maxCompilerSource = 8 << 20
	maxCompilerExport = 64 << 20
)

func (cs *compilerSide) loadPackage(ctx context.Context, variant string) (*benchinit.Package, error) {
	entry, ok := cs.variants[variant]
	if !ok || len(entry.Opaque) > 0 {
		return nil, fmt.Errorf("no supported Go source inventory for %s", variant)
	}
	if checked := cs.checked[entry.CompilerPath]; checked != nil {
		return checked, nil
	}
	pkg := cs.graph[variant]
	if err := cs.verifyEmbeds(ctx, pkg, entry); err != nil {
		return nil, err
	}
	files, err := cs.readSources(ctx, pkg, entry)
	if err != nil {
		return nil, err
	}
	config := types.Config{
		Sizes:     types.SizesFor("gc", cs.inventory.Environment["GOARCH"]),
		GoVersion: cs.inventory.Environment["GOVERSION"],
	}
	if entry.ModuleGoVersion != "" {
		config.GoVersion = "go" + entry.ModuleGoVersion
	}
	config.Importer = importer.ForCompiler(token.NewFileSet(), "gc", func(importPath string) (io.ReadCloser, error) {
		return cs.readExport(pkg, importPath)
	})
	checked, err := benchinit.CheckPackage(entry.CompilerPath, files, config)
	if err != nil {
		return nil, err
	}
	cs.checked[entry.CompilerPath] = checked
	return checked, nil
}

func (cs *compilerSide) readSources(ctx context.Context, pkg compilerPackage, entry packageRecord) ([]benchinit.Source, error) {
	kind, names := "compiled-go", pkg.CompiledGoFiles
	if len(names) == 0 {
		kind, names = "go", pkg.GoFiles
	}
	records := make([]inputRecord, 0, len(names))
	for _, input := range entry.Inputs {
		if input.Kind == kind {
			records = append(records, input)
		}
	}
	if len(records) != len(names) || len(names) == 0 {
		return nil, fmt.Errorf("selected sources differ for %s", entry.Variant)
	}
	files := make([]benchinit.Source, 0, len(names))
	for index, name := range names {
		next, err := cs.readSource(ctx, pkg, name, records[index], kind, index)
		if err != nil {
			return nil, fmt.Errorf("source %s in %s: %w", records[index].Path, entry.Variant, err)
		}
		files = append(files, next)
	}
	return files, nil
}

func (cs *compilerSide) readSource(ctx context.Context, pkg compilerPackage, name string, record inputRecord, kind string, index int) (benchinit.Source, error) {
	relative, generated := compilerSourceName(pkg.Dir, name, kind, index)
	if relative != record.Path || !fs.ValidPath(relative) || relative == "." {
		return benchinit.Source{}, fmt.Errorf("compiler source path or order differs")
	}
	isTestMain := pkg.ImportPath == cs.inventory.Package+".test" && pkg.Name == "main"
	if isTestMain && !generated {
		return benchinit.Source{}, fmt.Errorf("test main source is not a generated compiler input")
	}
	var data []byte
	var err error
	if generated {
		if !isTestMain {
			return benchinit.Source{}, fmt.Errorf("unsupported generated source outside the test main")
		}
		data, err = cs.readGeneratedSource(ctx, relative)
		relative += ".go"
	} else {
		data, err = cs.readGitInput(ctx, pkg.Dir, relative, 1)
	}
	if err != nil {
		return benchinit.Source{}, err
	}
	digest := sha256.Sum256(data)
	if "sha256:"+hex.EncodeToString(digest[:]) != record.SHA256 {
		return benchinit.Source{}, fmt.Errorf("source bytes do not match the compiler inventory")
	}
	return benchinit.Source{Name: relative, Bytes: data, SHA256: digest}, nil
}

func compilerSourceName(dir, name, kind string, index int) (string, bool) {
	generated := false
	relative := filepath.ToSlash(name)
	if filepath.IsAbs(name) {
		relativeName, err := filepath.Rel(dir, name)
		if err == nil && filepath.IsLocal(relativeName) && relativeName != "." {
			relative = filepath.ToSlash(relativeName)
		} else {
			generated = true
			relative = fmt.Sprintf("@generated/%s/%04d", kind, index)
		}
	}
	return relative, generated
}

func (cs *compilerSide) readGitInput(ctx context.Context, dir, file string, minBytes int64) ([]byte, error) {
	tree, err := filepath.Abs(cs.input.tree)
	if err != nil {
		return nil, err
	}
	// The Go compiler can report a physical path for a checkout reached
	// through a directory alias (for example /var on macOS).
	tree, err = filepath.EvalSymlinks(tree)
	if err != nil {
		return nil, err
	}
	compilerDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	relative, err := filepath.Rel(tree, compilerDir)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("selected compiler source is outside the requested Git checkout")
	}
	object := cs.input.revision + ":" + path.Join(filepath.ToSlash(relative), file)
	info, err := gitObjectOutput(ctx, tree, "cat-file", "-s", object)
	if err != nil {
		return nil, fmt.Errorf("missing Git source object: %w", err)
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(info)), 10, 64)
	if err != nil || size < minBytes || size > maxCompilerSource {
		return nil, fmt.Errorf("invalid Git source size")
	}
	data, err := gitObjectOutput(ctx, tree, "cat-file", "blob", object)
	if err != nil || int64(len(data)) != size {
		return nil, fmt.Errorf("could not read an exact Git source blob")
	}
	return data, nil
}

func (cs *compilerSide) readExport(pkg compilerPackage, importPath string) (io.ReadCloser, error) {
	variant := importPath
	if mapped := pkg.ImportMap[importPath]; mapped != "" {
		variant = mapped
	}
	dependency, ok := cs.variants[variant]
	compiler := cs.graph[variant]
	if !ok || !slices.Contains(pkg.Imports, variant) || compiler.Export == "" || !digestID.MatchString(dependency.ExportSHA256) {
		return nil, fmt.Errorf("no bound export data for %s", importPath)
	}
	data, err := safeio.ReadRegularFileLimit(compiler.Export, maxCompilerExport)
	if err != nil {
		return nil, err
	}
	if sha256Digest(data) != dependency.ExportSHA256 {
		return nil, fmt.Errorf("compiler export data changed for %s", importPath)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
