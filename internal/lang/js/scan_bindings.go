package js

import (
	"maps"

	sitter "github.com/smacker/go-tree-sitter"
)

// A nil binding records a local declaration or an ambiguous redeclaration.
type scopeBindings map[string]*ImportBinding

type importScope struct {
	bindings         scopeBindings
	varScope         *importScope
	bareVars         map[string]struct{}
	namespaces       map[string]*importScope
	namespaceExports *importScope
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
	scope := outer
	kind := node.Type()
	if kind == "internal_module" && outer != nil {
		scope = ix.declareNamespace(node, namespaceDeclarationScope(node, outer))
	} else if outer == nil || createsImportScope(kind) {
		scope = &importScope{}
		if outer == nil || createsVarScope(node) {
			scope.varScope = scope
		} else {
			scope.varScope = outer.varScope
		}
		if kind == "statement_block" {
			if parent := node.Parent(); parent != nil && parent.Type() == "internal_module" {
				scope.namespaceExports = outer
			}
		}
	}

	declarationParent := outer
	if declarationParent == nil {
		declarationParent = scope
	}
	ix.declareNodeBindings(node, scope, declarationParent)
	outsideName := methodName(node)
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		childScope := scope
		if outsideName != nil && child.ID() == outsideName.ID() {
			childScope = declarationParent
		}
		ix.collectDeclarations(child, childScope)
	}
	if scope != outer && kind != "internal_module" {
		ix.recordScope(node.ID(), scope)
	}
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
	ix.finishBareVars(scope)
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
			ix.finishBareVars(scope)
			maps.Copy(bindings, scope.bindings)
		}
		if len(bindings) > 0 {
			ix.scopes[id] = bindings
		}
	}
}

func (ix *importScopeIndex) finishBareVars(scope *importScope) {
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

func (ix *importScopeIndex) declareNodeBindings(node *sitter.Node, scope, outer *importScope) {
	switch node.Type() {
	case "import_statement":
		for name, binding := range ix.declarations[node.ID()] {
			ix.declare(scope, name, binding)
		}
	case "variable_declarator":
		ix.declareVariable(node, scope)
	case "function_declaration", "generator_function_declaration":
		ix.declarePattern(namespaceDeclarationScope(node, outer), node.ChildByFieldName("name"), nil)
	case "class_declaration", "abstract_class_declaration", "enum_declaration":
		ix.declarePattern(namespaceDeclarationScope(node, scope), node.ChildByFieldName("name"), nil)
	case "function_expression", "generator_function", "class":
		ix.declarePattern(scope, node.ChildByFieldName("name"), nil)
	case "formal_parameters":
		if parent := node.Parent(); parent != nil && isFunctionScope(parent.Type()) {
			ix.declarePattern(scope, node, nil)
		}
	case "arrow_function", "catch_clause":
		ix.declarePattern(scope, node.ChildByFieldName("parameter"), nil)
	case "for_in_statement":
		if kind := node.ChildByFieldName("kind"); kind != nil {
			if kind.Type() == "var" {
				scope = scope.varScope
			}
			ix.declarePattern(scope, node.ChildByFieldName("left"), nil)
		}
	}
}

func (ix *importScopeIndex) declareVariable(node *sitter.Node, scope *importScope) {
	name := node.ChildByFieldName("name")
	parent := node.Parent()
	scope = namespaceDeclarationScope(parent, scope)
	if parent != nil && parent.Type() == "variable_declaration" {
		scope = scope.varScope
		if name != nil && name.Type() == "identifier" && node.ChildByFieldName("value") == nil {
			// A bare var shadows outer scopes but never writes to a binding in its own scope.
			local := nodeText(name, ix.content)
			if _, relevant := ix.names[local]; relevant {
				if scope.bareVars == nil {
					scope.bareVars = make(map[string]struct{})
				}
				scope.bareVars[local] = struct{}{}
			}
			return
		}
	}
	ix.declarePattern(scope, name, ix.declarations[node.ID()])
}

func (ix *importScopeIndex) declarePattern(scope *importScope, node *sitter.Node, imports scopeBindings) {
	if node == nil {
		return
	}
	switch node.Type() {
	case "identifier", "type_identifier", "shorthand_property_identifier_pattern":
		name := nodeText(node, ix.content)
		ix.declare(scope, name, imports[name])
	case "assignment_pattern", "object_assignment_pattern":
		ix.declarePattern(scope, node.ChildByFieldName("left"), imports)
	case "pair_pattern":
		ix.declarePattern(scope, node.ChildByFieldName("value"), imports)
	case "required_parameter", "optional_parameter":
		ix.declarePattern(scope, node.ChildByFieldName("pattern"), imports)
	case "array_pattern", "object_pattern", "rest_pattern", "formal_parameters":
		for i := 0; i < int(node.NamedChildCount()); i++ {
			ix.declarePattern(scope, node.NamedChild(i), imports)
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

func (b activeImportBindings) lookup(name string) *ImportBinding {
	stack := b[name]
	if len(stack) == 0 {
		return nil
	}
	return stack[len(stack)-1]
}

// Walk scopes in syntax order with a stack for each imported name. References
// resolve in constant time, including those inside deeply nested blocks.
func walkImportScopes(node *sitter.Node, scopes map[uintptr]scopeBindings, active activeImportBindings, visit func(*sitter.Node)) {
	outsideName := methodName(node)
	if outsideName != nil {
		walkImportScopes(outsideName, scopes, active, visit)
	}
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
		if skipName == nil || child.ID() != skipName.ID() {
			walkImportScopes(child, scopes, active, visit)
		}
	}
	for name := range local {
		stack := active[name]
		active[name] = stack[:len(stack)-1]
	}
}
