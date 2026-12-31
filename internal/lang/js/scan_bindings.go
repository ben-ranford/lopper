package js

import (
	"maps"

	sitter "github.com/smacker/go-tree-sitter"
)

// A nil binding records a local declaration or an ambiguous redeclaration.
type scopeBindings map[string]*ImportBinding

type importScope struct {
	id               uintptr
	bindings         scopeBindings
	varScope         *importScope
	bareVars         map[string]struct{}
	hoistedFunctions map[string]struct{}
	varImportEnds    map[string]uint32
	catchParameter   *catchParameter
	namespaces       map[string]*importScope
	namespaceExports *importScope
}

type catchParameter struct {
	name     string
	scope    *importScope
	outer    *catchParameter
	assigned bool
}

type importScopeIndex struct {
	content         []byte
	names           map[string]struct{}
	declarations    map[uintptr]scopeBindings
	scopes          map[uintptr]scopeBindings
	namespaceScopes map[uintptr][]*importScope
}

func indexImportScopes(root *sitter.Node, content []byte, imports []ImportBinding) map[uintptr]scopeBindings {
	index := importScopeIndex{
		content:         content,
		names:           make(map[string]struct{}),
		declarations:    make(map[uintptr]scopeBindings),
		scopes:          make(map[uintptr]scopeBindings),
		namespaceScopes: make(map[uintptr][]*importScope),
	}
	for i := range imports {
		binding := &imports[i]
		if binding.LocalName == "" {
			continue
		}
		index.names[binding.LocalName] = struct{}{}
		owners := index.declarations[binding.declarationID]
		if owners == nil {
			owners = make(scopeBindings)
			index.declarations[binding.declarationID] = owners
		}
		owners.declare(binding.LocalName, binding)
	}
	if len(index.names) > 0 {
		index.collectDeclarations(root, nil)
	}
	index.recordNamespaceScopes()
	return index.scopes
}

func (b scopeBindings) declare(name string, binding *ImportBinding) {
	if _, duplicate := b[name]; duplicate {
		binding = nil
	}
	b[name] = binding
}

func (ix *importScopeIndex) collectDeclarations(node *sitter.Node, outer *importScope) {
	scope := ix.scopeForNode(node, outer)
	declarationParent := outer
	if declarationParent == nil {
		declarationParent = scope
	}
	ix.declareNodeBindings(node, scope, declarationParent)
	outsideName := methodName(node)
	walkOuterMethodDecorators(node, func(decorator *sitter.Node) {
		ix.collectDeclarations(decorator, declarationParent)
	})
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		if isOuterMethodDecorator(child) {
			continue
		}
		childScope := scope
		if outsideName != nil && child.ID() == outsideName.ID() {
			childScope = declarationParent
		}
		ix.collectDeclarations(child, childScope)
	}
	if scope != outer && node.Type() != "internal_module" {
		ix.recordScope(node.ID(), scope)
	}
}

func (ix *importScopeIndex) scopeForNode(node *sitter.Node, outer *importScope) *importScope {
	kind := node.Type()
	if kind == "internal_module" && outer != nil {
		return ix.declareNamespace(node, namespaceDeclarationScope(node, outer))
	}
	if outer != nil && !createsImportScope(kind) {
		return outer
	}

	scope := &importScope{id: node.ID()}
	if outer == nil || createsVarScope(node) {
		scope.varScope = scope
	} else {
		scope.varScope = outer.varScope
		scope.catchParameter = outer.catchParameter
	}
	if kind == "statement_block" {
		if parent := node.Parent(); parent != nil && parent.Type() == "internal_module" {
			scope.namespaceExports = outer
		}
	}
	return scope
}

func (ix *importScopeIndex) declareNamespace(node *sitter.Node, owner *importScope) *importScope {
	parts := namespaceNameParts(node.ChildByFieldName("name"), nil)
	path := make([]*importScope, 0, len(parts))
	for _, part := range parts {
		key := nodeText(part, ix.content)
		ix.declare(owner, key, nil)
		if owner.namespaces == nil {
			owner.namespaces = make(map[string]*importScope)
		}
		scope := owner.namespaces[key]
		if scope == nil {
			scope = &importScope{}
			scope.varScope = scope
			owner.namespaces[key] = scope
		}
		path = append(path, scope)
		owner = scope
	}
	if len(path) == 0 {
		scope := &importScope{}
		scope.varScope = scope
		path = append(path, scope)
	}
	ix.namespaceScopes[node.ID()] = path
	return path[len(path)-1]
}

func namespaceNameParts(node *sitter.Node, parts []*sitter.Node) []*sitter.Node {
	if node == nil {
		return parts
	}
	switch node.Type() {
	case "nested_identifier", "member_expression":
		parts = namespaceNameParts(node.ChildByFieldName("object"), parts)
		return namespaceNameParts(node.ChildByFieldName("property"), parts)
	case "identifier", "property_identifier":
		return append(parts, node)
	}
	return parts
}

