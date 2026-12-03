package js

import (
	sitter "github.com/smacker/go-tree-sitter"

	"github.com/ben-ranford/lopper/internal/report"
)

type importBindingUsage struct {
	direct      int
	namedObject int
	namespace   map[string]int
}

func collectIdentifierUsage(tree *sitter.Tree, content []byte) map[string]int {
	file := FileScan{IdentifierUsage: make(map[string]int)}
	walkNode(tree.RootNode(), func(node *sitter.Node) {
		if node.Type() == "identifier" {
			file.recordIdentifierUsage(node, content, nil)
		}
	})
	return file.IdentifierUsage
}

func collectImportUsage(tree *sitter.Tree, content []byte, file *FileScan) {
	file.IdentifierUsage = make(map[string]int)
	file.NamespaceUsage = make(map[string]map[string]int)
	file.importUsageByLocation = make(map[report.Location]importBindingUsage)

	root := tree.RootNode()
	scopes := indexImportScopes(root, content, file.Imports)
	active := make(activeImportBindings)
	var references []NamespaceReference
	walkImportScopes(root, scopes, active, func(node *sitter.Node) {
		if node.Type() == "identifier" {
			file.recordIdentifierUsage(node, content, active)
		}
		references = references[:0]
		addNamespaceReferences(node, content, &references)
		for _, ref := range references {
			file.recordNamespaceUsage(ref, active.lookup(ref.Local, node.StartByte()))
		}
	})
}

func (f *FileScan) recordIdentifierUsage(node *sitter.Node, content []byte, active activeImportBindings) {
	name := nodeText(node, content)
	if name == "" {
		return
	}
	direct := isIdentifierUsage(node)
	if direct {
		f.IdentifierUsage[name]++
	}
	binding := active.lookup(name, node.StartByte())
	if binding == nil {
		return
	}
	usage := f.importUsageByLocation[binding.Location]
	switch {
	case direct:
		usage.direct++
	case binding.moduleScope && (isStaticObjectDestructureValueUsage(node) || isMemberObjectIdentifier(node)):
		usage.namedObject++
	default:
		return
	}
	f.importUsageByLocation[binding.Location] = usage
}

func (f *FileScan) recordNamespaceUsage(ref NamespaceReference, binding *ImportBinding) {
	addNamespaceUsage(f.NamespaceUsage, ref)
	if binding == nil || binding.Kind == ImportNamed {
		return
	}
	usage := f.importUsageByLocation[binding.Location]
	if usage.namespace == nil {
		usage.namespace = make(map[string]int)
	}
	usage.namespace[ref.Property] += ref.Count
	f.importUsageByLocation[binding.Location] = usage
}

// Keep static object and member use attribution to named bindings declared in
// direct module scope, including the supported CommonJS declaration forms.
func isDirectModuleScope(node *sitter.Node) bool {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Type() {
		case "program":
			return true
		case "import_specifier", "named_imports", "import_clause", "import_statement",
			"pair_pattern", "object_pattern", "variable_declarator", "lexical_declaration",
			"variable_declaration", "export_statement", "assignment_expression",
			"parenthesized_expression", "expression_statement", "call_expression", "arguments":
			continue
		default:
			return false
		}
	}
	return false
}

func isMemberObjectIdentifier(node *sitter.Node) bool {
	parent := node.Parent()
	if parent == nil || (parent.Type() != "member_expression" && parent.Type() != "subscript_expression") {
		return false
	}
	object := parent.ChildByFieldName("object")
	return object != nil && object.ID() == node.ID()
}

func addNamespaceUsage(counts map[string]map[string]int, ref NamespaceReference) {
	entry := counts[ref.Local]
	if entry == nil {
		entry = make(map[string]int)
		counts[ref.Local] = entry
	}
	entry[ref.Property] += ref.Count
}

func isIdentifierUsage(node *sitter.Node) bool {
	parent := node.Parent()
	if parent == nil {
		return false
	}
	if isStaticObjectDestructureValueUsage(node) {
		return false
	}

	switch parent.Type() {
	case "import_specifier", "import_clause", "namespace_import", "named_imports", "import_statement":
		return false
	case "variable_declarator", "function_declaration", "class_declaration":
		nameNode := parent.ChildByFieldName("name")
		return nameNode == nil || nameNode.ID() != node.ID()
	case "catch_clause":
		parameter := parent.ChildByFieldName("parameter")
		return parameter == nil || parameter.ID() != node.ID()
	case "required_parameter", "optional_parameter":
		value := parent.ChildByFieldName("value")
		return value != nil && value.ID() == node.ID()
	case "formal_parameters", "rest_parameter":
		return false
	case "shorthand_property_identifier_pattern", "property_identifier":
		return false
	case "pair_pattern", "object_pattern", "array_pattern":
		return false
	case "member_expression", "subscript_expression":
		// The object side (e.g. `util` in `util.map`) is tracked via namespace
		// property access, so only non-object identifiers count as direct usage.
		objectNode := parent.ChildByFieldName("object")
		if objectNode != nil && objectNode.ID() == node.ID() {
			return false
		}
		return true
	default:
		return true
	}
}

func isStaticObjectDestructureValueUsage(node *sitter.Node) bool {
	expr := node
	parent := expr.Parent()
	for parent != nil && parent.Type() == "parenthesized_expression" {
		expr = parent
		parent = expr.Parent()
	}
	if parent == nil {
		return false
	}

	var pattern, value *sitter.Node
	switch parent.Type() {
	case "variable_declarator":
		pattern = parent.ChildByFieldName("name")
		value = parent.ChildByFieldName("value")
	case "assignment_expression":
		pattern = parent.ChildByFieldName("left")
		value = parent.ChildByFieldName("right")
	default:
		return false
	}

	if value == nil || value.ID() != expr.ID() {
		return false
	}

	return hasOnlyStaticObjectPatternProperties(pattern)
}

func hasOnlyStaticObjectPatternProperties(pattern *sitter.Node) bool {
	if pattern == nil || pattern.Type() != "object_pattern" || pattern.NamedChildCount() == 0 {
		return false
	}

	for i := 0; i < int(pattern.NamedChildCount()); i++ {
		if !isStaticObjectPatternProperty(pattern.NamedChild(i)) {
			return false
		}
	}

	return true
}

func isStaticObjectPatternProperty(node *sitter.Node) bool {
	if node == nil {
		return false
	}

	switch node.Type() {
	case "shorthand_property_identifier_pattern", "property_identifier", "object_assignment_pattern":
		return true
	case "pair_pattern":
		key := node.ChildByFieldName("key")
		if key == nil {
			return false
		}
		switch key.Type() {
		case "property_identifier", "identifier", "string":
			return true
		}
	}

	return false
}
