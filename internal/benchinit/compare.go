package benchinit

import (
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"sort"
)

// ErrHarnessChanged identifies a verified change to initialization behavior.
var ErrHarnessChanged = errors.New("benchmark initialization changed")

// Pair identifies one supported initializer or approved symbol move.
type Pair struct {
	Before Symbol
	After  Symbol
}

type SourcePair struct {
	Symbols Pair
	Before  Location
	After   Location
}

// Comparison is evidence about the requested initializer forms, not an
// admission verdict. FunctionBodies records references whose implementation
// and dependencies still need separate comparison. The caller must also
// verify the linked package order and the constructor implementations.
type Comparison struct {
	Initializers   []SourcePair
	FunctionBodies []SourcePair
}

type form struct {
	Kind     string
	Type     string
	Value    string
	Symbol   Symbol
	Children []form
	Layouts  map[string]string
}

type comparisonSide struct {
	packages map[string]*Package
	logical  map[Symbol]Symbol
	funcs    map[Symbol]functionEvidence
	selected map[Symbol]bool
}

type functionEvidence struct {
	symbol   Symbol
	location Location
}

type evaluation struct {
	side    *comparisonSide
	pkg     *Package
	ordinal int
}

// CompareForms verifies the given initializer pairs. Moves must be taken from
// a reviewed mapping and can include referenced function or variable moves.
// Supported forms compare conservatively and unsupported or unbound forms fail.
func CompareForms(before, after []*Package, initializers, moves []Pair) (Comparison, error) {
	if len(initializers) == 0 {
		return Comparison{}, fmt.Errorf("no initializer pairs")
	}
	logical, err := moveIdentities(initializers, moves)
	if err != nil {
		return Comparison{}, err
	}
	left, err := newComparisonSide(before, nil)
	if err != nil {
		return Comparison{}, err
	}
	right, err := newComparisonSide(after, logical)
	if err != nil {
		return Comparison{}, err
	}
	result := Comparison{}
	for _, pair := range initializers {
		if left.selected[pair.Before] || right.selected[pair.After] {
			return Comparison{}, fmt.Errorf("duplicate initializer pair")
		}
		left.selected[pair.Before], right.selected[pair.After] = true, true
	}
	for _, pair := range initializers {
		source, err := comparePair(left, right, pair)
		if err != nil {
			return Comparison{}, fmt.Errorf("%s -> %s: %w", pair.Before.String(), pair.After.String(), err)
		}
		result.Initializers = append(result.Initializers, source)
	}
	result.FunctionBodies, err = compareFunctionBindings(left, right)
	if err != nil {
		return Comparison{}, err
	}
	return result, nil
}

func moveIdentities(initializers, moves []Pair) (map[Symbol]Symbol, error) {
	logical := make(map[Symbol]Symbol)
	targets := make(map[Symbol]Symbol)
	for _, pair := range append(append([]Pair(nil), initializers...), moves...) {
		if pair.Before.Package == "" || pair.Before.Name == "" || pair.After.Package == "" || pair.After.Name == "" {
			return nil, fmt.Errorf("missing namespace or name in symbol move")
		}
		if old, found := logical[pair.After]; found && old != pair.Before {
			return nil, fmt.Errorf("ambiguous previous symbol for %s", pair.After.String())
		}
		if destination, found := targets[pair.Before]; found && destination != pair.After {
			return nil, fmt.Errorf("ambiguous destination symbol for %s", pair.Before.String())
		}
		logical[pair.After], targets[pair.Before] = pair.Before, pair.After
	}
	return logical, nil
}

func newComparisonSide(packages []*Package, logical map[Symbol]Symbol) (*comparisonSide, error) {
	side := &comparisonSide{packages: make(map[string]*Package), logical: logical, funcs: make(map[Symbol]functionEvidence), selected: make(map[Symbol]bool)}
	for _, pkg := range packages {
		if pkg == nil || side.packages[pkg.path] != nil {
			return nil, fmt.Errorf("missing or ambiguous typed package")
		}
		side.packages[pkg.path] = pkg
	}
	return side, nil
}

func comparePair(left, right *comparisonSide, pair Pair) (SourcePair, error) {
	beforeForm, oldLocation, err := left.initializerForm(pair.Before)
	if err != nil {
		return SourcePair{}, err
	}
	afterForm, newLocation, err := right.initializerForm(pair.After)
	if err != nil {
		return SourcePair{}, err
	}
	if !reflect.DeepEqual(beforeForm, afterForm) {
		return SourcePair{}, fmt.Errorf("%w: typed initializer forms differ", ErrHarnessChanged)
	}
	return SourcePair{Symbols: pair, Before: oldLocation, After: newLocation}, nil
}

