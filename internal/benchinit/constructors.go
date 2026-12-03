package benchinit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"text/template"
)

const templatePath = "text/template"

var (
	errorNew      = Symbol{"errors", "New"}
	regexpCompile = Symbol{"regexp", "MustCompile"}
	replacerNew   = Symbol{"strings", "NewReplacer"}
	templateMust  = Symbol{templatePath, "Must"}
	templateNew   = Symbol{templatePath, "New"}
	templateParse = Symbol{templatePath, "Parse"}
)

func (eval *evaluation) calledPackageFunction(call *ast.CallExpr, symbol Symbol) bool {
	fn, ok := eval.object(call.Fun).(*types.Func)
	return ok && objectSymbol(fn) == symbol &&
		fn.Pkg() != nil && fn.Parent() == fn.Pkg().Scope()
}

func (eval *evaluation) constructor(call *ast.CallExpr) (form, error) {
	switch {
	case eval.calledPackageFunction(call, templateMust):
		return eval.template(call)
	case eval.calledPackageFunction(call, replacerNew):
		return eval.replacer(call)
	case eval.calledPackageFunction(call, regexpCompile):
		return eval.literalConstructor(call, regexpCompile)
	case eval.calledPackageFunction(call, errorNew):
		return eval.literalConstructor(call, errorNew)
	default:
		return form{}, fmt.Errorf("unsupported initializer call")
	}
}

func (eval *evaluation) literalConstructor(call *ast.CallExpr, symbol Symbol) (form, error) {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return form{}, fmt.Errorf("invalid constructor arguments for %s", symbol)
	}
	arg, err := eval.stringConstant(call.Args[0])
	if err != nil {
		return form{}, err
	}
	if symbol == regexpCompile {
		if _, err := regexp.Compile(arg); err != nil {
			return form{}, fmt.Errorf("regular expression initializer can fail: %w", err)
		}
	}
	return eval.constructorForm(call, symbol, []form{{Kind: "string", Value: arg}})
}

func (eval *evaluation) constructorForm(call *ast.CallExpr, symbol Symbol, inputs []form) (form, error) {
	key, err := typeKey(eval.pkg.info.TypeOf(call))
	return form{Kind: "constructor", Type: key, Symbol: symbol, Children: inputs}, err
}

func (eval *evaluation) calledTemplateParse(call *ast.CallExpr) (*ast.CallExpr, bool) {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, false
	}
	selection := eval.pkg.info.Selections[sel]
	if selection == nil || selection.Kind() != types.MethodVal ||
		objectSymbol(selection.Obj()) != templateParse {
		return nil, false
	}
	owner, ok := ast.Unparen(sel.X).(*ast.CallExpr)
	if !ok || !eval.calledPackageFunction(owner, templateNew) {
		return nil, false
	}
	return owner, true
}

func (eval *evaluation) template(call *ast.CallExpr) (form, error) {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return form{}, fmt.Errorf("unsupported template.Must form")
	}
	parse, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if !ok || len(parse.Args) != 1 || parse.Ellipsis.IsValid() {
		return form{}, fmt.Errorf("unsupported template.Parse form")
	}
	owner, ok := eval.calledTemplateParse(parse)
	if !ok || len(owner.Args) != 1 || owner.Ellipsis.IsValid() {
		return form{}, fmt.Errorf("template initializer must parse a newly created standard template")
	}
	name, err := eval.stringConstant(owner.Args[0])
	if err != nil {
		return form{}, err
	}
	text, err := eval.stringConstant(parse.Args[0])
	if err != nil {
		return form{}, err
	}
	if _, err := template.New(name).Parse(text); err != nil {
		return form{}, fmt.Errorf("template initializer can fail: %w", err)
	}
	return eval.constructorForm(call, templateMust, []form{{Kind: "name", Value: name}, {Kind: "template", Value: text}})
}

func (eval *evaluation) replacer(call *ast.CallExpr) (form, error) {
	if call.Ellipsis.IsValid() {
		return eval.expandedReplacer(call)
	}
	args, err := eval.replacementStrings(call.Args)
	if err != nil {
		return form{}, err
	}
	return eval.constructorForm(call, replacerNew, args)
}

func (eval *evaluation) replacementStrings(expressions []ast.Expr) ([]form, error) {
	if len(expressions)%2 != 0 {
		return nil, fmt.Errorf("replacer requires ordered pairs of strings")
	}
	items := make([]form, 0, len(expressions))
	for _, expr := range expressions {
		value, err := eval.stringConstant(expr)
		if err != nil {
			return nil, err
		}
		items = append(items, form{Kind: "string", Value: value})
	}
	return items, nil
}

func (eval *evaluation) expandedReplacer(call *ast.CallExpr) (form, error) {
	if len(call.Args) != 1 {
		return form{}, fmt.Errorf("unsupported variadic replacer arguments")
	}
	ref, ok := eval.object(call.Args[0]).(*types.Var)
	if !ok || ref.Pkg() == nil || ref.Pkg().Path() != eval.pkg.path {
		return form{}, fmt.Errorf("expanded replacer requires a verified local initializer")
	}
	binding, err := eval.variable(ref)
	if err != nil {
		return form{}, err
	}
	_, init, err := eval.side.lookup(objectSymbol(ref))
	if err != nil {
		return form{}, err
	}
	list, ok := ast.Unparen(init.value.Rhs).(*ast.CompositeLit)
	if !ok || !types.Identical(eval.pkg.info.TypeOf(list), types.NewSlice(types.Typ[types.String])) {
		return form{}, fmt.Errorf("expanded replacer requires a literal []string initializer")
	}
	args, err := eval.replacementStrings(list.Elts)
	if err != nil {
		return form{}, err
	}
	return eval.constructorForm(call, replacerNew, append([]form{binding}, args...))
}

// A referenced slice or sentinel must retain its initialized value up to the
// read. This excludes unclassified calls and channel receives, but does not
// establish that the entire package schedule terminates successfully.
func (eval *evaluation) checkReadOnlyPrefix() error {
	for _, init := range eval.pkg.info.InitOrder[:eval.ordinal] {
		if !eval.readOnlyInitializer(init.Rhs) {
			return fmt.Errorf("unverified earlier initializer may modify a referenced package variable")
		}
	}
	return nil
}

func (eval *evaluation) readOnlyInitializer(expr ast.Expr) bool {
	safe := true
	ast.Inspect(expr, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			// A closure's body is not executed by constructing the closure.
			return false
		case *ast.CallExpr:
			safe = safe && eval.readOnlyCall(node)
		case *ast.UnaryExpr:
			safe = safe && node.Op != token.ARROW
		}
		return safe
	})
	return safe
}

func (eval *evaluation) readOnlyCall(call *ast.CallExpr) bool {
	for _, symbol := range []Symbol{errorNew, regexpCompile, replacerNew, templateMust, templateNew} {
		if eval.calledPackageFunction(call, symbol) {
			return true
		}
	}
	_, ok := eval.calledTemplateParse(call)
	return ok
}
