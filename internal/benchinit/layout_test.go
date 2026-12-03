package benchinit

import (
	"errors"
	"testing"
)

func TestCompositeInitializersCompareNamedStorageLayouts(t *testing.T) {
	const prefix = "package fixture; "
	subject := []Pair{pair("fixture", "Values", "fixture", "Values")}
	for _, tc := range []struct{ name, before, after string }{
		{"array length", "type Data [1]int", "type Data [1000]int"},
		{"slice element", "type Data []int32", "type Data []int64"},
		{"map key", "type Key int32; type Data map[Key]int", "type Key uint32; type Data map[Key]int"},
		{"map value", "type Elem [2]int; type Data map[int]Elem", "type Elem [3]int; type Data map[int]Elem"},
		{"nested struct member", "type Count int; type Data struct { N Count }", "type Count uint64; type Data struct { N Count }"},
		{"recursive slice", "type Data []Data", "type Data []Data"},
		{"recursive map", "type Data map[string]Data", "type Data map[string]Data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := checked(t, "fixture", prefix+tc.before+"; var Values = Data{}", nil)
			after := checked(t, "fixture", prefix+tc.after+"; var Values = Data{}", nil)
			_, err := CompareForms([]*Package{before}, []*Package{after}, subject, nil)
			if tc.before == tc.after {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, ErrHarnessChanged) {
				t.Fatalf("changed %s layout: %v", tc.name, err)
			}
		})
	}
}

func TestInitializerComparesNamedScalarStorage(t *testing.T) {
	const suffix = "; var Values Data = 1"
	before := checked(t, "fixture", "package fixture; type Data uint8"+suffix, nil)
	after := checked(t, "fixture", "package fixture; type Data uint64"+suffix, nil)
	_, err := CompareForms([]*Package{before}, []*Package{after}, []Pair{pair("fixture", "Values", "fixture", "Values")}, nil)
	if !errors.Is(err, ErrHarnessChanged) {
		t.Fatalf("changed scalar storage: %v", err)
	}
}

func TestBoxedConstantIncludesNamedStorageLayout(t *testing.T) {
	const source = `package fixture
type Reading interface{}
type Units int32
const DefaultUnits Units = 12
var DefaultReading Reading = DefaultUnits
`
	pkg := checked(t, "fixture", source, nil)
	side := comparisonSide{packages: map[string]*Package{"fixture": pkg}}
	initializer, _, err := side.initializerForm(Symbol{Package: "fixture", Name: "DefaultReading"})
	if err != nil {
		t.Fatal(err)
	}
	if got := initializer.Children[0].Layouts["fixture.Units[]"]; got != "int32" {
		t.Fatalf("boxed Units layout = %q, want int32", got)
	}
}

func TestNamedStorageLayoutsRespectTypeAliasesInGenericArguments(t *testing.T) {
	const common = "package fixture; type Item struct{N int}; type Alias = Item; type Box[T any] struct{ Use func(T) }; "
	before := checked(t, "fixture", common+"var Values = Box[Alias]{}", nil)
	after := checked(t, "fixture", common+"var Values = Box[Item]{}", nil)
	_, err := CompareForms([]*Package{before}, []*Package{after}, []Pair{pair("fixture", "Values", "fixture", "Values")}, nil)
	if err != nil {
		t.Fatal(err)
	}
}
