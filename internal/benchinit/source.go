// Package benchinit compares supported, source-bound package initializer forms.
// It does not compare package schedules or execute candidate initialization code.
package benchinit

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"strings"
)

// Source is one selected Go compiler input. The caller supplies SHA256 from
// trusted source evidence, independently of Bytes.
type Source struct {
	Name   string
	Bytes  []byte
	SHA256 [32]byte
}

type Symbol struct {
	Package string
	Name    string
}

func (s *Symbol) String() string { return s.Package + "." + s.Name }

// Location binds both the selected file and the exact source span.
type Location struct {
	File       string
	FileSHA256 string
	SpanSHA256 string
	Offset     int
	Length     int
}

type initializer struct {
	value   *types.Initializer
	ordinal int
}

type Package struct {
	path          string
	positions     *token.FileSet
	info          types.Info
	sources       map[string]Source
	initializers  map[string]initializer
	functions     map[string]*ast.FuncDecl
	initFunctions []*ast.FuncDecl
	variables     map[string]types.Type
	imports       []string
}

// CheckPackage parses hash-verified bytes and type-checks the selected files in
// compiler order. The caller supplies the trusted import/export data and build
// configuration for the same revision and package variant.
func CheckPackage(packagePath string, sources []Source, config types.Config) (*Package, error) {
	if packagePath == "" || len(sources) == 0 || config.Sizes == nil ||
		!strings.HasPrefix(config.GoVersion, "go") || config.IgnoreFuncBodies || config.FakeImportC {
		return nil, fmt.Errorf("incomplete compiler inputs for %q", packagePath)
	}
	pkg := &Package{
		path: packagePath, positions: token.NewFileSet(), sources: make(map[string]Source),
		info: types.Info{Types: make(map[ast.Expr]types.TypeAndValue), Defs: make(map[*ast.Ident]types.Object),
			Uses: make(map[*ast.Ident]types.Object), Selections: make(map[*ast.SelectorExpr]*types.Selection)},
		variables: make(map[string]types.Type), initializers: make(map[string]initializer), functions: make(map[string]*ast.FuncDecl),
	}
	files := make([]*ast.File, 0, len(sources))
	for _, input := range sources {
		file, err := pkg.parseSource(input)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	checked, err := config.Check(packagePath, pkg.positions, files, &pkg.info)
	if err != nil {
		return nil, fmt.Errorf("type-check %s: %w", packagePath, err)
	}
	for _, name := range checked.Scope().Names() {
		if variable, isVar := checked.Scope().Lookup(name).(*types.Var); isVar {
			pkg.variables[name] = variable.Type()
		}
	}

	for _, dependency := range checked.Imports() {
		pkg.imports = append(pkg.imports, dependency.Path())
	}
	for ordinal, init := range pkg.info.InitOrder {
		if len(init.Lhs) == 1 && init.Lhs[0].Name() != "_" {
			pkg.initializers[init.Lhs[0].Name()] = initializer{value: init, ordinal: ordinal}
		}
	}
	for _, file := range files {
		pkg.recordFunctions(file)
	}
	return pkg, nil
}

func (p *Package) recordFunctions(file *ast.File) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil {
			continue
		}
		if fn.Name.Name == "init" {
			p.initFunctions = append(p.initFunctions, fn)
		} else {
			p.functions[fn.Name.Name] = fn
		}
	}
}

func (p *Package) parseSource(input Source) (*ast.File, error) {
	name := input.Name
	if !strings.HasSuffix(name, ".go") || path.IsAbs(name) || path.Clean(name) != name ||
		name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
		return nil, fmt.Errorf("invalid compiler input name %q", name)
	}
	input.Bytes = append([]byte(nil), input.Bytes...)
	if _, present := p.sources[name]; present || sha256.Sum256(input.Bytes) != input.SHA256 {
		return nil, fmt.Errorf("unknown or mismatched source identity for %s", name)
	}
	p.sources[name] = input
	return parser.ParseFile(p.positions, name, input.Bytes, parser.SkipObjectResolution)
}

func (p *Package) location(node ast.Node) (Location, error) {
	first := p.positions.PositionFor(node.Pos(), false)
	last := p.positions.PositionFor(node.End(), false)
	source, ok := p.sources[first.Filename]
	if !ok || first.Filename != last.Filename || first.Offset < 0 ||
		last.Offset <= first.Offset || last.Offset > len(source.Bytes) {
		return Location{}, fmt.Errorf("invalid compiler source span at %s", first)
	}
	digest := sha256.Sum256(source.Bytes[first.Offset:last.Offset])
	return Location{
		File: source.Name, FileSHA256: hex.EncodeToString(source.SHA256[:]),
		SpanSHA256: hex.EncodeToString(digest[:]), Offset: first.Offset, Length: last.Offset - first.Offset,
	}, nil
}

func objectSymbol(object types.Object) Symbol {
	if object.Pkg() == nil {
		return Symbol{Name: object.Name()}
	}
	return Symbol{Package: object.Pkg().Path(), Name: object.Name()}
}
