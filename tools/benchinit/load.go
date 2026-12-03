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
	"os/exec"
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

func (side *compilerSide) loadPackage(ctx context.Context, variant string) (*benchinit.Package, error) {
	entry, ok := side.variants[variant]
	if !ok || len(entry.Opaque) > 0 {
		return nil, fmt.Errorf("no supported Go source inventory for %s", variant)
	}
	if checked := side.checked[entry.CompilerPath]; checked != nil {
		return checked, nil
	}
	pkg := side.graph[variant]
	files, err := side.readSources(ctx, pkg, entry)
	if err != nil {
		return nil, err
	}
	config := types.Config{
		Sizes:     types.SizesFor("gc", side.inventory.Environment["GOARCH"]),
		GoVersion: side.inventory.Environment["GOVERSION"],
	}
	if pkg.Module != nil && pkg.Module.GoVersion != "" {
		config.GoVersion = "go" + pkg.Module.GoVersion
	}
	config.Importer = importer.ForCompiler(token.NewFileSet(), "gc", func(importPath string) (io.ReadCloser, error) {
		return side.readExport(pkg, importPath)
	})
	checked, err := benchinit.CheckPackage(entry.CompilerPath, files, config)
	if err != nil {
		return nil, err
	}
	side.checked[entry.CompilerPath] = checked
	return checked, nil
}

func (side *compilerSide) readSources(ctx context.Context, pkg compilerPackage, entry packageRecord) ([]benchinit.Source, error) {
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
		next, err := side.readSource(ctx, pkg, name, records[index], kind, index)
		if err != nil {
			return nil, fmt.Errorf("source %s in %s: %w", records[index].Path, entry.Variant, err)
		}
		files = append(files, next)
	}
	return files, nil
}

func (side *compilerSide) readSource(ctx context.Context, pkg compilerPackage, name string, record inputRecord, kind string, index int) (benchinit.Source, error) {
	generated := false
	relative := filepath.ToSlash(name)
	if filepath.IsAbs(name) {
		relativeName, err := filepath.Rel(pkg.Dir, name)
		if err == nil && filepath.IsLocal(relativeName) && relativeName != "." {
			relative = filepath.ToSlash(relativeName)
		} else {
			generated = true
			relative = fmt.Sprintf("@generated/%s/%04d", kind, index)
		}
	}
	if relative != record.Path || !fs.ValidPath(relative) || relative == "." {
		return benchinit.Source{}, fmt.Errorf("compiler source path or order differs")
	}
	var data []byte
	var err error
	if generated {
		if pkg.ImportPath != side.inventory.Package+".test" || pkg.Name != "main" {
			return benchinit.Source{}, fmt.Errorf("unsupported generated source outside the test main")
		}
		data, err = safeio.ReadRegularFileLimit(name, maxCompilerSource)
		relative += ".go"
	} else {
		data, err = side.readGitSource(ctx, pkg.Dir, relative)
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

func (side *compilerSide) readGitSource(ctx context.Context, dir, file string) ([]byte, error) {
	tree, err := filepath.Abs(side.input.tree)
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
	object := side.input.revision + ":" + path.Join(filepath.ToSlash(relative), file)
	args := []string{"--no-replace-objects", "-C", tree, "cat-file"}
	info, err := exec.CommandContext(ctx, "git", append(append([]string(nil), args...), "-s", object)...).Output()
	if err != nil {
		return nil, fmt.Errorf("Git source object is missing: %w", err)
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(info)), 10, 64)
	if err != nil || size <= 0 || size > maxCompilerSource {
		return nil, fmt.Errorf("invalid Git source size")
	}
	data, err := exec.CommandContext(ctx, "git", append(args, "blob", object)...).Output()
	if err != nil || int64(len(data)) != size {
		return nil, fmt.Errorf("could not read an exact Git source blob")
	}
	return data, nil
}

func (side *compilerSide) readExport(pkg compilerPackage, importPath string) (io.ReadCloser, error) {
	variant := importPath
	if mapped := pkg.ImportMap[importPath]; mapped != "" {
		variant = mapped
	}
	dependency, ok := side.variants[variant]
	compiler := side.graph[variant]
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