func (cs *comparisonSide) lookup(symbol Symbol) (*Package, initializer, error) {
	pkg := cs.packages[symbol.Package]
	if pkg == nil {
		return nil, initializer{}, fmt.Errorf("no verified package input for %s", symbol.String())
	}
	init, ok := pkg.initializers[symbol.Name]
	if !ok {
		return nil, initializer{}, fmt.Errorf("no single-target initializer for %s", symbol.String())
	}
	return pkg, init, nil
}

func (cs *comparisonSide) initializerForm(symbol Symbol) (form, Location, error) {
	pkg, init, err := cs.lookup(symbol)
	if err != nil {
		return form{}, Location{}, err
	}
	loc, err := pkg.location(init.value.Rhs)
	if err != nil {
		return form{}, Location{}, err
	}
	key, err := typeKey(init.value.Lhs[0].Type())
	if err != nil {
		return form{}, Location{}, err
	}
	value, err := (&evaluation{side: cs, pkg: pkg, ordinal: init.ordinal}).expression(init.value.Rhs)
	return form{Kind: "initializer", Type: key, Layouts: namedStorageLayouts(init.value.Lhs[0].Type()), Children: []form{value}}, loc, err
}

func (cs *comparisonSide) logicalSymbol(symbol Symbol) Symbol {
	if old, ok := cs.logical[symbol]; ok {
		return old
	}
	return symbol
}

func compareFunctionBindings(before, after *comparisonSide) ([]SourcePair, error) {
	if len(before.funcs) != len(after.funcs) {
		return nil, fmt.Errorf("%w: referenced function inventory differs", ErrHarnessChanged)
	}
	result := make([]SourcePair, 0, len(before.funcs))
	for logical, left := range before.funcs {
		right, ok := after.funcs[logical]
		if !ok {
			return nil, fmt.Errorf("missing counterpart for referenced function %s", logical.String())
		}
		result = append(result, SourcePair{
			Symbols: Pair{Before: left.symbol, After: right.symbol}, Before: left.location, After: right.location,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Symbols.Before.String() < result[j].Symbols.Before.String() })
	return result, nil
}

// VerifyAlias binds a direct package-level alias to the exact initializer it
// names. It accepts no call, conversion, or field selection.
func VerifyAlias(packages []*Package, alias, target Symbol) (SourcePair, error) {
	side, err := newComparisonSide(packages, nil)
	if err != nil {
		return SourcePair{}, err
	}
	pkg, from, err := side.lookup(alias)
	if err != nil {
		return SourcePair{}, err
	}
	destination, to, err := side.lookup(target)
	if err != nil {
		return SourcePair{}, err
	}
	eval := evaluation{side: side, pkg: pkg, ordinal: from.ordinal}
	variable, ok := eval.object(from.value.Rhs).(*types.Var)
	if !ok || objectSymbol(variable) != target {
		return SourcePair{}, fmt.Errorf("%s is not a direct alias of %s", alias.String(), target.String())
	}
	if err := eval.checkVariable(variable, destination, to); err != nil {
		return SourcePair{}, err
	}
	fromType, err := typeKey(from.value.Lhs[0].Type())
	if err != nil {
		return SourcePair{}, err
	}
	toType, err := typeKey(to.value.Lhs[0].Type())
	if err != nil || fromType != toType {
		return SourcePair{}, fmt.Errorf("alias and target do not have the same type")
	}
	first, err := pkg.location(from.value.Rhs)
	if err != nil {
		return SourcePair{}, err
	}
	second, err := destination.location(to.value.Rhs)
	if err != nil {
		return SourcePair{}, err
	}
	return SourcePair{Symbols: Pair{Before: alias, After: target}, Before: first, After: second}, nil
}

func (e *evaluation) object(expr ast.Expr) types.Object {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return e.pkg.info.Uses[expr]
	case *ast.SelectorExpr:
		if e.pkg.info.Selections[expr] == nil {
			return e.pkg.info.Uses[expr.Sel]
		}
	}
	return nil
}

func (e *evaluation) checkVariable(variable *types.Var, pkg *Package, init initializer) error {
	if variable.IsField() || variable.Pkg() == nil || variable.Parent() != variable.Pkg().Scope() {
		return fmt.Errorf("reference is not to a package variable")
	}
	if pkg == e.pkg && init.ordinal >= e.ordinal {
		return fmt.Errorf("referenced variable is not initialized before the current expression")
	}
	key, err := typeKey(variable.Type())
	if err != nil {
		return err
	}
	sourceKey, err := typeKey(init.value.Lhs[0].Type())
	if err != nil || sourceKey != key {
		return fmt.Errorf("reference type does not match the bound source initializer")
	}
	return nil
}
