package benchinit

import (
	"fmt"
	"go/types"
	"strconv"
	"strings"
)

func typeKey(typ types.Type) (string, error) {
	if typ == nil {
		return "", fmt.Errorf("missing Go type evidence")
	}
	switch typ := types.Unalias(typ).(type) {
	case *types.Basic:
		return typ.Name(), nil
	case *types.Named:
		return namedTypeKey(typ)
	case *types.Pointer:
		element, err := typeKey(typ.Elem())
		return "*" + element, err
	case *types.Slice:
		element, err := typeKey(typ.Elem())
		return "[]" + element, err
	case *types.Array:
		element, err := typeKey(typ.Elem())
		return "[" + strconv.FormatInt(typ.Len(), 10) + "]" + element, err
	case *types.Map:
		key, err := typeKey(typ.Key())
		if err != nil {
			return "", err
		}
		value, err := typeKey(typ.Elem())
		return "map[" + key + "]" + value, err
	case *types.Signature:
		return signatureKey(typ)
	case *types.Struct:
		return structTypeKey(typ)
	default:
		return "", fmt.Errorf("unsupported Go type %T", typ)
	}
}

func namedTypeKey(typ *types.Named) (string, error) {
	id := objectSymbol(typ.Obj())
	args := make([]string, typ.TypeArgs().Len())
	for i := range args {
		arg, err := typeKey(typ.TypeArgs().At(i))
		if err != nil {
			return "", err
		}
		args[i] = arg
	}
	return id.String() + "[" + strings.Join(args, ",") + "]", nil
}

func signatureKey(signature *types.Signature) (string, error) {
	if signature.Recv() != nil || signature.TypeParams().Len() != 0 {
		return "", fmt.Errorf("unsupported generic function or method value")
	}
	params, err := tupleKey(signature.Params())
	if err != nil {
		return "", err
	}
	results, err := tupleKey(signature.Results())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("func(%s)(%s)variadic=%t", params, results, signature.Variadic()), nil
}

func tupleKey(tuple *types.Tuple) (string, error) {
	keys := make([]string, tuple.Len())
	for i := range keys {
		key, err := typeKey(tuple.At(i).Type())
		if err != nil {
			return "", err
		}
		keys[i] = key
	}
	return strings.Join(keys, ","), nil
}

func structTypeKey(typ *types.Struct) (string, error) {
	keys := make([]string, typ.NumFields())
	for i := range keys {
		field := typ.Field(i)
		key, err := typeKey(field.Type())
		if err != nil {
			return "", err
		}
		name := field.Name()
		if !field.Exported() {
			symbol := objectSymbol(field)
			name = symbol.String()
		}
		keys[i] = fmt.Sprintf("%q:%s:%q:%t", name, key, typ.Tag(i), field.Embedded())
	}
	return "struct{" + strings.Join(keys, ";") + "}", nil
}

// namedStorageLayouts records definitions reached through composite storage.
// A qualified type name alone does not describe its backing Go type. Recording
// each definition once also handles recursive slices and maps.
func namedStorageLayouts(root types.Type) map[string]string {
	layouts := make(map[string]string)
	seen := make(map[types.Type]bool)
	pending := []types.Type{root}
	for len(pending) > 0 {
		typ := types.Unalias(pending[len(pending)-1])
		pending = pending[:len(pending)-1]
		if seen[typ] {
			continue
		}
		seen[typ] = true
		if named, ok := typ.(*types.Named); ok {
			layouts[storageLayoutKey(named)] = storageLayoutKey(named.Underlying())
		}
		switch shape := typ.Underlying().(type) {
		case *types.Array:
			pending = append(pending, shape.Elem())
		case *types.Slice:
			pending = append(pending, shape.Elem())
		case *types.Map:
			pending = append(pending, shape.Key(), shape.Elem())
		case *types.Struct:
			for field := range shape.Fields() {
				pending = append(pending, field.Type())
			}
		}
	}
	return layouts
}

// Use the same unaliased identities as initializer forms, including generic
// arguments and signature parameters. Opaque leaf types retain Go's complete
// qualified spelling (for example, the predeclared error interface).
func storageLayoutKey(typ types.Type) string {
	if key, err := typeKey(typ); err == nil {
		return key
	}
	return types.TypeString(typ, nil)
}
