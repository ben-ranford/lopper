package benchinit

import (
	"fmt"
	"go/ast"
	"go/types"
	"slices"
	"strings"
)

type GeneratedStartup struct {
	BaseInitializers []Location
	HeadInitializers []Location
	Assignments      []GeneratedAssignment
}

type GeneratedAssignment struct {
	Target     Symbol
	TargetType string
	ValueType  string
	Value      string
}

type generatedStartup struct {
	initializers []Location
	assignments  []GeneratedAssignment
}

// VerifyGeneratedStartup verifies that the Go-generated test main only stores
// test and benchmark registries and has unchanged, constant init assignments.
// Selection and behavior of the executed benchmark remain separate evidence.
func VerifyGeneratedStartup(before, after *Package) (GeneratedStartup, error) {
	left, err := inspectGeneratedStartup(before)
	if err != nil {
		return GeneratedStartup{}, fmt.Errorf("base generated test main: %w", err)
	}
	right, err := inspectGeneratedStartup(after)
	if err != nil {
		return GeneratedStartup{}, fmt.Errorf("head generated test main: %w", err)
	}
	if len(left.initializers) != len(right.initializers) {
		return GeneratedStartup{}, fmt.Errorf("generated explicit init inventory differs")
	}
	for index := range left.initializers {
		if left.initializers[index].SpanSHA256 != right.initializers[index].SpanSHA256 {
			return GeneratedStartup{}, fmt.Errorf("generated explicit init bytes differ")
		}
	}
	if !slices.Equal(left.assignments, right.assignments) {
		return GeneratedStartup{}, fmt.Errorf("generated explicit init assignments differ")
	}
	return GeneratedStartup{BaseInitializers: left.initializers, HeadInitializers: right.initializers, Assignments: left.assignments}, nil
}

func inspectGeneratedStartup(pkg *Package) (generatedStartup, error) {
	if pkg == nil || !strings.HasSuffix(pkg.path, ".test") ||
		len(pkg.variables) != 4 || len(pkg.info.InitOrder) != 4 {
		return generatedStartup{}, fmt.Errorf("unsupported generated test-main variable inventory")
	}
	eval := evaluation{pkg: pkg}
	for _, item := range []struct{ name, element string }{
		{"tests", "InternalTest"},
		{"benchmarks", "InternalBenchmark"},
		{"fuzzTargets", "InternalFuzzTarget"},
		{"examples", "InternalExample"},
	} {
		if err := eval.verifyGeneratedRegistry(item.name, item.element); err != nil {
			return generatedStartup{}, err
		}
	}
	var result generatedStartup
	for _, init := range pkg.initFunctions {
		assignments, err := eval.inspectGeneratedAssignments(init.Body)
		if err != nil {
			return generatedStartup{}, err
		}
		loc, err := pkg.location(init)
		if err != nil {
			return generatedStartup{}, err
		}
		result.initializers = append(result.initializers, loc)
		result.assignments = append(result.assignments, assignments...)
	}
	return result, nil
}

func (eval *evaluation) inspectGeneratedAssignments(body *ast.BlockStmt) ([]GeneratedAssignment, error) {
	if err := eval.checkConstantInit(body); err != nil {
		return nil, err
	}
	var result []GeneratedAssignment
	for _, statement := range body.List {
		assign := statement.(*ast.AssignStmt)
		for i, dst := range assign.Lhs {
			target := eval.object(dst)
			dstType, err := typeKey(target.Type())
			if err != nil {
				return nil, err
			}
			constant := eval.pkg.info.Types[ast.Unparen(assign.Rhs[i])]
			srcType, err := typeKey(constant.Type)
			if err != nil {
				return nil, err
			}
			result = append(result, GeneratedAssignment{
				Target: objectSymbol(target), TargetType: dstType, ValueType: srcType, Value: constant.Value.ExactString(),
			})
		}
	}
	return result, nil
}

func (eval *evaluation) verifyGeneratedRegistry(name, expectedType string) error {
	item, ok := eval.pkg.initializers[name]
	if !ok {
		return fmt.Errorf("missing generated registry %s", name)
	}
	expr := ast.Unparen(item.value.Rhs)
	literal, ok := expr.(*ast.CompositeLit)
	if !ok || !eval.readOnlyInitializer(literal) {
		return fmt.Errorf("registry %s is not a noncalling composite", name)
	}
	list, ok := eval.pkg.info.TypeOf(literal).(*types.Slice)
	if !ok {
		return fmt.Errorf("registry %s is not a slice", name)
	}
	element, ok := list.Elem().(*types.Named)
	if !ok || objectSymbol(element.Obj()) != (Symbol{Package: "testing", Name: expectedType}) {
		return fmt.Errorf("registry %s is not the expected standard testing type", name)
	}
	return nil
}
