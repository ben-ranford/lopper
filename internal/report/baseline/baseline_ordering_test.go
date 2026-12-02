package baseline

import (
	"reflect"
	"testing"

	"github.com/ben-ranford/lopper/internal/report/model"
)

func TestSingletonDependencyInstancesPreservesKeys(t *testing.T) {
	dep := model.DependencyReport{Language: "go", Name: "package"}
	input := map[string]model.DependencyReport{"caller-supplied identity": dep, "another instance": dep}
	got := singletonDependencyInstances(input)
	for key, want := range input {
		if !reflect.DeepEqual(got[key], []model.DependencyReport{want}) {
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
