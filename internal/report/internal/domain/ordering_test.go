package domain

import (
	"reflect"
	"slices"
	"testing"

	"github.com/ben-ranford/lopper/internal/report/model"
)

func TestTopRuntimeSymbolsOrdersEqualCountsByRequestedName(t *testing.T) {
	items := []model.RuntimeSymbolUsage{
		{Symbol: "solo", Count: 1}, {Symbol: "beta", Count: 4}, {Symbol: "alpha", Count: 4},
		{Symbol: "large", Count: 5}, {Symbol: "middle", Count: 3}, {Symbol: "small", Count: 2},
	}
	top := TopRuntimeSymbols(items, func(left, right model.RuntimeSymbolUsage) bool { return left.Symbol < right.Symbol })
	var names []string
	for _, item := range top {
		names = append(names, item.Symbol)
	}
	if !slices.Equal(names, []string{"large", "alpha", "beta", "middle", "small"}) {
		t.Fatalf("expected descending counts with lexical ties and five entries, got %v", names)
	}
}

func TestSortByStringKeysPreservesIdenticalKeys(t *testing.T) {
	items := []string{"equal", "equal"}
	SortByStringKeys(items, func(value string) string { return value })
	if !slices.Equal(items, []string{"equal", "equal"}) {
		t.Fatalf("sorting changed identical values: %v", items)
	}
}

func TestSortByStringKeysPreservesLiteralLexicalOrder(t *testing.T) {
	items := [][2]string{{"b", "a"}, {"a", "z"}, {"a", "a"}, {" a", "z"}, {"a\x00", "a"}}
	SortByStringKeys(items, func(item [2]string) string { return item[0] }, func(item [2]string) string { return item[1] })
	want := [][2]string{{" a", "z"}, {"a", "a"}, {"a", "z"}, {"a\x00", "a"}, {"b", "a"}}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("literal key order = %#v, want %#v", items, want)
	}
}

func TestOrderingHelpersPreserveEmptySlices(t *testing.T) {
	for _, items := range [][]model.RuntimeSymbolUsage{nil, {}} {
		SortByStringKeys(items, func(item model.RuntimeSymbolUsage) string { return item.Module })
		got := TopRuntimeSymbols(items, func(_, _ model.RuntimeSymbolUsage) bool {
			t.Fatal("empty input must not compare items")
			return false
		})
		if !reflect.DeepEqual(got, items) {
			t.Fatalf("empty input changed shape: %#v -> %#v", items, got)
		}
	}
}
