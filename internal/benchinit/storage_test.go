package benchinit

import (
	"errors"
	"go/importer"
	"slices"
	"testing"
)

func TestCompareRetainedBasicStorage(t *testing.T) {
	const src = "package fixture; var Text string; var Count int; var Assigned = 1"
	base := checked(t, "fixture", src, nil)
	head := checked(t, "fixture", src, nil)
	got, err := CompareRetainedBasicStorage(base, head)
	want := []StorageIdentity{{Symbol{"fixture", "Count"}, "int"}, {Symbol{"fixture", "Text"}, "string"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("retained storage = %+v, %v; want %+v", got, err, want)
	}
	for _, other := range []*Package{checked(t, "other", src, nil), checked(t, "fixture", src+"\n", nil)} {
		_, err := CompareRetainedBasicStorage(base, other)
		wantError(t, err, "identical selected sources")
	}
	for _, src := range []string{"package fixture; type Named int; var Count Named", "package fixture; var Slice []int", "package fixture; import \"unsafe\"; var Ptr unsafe.Pointer", "package fixture; import _ \"unsafe\"; var Count int"} {
		pkg := checked(t, "fixture", src, importer.Default())
		_, err := CompareRetainedBasicStorage(pkg, pkg)
		wantError(t, err, "unsupported retained storage")
	}
}

func TestCompareRetainedBasicStorageUsesBothCompilerTypes(t *testing.T) {
	const src = "package fixture; import \"dep\"; var Count dep.Counter"
	before := checked(t, "fixture", src, &fixtureImporter{fixtureDependency(t, "dep", "package dep; type Counter = int32")})
	after := checked(t, "fixture", src, &fixtureImporter{fixtureDependency(t, "dep", "package dep; type Counter = int64")})
	_, err := CompareRetainedBasicStorage(before, after)
	if !errors.Is(err, ErrHarnessChanged) {
		t.Fatalf("changed implicit storage type: %v", err)
	}
}
