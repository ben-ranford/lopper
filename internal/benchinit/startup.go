package benchinit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

// StartupGraph is the trusted linked import graph for one built test binary.
// Use compiler package paths. Supply checked source for all packages that
// can import a package containing the stored callbacks.
type StartupGraph struct {
	Root     string
	Packages []StartupPackage
}

type StartupPackage struct {
	Path    string
	Imports []string
	Checked *Package
}

type StoredFunction struct {
	Symbol      Symbol
	Signature   string
	Declaration Location
	StoredAt    []Location
}

type StartupProof struct {
	// Packages lists the checked closure in lexical order.
	Packages      []string
	Initializers  int
	InitFunctions int
	Functions     []StoredFunction
}

type FunctionStorageProof struct {
	Before StartupProof
	After  StartupProof
}

// ProveFunctionStorage checks that the compared function values are stored
// but not invoked by source-defined startup in their reverse import closure.
// It requires trusted complete import graphs. Compiler or native entry points
// outside ordinary Go imports remain obligations of the enclosing verifier.
func ProveFunctionStorage(compared Comparison, before, after StartupGraph) (FunctionStorageProof, error) {
	if len(compared.FunctionBodies) == 0 {
		return FunctionStorageProof{}, fmt.Errorf("no compared function values to verify")
	}
	left, right := make([]StoredFunction, 0, len(compared.FunctionBodies)), make([]StoredFunction, 0, len(compared.FunctionBodies))
	for _, row := range compared.FunctionBodies {
		left = append(left, StoredFunction{Symbol: row.Symbols.Before, Declaration: row.Before})
		right = append(right, StoredFunction{Symbol: row.Symbols.After, Declaration: row.After})
	}
	first, err := proveStartup(before, left)
	if err != nil {
		return FunctionStorageProof{}, fmt.Errorf("base startup: %w", err)
	}
	second, err := proveStartup(after, right)
	if err != nil {
		return FunctionStorageProof{}, fmt.Errorf("head startup: %w", err)
	}
	for i, fn := range first.Functions {
		if fn.Signature != second.Functions[i].Signature {
			return FunctionStorageProof{}, fmt.Errorf("startup function signatures differ")
		}
	}
	return FunctionStorageProof{Before: first, After: second}, nil
}

func startupNodes(graph StartupGraph) (map[string]StartupPackage, error) {
	nodes := make(map[string]StartupPackage, len(graph.Packages))
	for _, pkg := range graph.Packages {
		if _, duplicate := nodes[pkg.Path]; pkg.Path == "" || duplicate {
			return nil, fmt.Errorf("missing or duplicate startup package %q", pkg.Path)
		}
		if pkg.Checked != nil && pkg.Checked.path != pkg.Path {
			return nil, fmt.Errorf("startup package %s has unrelated checked source", pkg.Path)
		}
		nodes[pkg.Path] = pkg
	}
	return nodes, validateLinkedClosure(nodes, graph.Root)
}

func validateLinkedClosure(nodes map[string]StartupPackage, root string) error {
	active, seen := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(path string) error {
		if active[path] {
			return fmt.Errorf("cycle in startup imports at %q", path)
		}
		if seen[path] {
			return nil
		}
		pkg, exists := nodes[path]
		if !exists {
			return fmt.Errorf("missing startup import %q", path)
		}
		active[path] = true
		for _, next := range pkg.Imports {
			if err := visit(next); err != nil {
				return err
			}
		}
		delete(active, path)
		seen[path] = true
		return nil
	}
	if err := visit(root); err != nil {
		return err
	}
	if len(seen) != len(nodes) {
		return fmt.Errorf("startup graph includes packages outside the linked closure")
	}
	return nil
}

func reverseStartupClosure(nodes map[string]StartupPackage, functions []StoredFunction) map[string]bool {
	reverse := make(map[string][]string)
	for _, pkg := range nodes {
		for _, imported := range pkg.Imports {
			reverse[imported] = append(reverse[imported], pkg.Path)
		}
	}
	relevant := make(map[string]bool)
	var queue []string
	for _, fn := range functions {
		queue = append(queue, fn.Symbol.Package)
	}
	for len(queue) > 0 {
		path := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if !relevant[path] {
			relevant[path] = true
			queue = append(queue, reverse[path]...)
		}
	}
	return relevant
}