func namespaceDeclarationScope(node *sitter.Node, scope *importScope) *importScope {
	if scope.namespaceExports != nil && node != nil {
		if parent := node.Parent(); parent != nil && parent.Type() == "export_statement" {
			return scope.namespaceExports
		}
	}
	return scope
}

func (ix *importScopeIndex) recordScope(id uintptr, scope *importScope) {
	ix.finishVarDeclarations(scope)
	if len(scope.bindings) > 0 {
		ix.scopes[id] = scope.bindings
	}
}

func (ix *importScopeIndex) recordNamespaceScopes() {
	// Record namespace exports after all declarations have contributed to them.
	for id, path := range ix.namespaceScopes {
		if len(path) == 1 {
			ix.recordScope(id, path[0])
			continue
		}
		// Dotted declarations look up names from the innermost namespace first.
		bindings := make(scopeBindings)
		for _, scope := range path {
			ix.finishVarDeclarations(scope)
			maps.Copy(bindings, scope.bindings)
		}
		if len(bindings) > 0 {
			ix.scopes[id] = bindings
		}
	}
}

func (ix *importScopeIndex) finishVarDeclarations(scope *importScope) {
	for name := range scope.hoistedFunctions {
		binding := scope.bindings[name]
		initializerEnd := scope.varImportEnds[name]
		if binding == nil || initializerEnd == 0 {
			ix.declare(scope, name, nil)
			continue
		}
		// The initializer overwrites the hoisted function in this binding.
		activated := *binding
		activated.initializerEnd = initializerEnd
		activated.initializerScope = scope.id
		scope.bindings[name] = &activated
	}
	scope.hoistedFunctions = nil
	scope.varImportEnds = nil
	for name := range scope.bareVars {
		if _, declared := scope.bindings[name]; !declared {
			ix.declare(scope, name, nil)
		}
	}
	scope.bareVars = nil
}

func createsImportScope(kind string) bool {
	switch kind {
	case "program", "statement_block", "for_statement", "for_in_statement", "switch_body", "catch_clause",
		"class", "class_static_block":
		return true
	default:
		return isFunctionScope(kind)
	}
}

func isFunctionScope(kind string) bool {
	switch kind {
	case "function_declaration", "generator_function_declaration", "function_expression", "generator_function",
		"arrow_function", "method_definition":
		return true
	}
	return false
}

func createsVarScope(node *sitter.Node) bool {
	switch node.Type() {
	case "program", "class_static_block":
		return true
	case "statement_block":
		parent := node.Parent()
		// Function-body variables stay outside parameter initializers. Namespace-body variables stay private.
		return parent != nil && (isFunctionScope(parent.Type()) || parent.Type() == "internal_module")
	}
	return false
}

func methodName(node *sitter.Node) *sitter.Node {
	// The computed method name resolves in the surrounding lexical scope.
	if node.Type() == "method_definition" {
		return node.ChildByFieldName("name")
	}
	return nil
}

func walkOuterMethodDecorators(node *sitter.Node, visit func(*sitter.Node)) {
	if node.Type() != "method_definition" {
		return
	}
	// JavaScript attaches method decorators to the method itself.
	for i := 0; i < int(node.NamedChildCount()); i++ {
		if child := node.NamedChild(i); child.Type() == "decorator" {
			visit(child)
		}
	}
	parameters := node.ChildByFieldName("parameters")
	if parameters == nil {
		return
	}
	// TypeScript parameter decorators resolve in the method's enclosing scope.
	for i := 0; i < int(parameters.NamedChildCount()); i++ {
		parameter := parameters.NamedChild(i)
		for j := 0; j < int(parameter.NamedChildCount()); j++ {
			if child := parameter.NamedChild(j); child.Type() == "decorator" {
				visit(child)
			}
		}
	}
}

func isOuterMethodDecorator(node *sitter.Node) bool {
	if node.Type() != "decorator" {
		return false
	}
	parent := node.Parent()
	if parent == nil {
		return false
	}
	switch parent.Type() {
	case "method_definition":
		return true
	case "required_parameter", "optional_parameter":
		parameters := parent.Parent()
		if parameters != nil && parameters.Type() == "formal_parameters" {
			method := parameters.Parent()
			return method != nil && method.Type() == "method_definition"
		}
	}
	return false
}

