package benchinit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

func (eval *evaluation) expression(expr ast.Expr) (form, error) {
	expr = ast.Unparen(expr)
	switch node := expr.(type) {
	case *ast.BasicLit:
		return eval.constant(expr)
	case *ast.UnaryExpr:
		if node.Op == token.ADD || node.Op == token.SUB {
			return eval.constant(expr)
		}
	case *ast.Ident, *ast.SelectorExpr:
		switch obj := eval.object(expr).(type) {
		case *types.Const:
			return eval.constant(expr)
		case *types.Var:
			return eval.variable(obj)
		case *types.Func:
			return eval.function(obj)
		}
	case *ast.CompositeLit:
		return eval.composite(node)
	case *ast.CallExpr:
		return eval.constructor(node)
	}
	return form{}, fmt.Errorf("unsupported initializer expression %T", expr)
}

func (eval *evaluation) constant(expr ast.Expr) (form, error) {
	typed := eval.pkg.info.Types[expr]
	if typed.Value == nil {
		return form{}, fmt.Errorf("expected a Go constant")
	}
	key, err := typeKey(typed.Type)
	return form{Kind: "constant", Type: key, Value: typed.Value.ExactString()}, err
}

func (eval *evaluation) variable(variable *types.Var) (form, error) {
	symbol := objectSymbol(variable)
	if !eval.side.selected[symbol] {
		return form{}, fmt.Errorf("referenced variable %s is outside the compared initializer pairs", symbol)
	}
	pkg, prior, err := eval.side.lookup(symbol)
	if err != nil {
		return form{}, err
	}
	if err := eval.checkVariable(variable, pkg, prior); err != nil {
		return form{}, err
	}
	if err := eval.checkReadOnlyPrefix(); err != nil {
		return form{}, err
	}
	key, err := typeKey(variable.Type())
	return form{Kind: "variable", Type: key, Symbol: eval.side.logicalSymbol(symbol)}, err
}

func (eval *evaluation) function(fn *types.Func) (form, error) {
	symbol := objectSymbol(fn)
	pkg := eval.side.packages[symbol.Package]
	if pkg == nil || fn.Parent() != fn.Pkg().Scope() {
		return form{}, fmt.Errorf("no verified function declaration for %s", symbol)
	}
	at, err := pkg.functionLocation(symbol, fn)
	if err != nil {
		return form{}, err
	}
	key, err := typeKey(fn.Type())
	if err != nil {
		return form{}, err
	}
	logical := eval.side.logicalSymbol(symbol)
	if found, present := eval.side.funcs[logical]; present && found.symbol != symbol {
		return form{}, fmt.Errorf("ambiguous function binding for %s", logical)
	}
	eval.side.funcs[logical] = functionEvidence{symbol, at}
	return form{Kind: "function", Type: key, Symbol: logical}, nil
}

func (pkg *Package) functionLocation(symbol Symbol, fn *types.Func) (Location, error) {
	decl := pkg.functions[symbol.Name]
	if decl == nil {
		return Location{}, fmt.Errorf("missing function source for %s", symbol)
	}
	ref, err := typeKey(fn.Type())
	if err != nil {
		return Location{}, err
	}
	bound, err := typeKey(pkg.info.Defs[decl.Name].Type())
	if err != nil || ref != bound {
		return Location{}, fmt.Errorf("referenced function type does not match %s", symbol)
	}
	return pkg.location(decl)
}

func (eval *evaluation) composite(expr *ast.CompositeLit) (form, error) {
	typ := eval.pkg.info.TypeOf(expr)
	key, err := typeKey(typ)
	if err != nil {
		return form{}, err
	}
	result := form{Kind: "composite", Type: key}
	switch shape := typ.Underlying().(type) {
	case *types.Struct:
		layout, err := structTypeKey(shape)
		if err != nil {
			return form{}, err
		}
		result.Value = layout
	case *types.Slice, *types.Array, *types.Map:
	default:
		return form{}, fmt.Errorf("unsupported composite type %T", shape)
	}
	for _, element := range expr.Elts {
		item, err := eval.compositeElement(element, typ)
		if err != nil {
			return form{}, err
		}
		result.Children = append(result.Children, item)
	}
	return result, nil
}

func (eval *evaluation) compositeElement(expr ast.Expr, typ types.Type) (form, error) {
	kv, keyed := expr.(*ast.KeyValueExpr)
	if !keyed {
		return eval.expression(expr)
	}
	var key form
	var err error
	if _, isStruct := typ.Underlying().(*types.Struct); isStruct {
		key, err = eval.fieldKey(kv.Key)
	} else {
		key, err = eval.constant(kv.Key)
	}
	if err != nil {
		return form{}, err
	}
	value, err := eval.expression(kv.Value)
	return form{Kind: "element", Children: []form{key, value}}, err
}

func (eval *evaluation) fieldKey(expr ast.Expr) (form, error) {
	field, ok := eval.object(expr).(*types.Var)
	if !ok || !field.IsField() {
		return form{}, fmt.Errorf("invalid Go field identity")
	}
	key, err := typeKey(field.Type())
	return form{Kind: "field", Type: key, Symbol: objectSymbol(field)}, err
}

func (eval *evaluation) stringConstant(expr ast.Expr) (string, error) {
	value := eval.pkg.info.Types[ast.Unparen(expr)].Value
	if value == nil || value.Kind() != constant.String {
		return "", fmt.Errorf("constructor input is not a constant string")
	}
	return constant.StringVal(value), nil
}
