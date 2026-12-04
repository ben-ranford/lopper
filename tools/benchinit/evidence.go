package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/types"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/ben-ranford/lopper/internal/benchinit"
)

const maxCompilerEvidence = 32 << 20

type compilerPackage struct {
	ImportPath, Name, Dir, ForTest, Export string
	Standard, Incomplete                   bool
	Error                                  *struct{ Err string }
	Imports                                []string
	ImportMap                              map[string]string
	GoFiles, CompiledGoFiles, CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles,
	SwigFiles, SwigCXXFiles, SysoFiles, EmbedFiles []string
	Module *compilerModule
}

type compilerModule struct {
	Path, Version, Sum, Dir, GoVersion string
	Main                               bool
	Replace                            *struct{}
}

type inputRecord struct {
	Kind, Path, SHA256 string
}

type packageRecord struct {
	Variant, CompilerPath, Name, ForTest, ExportSHA256 string
	ModuleGoVersion                                    string
	Imports, Opaque                                    []string
	ImportMap                                          map[string]string
	Inputs                                             []inputRecord
}

type initInventory struct {
	Schema, Package, Revision, Selection, LinkerFlags string
	GoBinaryFingerprint, CompilerSHA256, LinkerSHA256 string
	Environment                                       map[string]string
	Packages                                          []packageRecord
}

type compilerSide struct {
	input      sideInput
	inventory  initInventory
	graph      map[string]compilerPackage
	variants   map[string]packageRecord
	byCompiler map[string]string
	checked    map[string]*benchinit.Package
	generated  map[string][]byte
	modules    moduleProvenance
}

func loadSide(ctx context.Context, input *sideInput, plan movePlan) (*compilerSide, error) {
	if err := verifyCheckout(ctx, input.tree, input.revision); err != nil {
		return nil, err
	}
	inventoryData, err := readBound(input.inventory, maxCompilerEvidence)
	if err != nil {
		return nil, fmt.Errorf("initialization inventory: %w", err)
	}
	side := &compilerSide{
		input: *input, variants: make(map[string]packageRecord), byCompiler: make(map[string]string),
		checked: make(map[string]*benchinit.Package),
	}
	if err := decodeDocument(inventoryData, &side.inventory, false); err != nil {
		return nil, err
	}
	if err := bindInvocation(side.inventory, plan, input); err != nil {
		return nil, err
	}
	graphData, err := readBound(input.graph, maxCompilerEvidence)
	if err != nil {
		return nil, fmt.Errorf("compiler graph: %w", err)
	}
	side.graph, err = parseCompilerGraph(graphData)
	if err != nil {
		return nil, err
	}
	if err := side.bindLinkedPackages(); err != nil {
		return nil, err
	}
	return side, nil
}

func bindInvocation(inventory initInventory, plan movePlan, input *sideInput) error {
	if inventory.Schema != "go-test-initialization-v1" || inventory.Revision != input.revision ||
		inventory.Package != plan.Package || inventory.Selection != plan.Selection || len(inventory.Packages) == 0 {
		return fmt.Errorf("initialization inventory does not match the actual revision and benchmark")
	}
	if !digestID.MatchString(inventory.GoBinaryFingerprint) || inventory.GoBinaryFingerprint != input.goCommand.digest {
		return fmt.Errorf("initialization inventory does not match the recorded Go executable")
	}
	env := inventory.Environment
	if env["GOOS"] == "" || !strings.HasPrefix(env["GOVERSION"], "go") ||
		types.SizesFor("gc", env["GOARCH"]) == nil ||
		(env["CGO_ENABLED"] != "0" && env["CGO_ENABLED"] != "1") ||
		!digestID.MatchString(inventory.CompilerSHA256) ||
		!digestID.MatchString(inventory.LinkerSHA256) {
		return fmt.Errorf("missing exact compiler and build environment")
	}
	return nil
}

func sameToolchain(base, head initInventory) bool {
	return base.GoBinaryFingerprint == head.GoBinaryFingerprint &&
		base.CompilerSHA256 == head.CompilerSHA256 &&
		base.LinkerSHA256 == head.LinkerSHA256 &&
		base.LinkerFlags == head.LinkerFlags &&
		reflect.DeepEqual(base.Environment, head.Environment)
}

func parseCompilerGraph(data []byte) (map[string]compilerPackage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	result := make(map[string]compilerPackage)
	for {
		var pkg compilerPackage
		err := decoder.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		if _, exists := result[pkg.ImportPath]; exists || pkg.ImportPath == "" {
			return nil, fmt.Errorf("empty or duplicate compiler graph package %q", pkg.ImportPath)
		}
		if compilerPath(pkg.ImportPath) == "C" {
			return nil, fmt.Errorf("unexpected compiler package for cgo pseudo-import C")
		}
		result[pkg.ImportPath] = pkg
	}
}

func compilerPath(variant string) string {
	name, _, _ := strings.Cut(variant, " [")
	return name
}