func (ix *importScopeIndex) declareNodeBindings(node *sitter.Node, scope, outer *importScope) {
	switch node.Type() {
	case "import_statement":
		for name, binding := range ix.declarations[node.ID()] {
			ix.declare(scope, name, binding)
		}
	case "variable_declarator":
		ix.declareVariable(node, scope)
	case "function_declaration", "generator_function_declaration":
		ix.declareFunction(node, outer)
	case "class_declaration", "abstract_class_declaration", "enum_declaration":
		ix.declarePattern(namespaceDeclarationScope(node, scope), node.ChildByFieldName("name"), nil)
	case "function_expression", "generator_function", "class":
		ix.declarePattern(scope, node.ChildByFieldName("name"), nil)
	case "formal_parameters":
		if parent := node.Parent(); parent != nil && isFunctionScope(parent.Type()) {
			ix.declarePattern(scope, node, nil)
		}
	case "arrow_function":
		ix.declarePattern(scope, node.ChildByFieldName("parameter"), nil)
	case "catch_clause":
		ix.declareCatchParameter(scope, node.ChildByFieldName("parameter"))
	case "for_in_statement":
		if kind := node.ChildByFieldName("kind"); kind != nil {
			left := node.ChildByFieldName("left")
			if kind.Type() == "var" {
				ix.declareVarPattern(scope, left, nil, true)
			} else {
				ix.declarePattern(scope, left, nil)
			}
		}
	}
}

func (ix *importScopeIndex) declareFunction(node *sitter.Node, outer *importScope) {
	name := node.ChildByFieldName("name")
	if !isDirectVarScopeFunction(node.Parent()) {
		ix.declarePattern(namespaceDeclarationScope(node, outer), name, nil)
		return
	}
	if name == nil {
		return
	}
	local := nodeText(name, ix.content)
	if _, relevant := ix.names[local]; !relevant {
		return
	}
	if outer.hoistedFunctions == nil {
		outer.hoistedFunctions = make(map[string]struct{})
	}
	outer.hoistedFunctions[local] = struct{}{}
}

func isDirectVarScopeFunction(parent *sitter.Node) bool {
	if parent == nil {
		return false
	}
	switch parent.Type() {
	case "program":
		return true
	case "statement_block":
		owner := parent.Parent()
		return owner != nil && isFunctionScope(owner.Type())
	default:
		return false
	}
}

func (ix *importScopeIndex) declareCatchParameter(scope *importScope, parameter *sitter.Node) {
	ix.declarePattern(scope, parameter, nil)
	if parameter == nil || parameter.Type() != "identifier" {
		return
	}
	name := nodeText(parameter, ix.content)
	if _, relevant := ix.names[name]; relevant {
		scope.catchParameter = &catchParameter{name: name, scope: scope, outer: scope.catchParameter}
	}
}

func (ix *importScopeIndex) declareVariable(node *sitter.Node, scope *importScope) {
	name := node.ChildByFieldName("name")
	parent := node.Parent()
	scope = namespaceDeclarationScope(parent, scope)
	imports := ix.declarations[node.ID()]
	if parent != nil && parent.Type() == "variable_declaration" {
		ix.declareVarPattern(scope, name, imports, node.ChildByFieldName("value") != nil)
		return
	}
	ix.declarePattern(scope, name, imports)
}

func (ix *importScopeIndex) declareVarPattern(scope *importScope, node *sitter.Node, imports scopeBindings, writes bool) {
	varScope := scope.varScope
	walkBindingPattern(node, func(identifier *sitter.Node) {
		name := nodeText(identifier, ix.content)
		if _, relevant := ix.names[name]; !relevant {
			return
		}
		binding := imports[name]
		if writes && !scope.assignCatchParameter(name, binding) {
			ix.declare(varScope, name, binding)
			if binding != nil {
				if varScope.varImportEnds == nil {
					varScope.varImportEnds = make(map[string]uint32)
				}
				varScope.varImportEnds[name] = node.Parent().EndByte()
			}
			return
		}
		// The var still hoists when its initializer writes to a catch parameter.
		if varScope.bareVars == nil {
			varScope.bareVars = make(map[string]struct{})
		}
		varScope.bareVars[name] = struct{}{}
	})
}

func (s *importScope) assignCatchParameter(name string, binding *ImportBinding) bool {
	for parameter := s.catchParameter; parameter != nil; parameter = parameter.outer {
		if parameter.name != name {
			continue
		}
		if parameter.assigned {
			binding = nil
		}
		parameter.scope.bindings[name] = binding
		parameter.assigned = true
		return true
	}
	return false
}

func (ix *importScopeIndex) declarePattern(scope *importScope, node *sitter.Node, imports scopeBindings) {
	walkBindingPattern(node, func(identifier *sitter.Node) {
		name := nodeText(identifier, ix.content)
		ix.declare(scope, name, imports[name])
	})
}

