package benchinit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

func (e *evaluation) expression(expr ast.Expr) (form, error) {
	expr = ast.Unparen(expr)
	switch node := expr.(type) {
	case *ast.BasicLit:
		return e.constant(expr)
	case *ast.UnaryExpr:
		if node.Op == token.ADD || node.Op == token.SUB {
			return e.constant(expr)
		}
	case *ast.Ident, *ast.SelectorExpr:
		switch obj := e.object(expr).(type) {
		case *types.Const:
			return e.constant(expr)
		case *types.Var:
			return e.variable(obj)
		case *types.Func:
			return e.function(obj)
		}
	case *ast.CompositeLit:
		return e.composite(node)
	case *ast.CallExpr:
		return e.constructor(node)
	}
	return form{}, fmt.Errorf("unsupported initializer expression %T", expr)
}

func (e *evaluation) constant(expr ast.Expr) (form, error) {
	typed := e.pkg.info.Types[expr]
	if typed.Value == nil {
		return form{}, fmt.Errorf("expected a Go constant")
	}
	key, err := typeKey(typed.Type)
	if err != nil {
		return form{}, err
	}
	// An interface can store a named constant whose layout is absent
	// from the initializer's declared storage.
	return form{Kind: "constant", Type: key, Value: typed.Value.ExactString(), Layouts: namedStorageLayouts(typed.Type)}, nil
}

func (e *evaluation) variable(variable *types.Var) (form, error) {
	symbol := objectSymbol(variable)
	if !e.side.selected[symbol] {
		return form{}, fmt.Errorf("referenced variable %s is outside the compared initializer pairs", symbol.String())
	}
	pkg, prior, err := e.side.lookup(symbol)
	if err != nil {
		return form{}, err
	}
	if err := e.checkVariable(variable, pkg, prior); err != nil {
		return form{}, err
	}
	if err := e.checkReadOnlyPrefix(); err != nil {
		return form{}, err
	}
	key, err := typeKey(variable.Type())
	return form{Kind: "variable", Type: key, Symbol: e.side.logicalSymbol(symbol)}, err
}

func (e *evaluation) function(fn *types.Func) (form, error) {
	symbol := objectSymbol(fn)
	pkg := e.side.packages[symbol.Package]
	if pkg == nil || fn.Parent() != fn.Pkg().Scope() {
		return form{}, fmt.Errorf("no verified function declaration for %s", symbol.String())
	}
	at, err := pkg.functionLocation(symbol, fn)
	if err != nil {
		return form{}, err
	}
	key, err := typeKey(fn.Type())
	if err != nil {
		return form{}, err
	}
	logical := e.side.logicalSymbol(symbol)
	if found, present := e.side.funcs[logical]; present && found.symbol != symbol {
		return form{}, fmt.Errorf("ambiguous function binding for %s", logical.String())
	}
	e.side.funcs[logical] = functionEvidence{symbol, at}
	return form{Kind: "function", Type: key, Symbol: logical}, nil
}

func (p *Package) functionLocation(symbol Symbol, fn *types.Func) (Location, error) {
	decl := p.functions[symbol.Name]
	if decl == nil {
		return Location{}, fmt.Errorf("missing function source for %s", symbol.String())
	}
	ref, err := typeKey(fn.Type())
	if err != nil {
		return Location{}, err
	}
	bound, err := typeKey(p.info.Defs[decl.Name].Type())
	if err != nil || ref != bound {
		return Location{}, fmt.Errorf("referenced function type does not match %s", symbol.String())
	}
	return p.location(decl)
}

func (e *evaluation) composite(expr *ast.CompositeLit) (form, error) {
	typ := e.pkg.info.TypeOf(expr)
	key, err := typeKey(typ)
	if err != nil {
		return form{}, err
	}
	shape := typ.Underlying()
	switch shape.(type) {
	case *types.Struct, *types.Slice, *types.Array, *types.Map:
	default:
		return form{}, fmt.Errorf("unsupported composite type %T", shape)
	}
	layout, err := typeKey(shape)
	if err != nil {
		return form{}, err
	}
	result := form{Kind: "composite", Type: key, Value: layout, Layouts: namedStorageLayouts(typ)}
	for _, element := range expr.Elts {
		item, err := e.compositeElement(element, typ)
		if err != nil {
			return form{}, err
		}
		result.Children = append(result.Children, item)
	}
	return result, nil
}

func (e *evaluation) compositeElement(expr ast.Expr, typ types.Type) (form, error) {
	kv, keyed := expr.(*ast.KeyValueExpr)
	if !keyed {
		return e.expression(expr)
	}
	var key form
	var err error
	if _, isStruct := typ.Underlying().(*types.Struct); isStruct {
		key, err = e.fieldKey(kv.Key)
	} else {
		key, err = e.constant(kv.Key)
	}
	if err != nil {
		return form{}, err
	}
	value, err := e.expression(kv.Value)
	return form{Kind: "element", Children: []form{key, value}}, err
}

func (e *evaluation) fieldKey(expr ast.Expr) (form, error) {
	field, ok := e.object(expr).(*types.Var)
	if !ok || !field.IsField() {
		return form{}, fmt.Errorf("invalid Go field identity")
	}
	key, err := typeKey(field.Type())
	return form{Kind: "field", Type: key, Symbol: objectSymbol(field)}, err
}

func (e *evaluation) stringConstant(expr ast.Expr) (string, error) {
	value := e.pkg.info.Types[ast.Unparen(expr)].Value
	if value == nil || value.Kind() != constant.String {
		return "", fmt.Errorf("constructor input is not a constant string")
	}
	return constant.StringVal(value), nil
}