func (cs *compilerSide) bindLinkedPackages() error {
	for _, entry := range cs.inventory.Packages {
		if err := cs.bindPackage(entry); err != nil {
			return err
		}
	}
	root := cs.inventory.Package + ".test"
	paths := []string{root}
	seen := make(map[string]bool)
	for len(paths) > 0 {
		path := paths[len(paths)-1]
		paths = paths[:len(paths)-1]
		if seen[path] {
			continue
		}
		record, ok := cs.variants[path]
		if !ok {
			return fmt.Errorf("linked graph is missing package %s", path)
		}
		seen[path] = true
		paths = append(paths, record.Imports...)
	}
	if len(seen) != len(cs.variants) {
		return fmt.Errorf("inventory includes packages outside the linked test graph")
	}
	return nil
}

func (cs *compilerSide) bindPackage(entry packageRecord) error {
	pkg, ok := cs.graph[entry.Variant]
	moduleGoVersion := ""
	if pkg.Module != nil {
		moduleGoVersion = pkg.Module.GoVersion
	}
	if !ok || pkg.Incomplete || pkg.Error != nil || entry.CompilerPath != compilerPath(entry.Variant) ||
		pkg.Name != entry.Name || pkg.ForTest != entry.ForTest || moduleGoVersion != entry.ModuleGoVersion ||
		!maps.Equal(pkg.ImportMap, entry.ImportMap) {
		return fmt.Errorf("compiler graph and inventory disagree about %q", entry.Variant)
	}
	imports, err := cs.linkedCompilerImports(pkg, entry.Inputs)
	if err != nil {
		return fmt.Errorf("compiler graph package %q: %w", entry.Variant, err)
	}
	if !sameSet(imports, entry.Imports) {
		return fmt.Errorf("compiler graph and inventory disagree about %q", entry.Variant)
	}
	for source, variant := range entry.ImportMap {
		if source == "" || source == variant || source == "C" || !slices.Contains(entry.Imports, variant) {
			return fmt.Errorf("invalid source import mapping for %q in %s", source, entry.Variant)
		}
	}
	if (pkg.Standard || hasNativeInputs(pkg)) && len(entry.Opaque) == 0 {
		return fmt.Errorf("unmarked toolchain or native inputs for %s", entry.Variant)
	}
	if _, duplicate := cs.byCompiler[entry.CompilerPath]; duplicate {
		return fmt.Errorf("ambiguous compiler package path %s", entry.CompilerPath)
	}
	if err := checkInputRecords(entry); err != nil {
		return err
	}
	// The compiler resolves Imports already; retain the separate source map
	// as evidence for the importer without remapping graph edges.
	entry.ImportMap = pkg.ImportMap
	cs.byCompiler[entry.CompilerPath] = entry.Variant
	cs.variants[entry.Variant] = entry
	return nil
}

func hasNativeInputs(pkg compilerPackage) bool {
	return len(pkg.CgoFiles)+len(pkg.CFiles)+len(pkg.CXXFiles)+len(pkg.MFiles)+len(pkg.HFiles)+len(pkg.FFiles)+
		len(pkg.SFiles)+len(pkg.SwigFiles)+len(pkg.SwigCXXFiles)+len(pkg.SysoFiles) > 0
}

func checkInputRecords(pkg packageRecord) error {
	seen := make(map[string]bool, len(pkg.Inputs))
	for _, file := range pkg.Inputs {
		key := file.Kind + "\x00" + file.Path
		if file.Kind == "" || file.Path == "" || !digestID.MatchString(file.SHA256) || seen[key] {
			return fmt.Errorf("invalid compiler input record in %s", pkg.Variant)
		}
		seen[key] = true
	}
	if pkg.ExportSHA256 != "" && !digestID.MatchString(pkg.ExportSHA256) {
		return fmt.Errorf("invalid compiler export identity in %s", pkg.Variant)
	}
	return nil
}

func uniqueGraphImports(imports []string) []string {
	list := make([]string, 0, len(imports))
	seen := make(map[string]bool, len(imports))
	for _, item := range imports {
		if !seen[item] {
			seen[item] = true
			list = append(list, item)
		}
	}
	return list
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := make(map[string]bool, len(a))
	for _, item := range a {
		if item == "" || set[item] {
			return false
		}
		set[item] = true
	}
	for _, item := range b {
		if !set[item] {
			return false
		}
		delete(set, item)
	}
	return len(set) == 0
}

func changedTypedPackages(side, other *compilerSide, generated string) ([]string, error) {
	var changed []string
	for name, current := range side.variants {
		previous, ok := other.variants[name]
		if name == generated {
			continue
		}
		if ok && recordsEqual(current, previous) {
			continue
		}
		if len(current.Opaque) > 0 || len(previous.Opaque) > 0 {
			return nil, fmt.Errorf("unsupported changed opaque or native package %s", name)
		}
		changed = append(changed, name)
	}
	return withAffectedImporters(side, generated, changed)
}

func recordsEqual(a, b packageRecord) bool {
	if len(a.Opaque) == 0 && len(b.Opaque) == 0 {
		a.ExportSHA256 = ""
		b.ExportSHA256 = ""
	}
	return reflect.DeepEqual(a, b)
}