func walkBindingPattern(node *sitter.Node, visit func(*sitter.Node)) {
	if node == nil {
		return
	}
	switch node.Type() {
	case "identifier", "type_identifier", "shorthand_property_identifier_pattern":
		visit(node)
	case "assignment_pattern", "object_assignment_pattern":
		walkBindingPattern(node.ChildByFieldName("left"), visit)
	case "pair_pattern":
		walkBindingPattern(node.ChildByFieldName("value"), visit)
	case "required_parameter", "optional_parameter":
		walkBindingPattern(node.ChildByFieldName("pattern"), visit)
	case "array_pattern", "object_pattern", "rest_pattern", "formal_parameters":
		for i := 0; i < int(node.NamedChildCount()); i++ {
			walkBindingPattern(node.NamedChild(i), visit)
		}
	}
}

func (ix *importScopeIndex) declare(scope *importScope, name string, binding *ImportBinding) {
	if _, relevant := ix.names[name]; !relevant {
		return
	}
	if scope.bindings == nil {
		scope.bindings = make(scopeBindings)
	}
	scope.bindings.declare(name, binding)
}

type activeImportBindings map[string][]*ImportBinding

func (b activeImportBindings) lookup(name string, node *sitter.Node) *ImportBinding {
	stack := b[name]
	if len(stack) == 0 {
		return nil
	}
	binding := stack[len(stack)-1]
	if binding == nil || (binding.initializerEnd != 0 && readPrecedesInitializer(node, binding)) {
		return nil
	}
	return binding
}

func readPrecedesInitializer(node *sitter.Node, binding *ImportBinding) bool {
	if node.StartByte() >= binding.initializerEnd {
		return false
	}

	decorator := false
	child := node
	for parent := node.Parent(); parent != nil && parent.ID() != binding.initializerScope; parent = parent.Parent() {
		if deferredInstanceFieldValue(parent, child) {
			return false
		}
		decorator = decorator || isOuterMethodDecorator(child)
		if isFunctionScope(parent.Type()) {
			name := methodName(parent)
			computedName := name != nil && name.ID() == child.ID()
			if !computedName && !decorator && deferredFunctionRead(parent, child) {
				// A deferred body may run after the initializer.
				return false
			}
			decorator = false
		}
		child = parent
	}
	return true
}

func deferredInstanceFieldValue(field, child *sitter.Node) bool {
	switch field.Type() {
	case "field_definition", "public_field_definition":
	default:
		return false
	}
	value := field.ChildByFieldName("value")
	if value == nil || value.ID() != child.ID() {
		return false
	}
	for i := 0; i < int(field.ChildCount()); i++ {
		if field.Child(i).Type() == "static" {
			return false
		}
	}
	body := field.Parent()
	if body == nil || body.Type() != "class_body" {
		return false
	}
	call := directInvocation(body.Parent())
	return call == nil || call.Type() != "new_expression"
}

func deferredFunctionRead(function, child *sitter.Node) bool {
	if function.Type() == "generator_function" && child.Type() == "statement_block" {
		// Parameters run on invocation. The body waits for iteration.
		return true
	}
	return directInvocation(function) == nil
}

func directInvocation(expression *sitter.Node) *sitter.Node {
	if expression == nil {
		return nil
	}
	parent := expression.Parent()
	for parent != nil && parent.Type() == "parenthesized_expression" {
		expression, parent = parent, parent.Parent()
	}
	if parent == nil {
		return nil
	}
	var callee *sitter.Node
	switch parent.Type() {
	case "call_expression":
		callee = parent.ChildByFieldName("function")
	case "new_expression":
		callee = parent.ChildByFieldName("constructor")
	}
	if callee != nil && callee.ID() == expression.ID() {
		return parent
	}
	return nil
}

// Walk scopes in syntax order with a stack for each imported name. References
// use the current binding, with an execution-scope check before hoisted overwrites.
func walkImportScopes(node *sitter.Node, scopes map[uintptr]scopeBindings, active activeImportBindings, visit func(*sitter.Node)) {
	outsideName := methodName(node)
	if outsideName != nil {
		walkImportScopes(outsideName, scopes, active, visit)
	}
	walkOuterMethodDecorators(node, func(decorator *sitter.Node) {
		walkImportScopes(decorator, scopes, active, visit)
	})
	skipName := outsideName
	if node.Type() == "internal_module" {
		// A dotted namespace name declares namespaces.
		skipName = node.ChildByFieldName("name")
	}

	local := scopes[node.ID()]
	for name, binding := range local {
		active[name] = append(active[name], binding)
	}
	visit(node)
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		if (skipName == nil || child.ID() != skipName.ID()) && !isOuterMethodDecorator(child) {
			walkImportScopes(child, scopes, active, visit)
		}
	}
	for name := range local {
		stack := active[name]
		active[name] = stack[:len(stack)-1]
	}
}