func proveStartup(graph StartupGraph, functions []StoredFunction) (StartupProof, error) {
	nodes, err := startupNodes(graph)
	if err != nil {
		return StartupProof{}, err
	}
	proof := StartupProof{Functions: functions}
	bySymbol := make(map[Symbol]*StoredFunction, len(functions))
	for i := range functions {
		fn := &functions[i]
		if bySymbol[fn.Symbol] != nil {
			return StartupProof{}, fmt.Errorf("duplicate stored function %s", fn.Symbol.String())
		}
		if err := bindStartupFunction(nodes[fn.Symbol.Package].Checked, fn); err != nil {
			return StartupProof{}, err
		}
		bySymbol[fn.Symbol] = fn
	}
	for path := range reverseStartupClosure(nodes, functions) {
		proof.Packages = append(proof.Packages, path)
	}
	sort.Strings(proof.Packages)
	for _, path := range proof.Packages {
		pkg := nodes[path]
		if err := proof.checkStartupPackage(pkg, bySymbol); err != nil {
			return StartupProof{}, fmt.Errorf("startup package %s: %w", path, err)
		}
	}
	for _, fn := range proof.Functions {
		if len(fn.StoredAt) == 0 {
			return StartupProof{}, fmt.Errorf("startup does not store %s", fn.Symbol.String())
		}
	}
	return proof, nil
}

func bindStartupFunction(pkg *Package, fn *StoredFunction) error {
	if pkg == nil || pkg.functions[fn.Symbol.Name] == nil {
		return fmt.Errorf("no verified startup declaration for %s", fn.Symbol.String())
	}
	decl := pkg.functions[fn.Symbol.Name]
	loc, err := pkg.location(decl)
	if err != nil || loc != fn.Declaration {
		return fmt.Errorf("startup function source differs for %s", fn.Symbol.String())
	}
	fn.Signature, err = typeKey(pkg.info.Defs[decl.Name].Type())
	return err
}

func (sp *StartupProof) checkStartupPackage(node StartupPackage, functions map[Symbol]*StoredFunction) error {
	pkg := node.Checked
	if pkg == nil {
		return fmt.Errorf("callback-reachable package has no checked startup source")
	}
	imports := make(map[string]bool, len(node.Imports))
	for _, path := range node.Imports {
		imports[path] = true
	}
	for _, path := range pkg.imports {
		if !imports[path] {
			return fmt.Errorf("checked startup import %s is absent from the graph", path)
		}
	}
	eval := evaluation{pkg: pkg}
	for _, init := range pkg.info.InitOrder {
		if !eval.readOnlyInitializer(init.Rhs) {
			return fmt.Errorf("initializer at %s may invoke a callback", pkg.positions.PositionFor(init.Rhs.Pos(), false))
		}
		if err := pkg.recordStoredFunctions(init.Rhs, functions); err != nil {
			return err
		}
		sp.Initializers++
	}
	for _, init := range pkg.initFunctions {
		if err := eval.checkConstantInit(init.Body); err != nil {
			return err
		}
		sp.InitFunctions++
	}
	return nil
}

func (p *Package) recordStoredFunctions(expr ast.Expr, functions map[Symbol]*StoredFunction) error {
	var err error
	ast.Inspect(expr, func(node ast.Node) bool {
		if err != nil {
			return false
		}
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.Ident:
			fn, ok := p.info.Uses[node].(*types.Func)
			if ok {
				if binding := functions[objectSymbol(fn)]; binding != nil {
					err = p.recordStoredFunction(node, fn, binding)
				}
			}
		}
		return true
	})
	return err
}

func (p *Package) recordStoredFunction(node *ast.Ident, fn *types.Func, binding *StoredFunction) error {
	key, err := typeKey(fn.Type())
	if err != nil || key != binding.Signature {
		return fmt.Errorf("startup reference signature differs for %s", binding.Symbol.String())
	}
	loc, err := p.location(node)
	if err != nil {
		return err
	}
	binding.StoredAt = append(binding.StoredAt, loc)
	return nil
}

func (e *evaluation) checkConstantInit(body *ast.BlockStmt) error {
	for _, statement := range body.List {
		assign, ok := statement.(*ast.AssignStmt)
		if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != len(assign.Rhs) {
			return fmt.Errorf("explicit init contains an unverified startup statement")
		}
		for i, dst := range assign.Lhs {
			variable, ok := e.object(dst).(*types.Var)
			if !ok || variable.Pkg() == nil || variable.Parent() != variable.Pkg().Scope() ||
				e.pkg.info.Types[ast.Unparen(assign.Rhs[i])].Value == nil {
				return fmt.Errorf("explicit init contains a nonconstant package assignment")
			}
		}
	}
	return nil
}
