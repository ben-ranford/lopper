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
