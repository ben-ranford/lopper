package main

import (
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ben-ranford/lopper/internal/safeio"
)

type nativeInputAudit struct {
	Module, Version, Sum string
	Assembly             map[string]map[string]string
}

// go list includes the cgo pseudo-import in its source imports but emits no
// package for it. Bind the selected native inputs before projecting Go edges.
func (cs *compilerSide) linkedCompilerImports(pkg compilerPackage, inputs []inputRecord) ([]string, error) {
	imports := uniqueGraphImports(pkg.Imports)
	if !slices.Contains(imports, "C") {
		return imports, nil
	}
	if cs.inventory.Environment["CGO_ENABLED"] != "1" || !pkg.Standard || pkg.Module != nil || len(pkg.CgoFiles) == 0 {
		return nil, fmt.Errorf("unverified cgo pseudo-import C")
	}
	if err := verifyToolchainNativeDirectory(cs.inventory.Environment["GOTOOLDIR"], pkg); err != nil {
		return nil, err
	}
	records, err := nativeRecords(pkg, inputs)
	if err != nil {
		return nil, err
	}
	if err := verifyNativeBytes(pkg.Dir, records); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(imports, func(path string) bool { return path == "C" }), nil
}

// Opaque native code can use symbols without a Go import. The callback proof
// admits only toolchain sources and exact assembly audited by the base plan.
func (cs *compilerSide) verifyNativeInputs(audits map[string]nativeInputAudit) error {
	platform := cs.inventory.Environment["GOOS"] + "/" + cs.inventory.Environment["GOARCH"]
	used := make(map[string]bool)
	for _, variant := range slices.Sorted(maps.Keys(cs.variants)) {
		pkg, entry := cs.graph[variant], cs.variants[variant]
		records, err := nativeRecords(pkg, entry.Inputs)
		if err != nil {
			return fmt.Errorf("%s: %w", variant, err)
		}
		if len(records) == 0 {
			continue
		}
		if pkg.Standard {
			err = verifyToolchainNativeDirectory(cs.inventory.Environment["GOTOOLDIR"], pkg)
		} else {
			err = cs.verifyAuditedAssembly(pkg, records, audits[variant], platform)
			used[variant] = err == nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", variant, err)
		}
		if err = verifyNativeBytes(pkg.Dir, records); err != nil {
			return fmt.Errorf("%s: %w", variant, err)
		}
	}
	for name, audit := range audits {
		if len(audit.Assembly[platform]) > 0 && !used[name] {
			return fmt.Errorf("reviewed native assembly package %s is missing for %s", name, platform)
		}
	}
	return nil
}

func nativeRecords(pkg compilerPackage, inputs []inputRecord) ([]inputRecord, error) {
	groups := []struct {
		kind  string
		files []string
	}{
		{"cgo", pkg.CgoFiles}, {"c", pkg.CFiles}, {"cxx", pkg.CXXFiles}, {"m", pkg.MFiles},
		{"header", pkg.HFiles}, {"fortran", pkg.FFiles}, {"assembly", pkg.SFiles},
		{"swig", pkg.SwigFiles}, {"swig-cxx", pkg.SwigCXXFiles}, {"system-object", pkg.SysoFiles},
	}
	var records []inputRecord
	for _, group := range groups {
		var err error
		records, err = appendNativeGroup(records, inputs, pkg.Dir, group.kind, group.files)
		if err != nil {
			return nil, err
		}
	}
	return records, nil
}

func appendNativeGroup(records, inputs []inputRecord, directory, kind string, names []string) ([]inputRecord, error) {
	index := 0
	for _, record := range inputs {
		if record.Kind != kind {
			continue
		}
		if index == len(names) {
			return nil, fmt.Errorf("extra native %s input", kind)
		}
		label, generated := compilerSourceName(directory, names[index], kind, index)
		if generated || record.Path != label || !fs.ValidPath(label) || label == "." || !filepath.IsLocal(label) {
			return nil, fmt.Errorf("native %s input path or order differs", kind)
		}
		records = append(records, record)
		index++
	}
	if index != len(names) {
		return nil, fmt.Errorf("missing native %s input", kind)
	}
	return records, nil
}

func verifyToolchainNativeDirectory(toolDir string, pkg compilerPackage) error {
	// The protected compiler identifies GOTOOLDIR. It sits below pkg/tool;
	// source paths must resolve inside that same toolchain's src directory.
	source := filepath.Join(toolDir, "..", "..", "..", "src")
	if !fs.ValidPath(pkg.ImportPath) || !sameNativeDirectory(source, pkg.ImportPath, pkg.Dir) {
		return fmt.Errorf("native sources are outside the verified toolchain package")
	}
	return nil
}

func sameNativeDirectory(root, relative, directory string) bool {
	if !fs.ValidPath(relative) || relative == "." {
		return false
	}
	expected := filepath.Join(root, filepath.FromSlash(relative))
	if !containedPhysicalPath(root, expected) {
		return false
	}
	canonical, canonicalErr := filepath.EvalSymlinks(expected)
	actual, actualErr := filepath.EvalSymlinks(directory)
	return canonicalErr == nil && actualErr == nil && canonical == actual
}

func (cs *compilerSide) verifyAuditedAssembly(pkg compilerPackage, records []inputRecord, audit nativeInputAudit, platform string) error {
	files := audit.Assembly[platform]
	if len(files) != len(records) {
		return fmt.Errorf("native input set lacks an exact audit for %s", platform)
	}
	if err := cs.verifyNativeModule(pkg, audit); err != nil {
		return err
	}
	for _, record := range records {
		if record.Kind != "assembly" || !digestID.MatchString(record.SHA256) || files[record.Path] != record.SHA256 {
			return fmt.Errorf("native input %s lacks an exact audit", record.Path)
		}
	}
	return nil
}

func (cs *compilerSide) verifyNativeModule(pkg compilerPackage, audit nativeInputAudit) error {
	module := pkg.Module
	relative, underModule := strings.CutPrefix(pkg.ImportPath, audit.Module+"/")
	wantArchive := audit.Module + " " + audit.Version + " " + audit.Sum
	if module == nil || module.Replace != nil || module.Main || !underModule ||
		module.Path != audit.Module || module.Version != audit.Version || module.Sum != audit.Sum ||
		!slices.Contains(cs.modules.Downloads, wantArchive) || !sameNativeDirectory(module.Dir, relative, pkg.Dir) {
		return fmt.Errorf("native module source differs from the audited archive")
	}
	return nil
}

func verifyNativeBytes(dir string, records []inputRecord) error {
	for _, record := range records {
		name := filepath.Join(dir, filepath.FromSlash(record.Path))
		if !containedPhysicalPath(dir, name) {
			return fmt.Errorf("native input %s escapes its package directory", record.Path)
		}
		data, err := safeio.ReadRegularFileLimit(name, maxCompilerSource)
		if err != nil {
			return fmt.Errorf("read native input %s: %w", record.Path, err)
		}
		if sha256Digest(data) != record.SHA256 {
			return fmt.Errorf("native input %s differs from the compiler inventory", record.Path)
		}
	}
	return nil
}
