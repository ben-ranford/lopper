package report

import (
	"reflect"
	"testing"
)

func TestSingletonDependencyInstancesPreservesKeys(t *testing.T) {
	dep := DependencyReport{Language: "go", Name: "package"}
	input := map[string]DependencyReport{"caller-supplied identity": dep, "another instance": dep}
	got := singletonDependencyInstances(input)
	for key, want := range input {
		if !reflect.DeepEqual(got[key], []DependencyReport{want}) {
			t.Fatalf("instance %q = %#v, want %#v", key, got[key], want)
		}
	}
	got["caller-supplied identity"][0].Name = "changed"
	if input["caller-supplied identity"].Name != dep.Name {
		t.Fatal("instance conversion modified the original map")
	}
	if got := singletonDependencyInstances(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil dependencies must produce an empty map, got %#v", got)
	}
}
