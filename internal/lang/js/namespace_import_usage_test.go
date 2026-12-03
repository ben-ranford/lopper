package js

import (
	"maps"
	"testing"
)

func TestTypeScriptNamespaceImportUsage(t *testing.T) {
	cases := []struct {
		name   string
		source string
		counts map[string]int
		unused int
	}{
		{
			name: "shared exports",
			source: `
namespace N { export function run() { api.before(); } }
namespace N { export const api = require("library"); api.local(); }
namespace N { export function runAgain() { api.fetch(); } }
`,
			counts: map[string]int{"before": 1, "local": 1, "fetch": 1},
		},
		{
			name: "private names stay in their declarations",
			source: `
namespace N { var api = require("library"); api.local(); }
namespace N { export function run() { api.unrelated(); } }
`,
			counts: map[string]int{"local": 1},
		},
		{
			name: "private names shadow shared exports only in their declaration",
			source: `
namespace N { export const api = require("library"); }
namespace N { var api = fallback; api.unrelated(); }
namespace N { export function run() { api.fetch(); } }
`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "same name in distinct parent scopes",
			source: `
namespace First { namespace N { export const api = require("library"); } }
namespace First { namespace N { export function run() { api.unrelated(); } } }
namespace Second { namespace N { export function run() { api.unrelated(); } } }
`,
			unused: 1,
		},
		{
			name: "shared exported nested namespaces",
			source: `
namespace Outer { export namespace N { export var api = require("library"); } }
namespace Outer { export namespace N { export function run() { api.fetch(); } } }
`,
			counts: map[string]int{"fetch": 1},
		},
		{
			name: "invalid quoted namespace names cannot hide following bindings",
			source: `
const api = require("library");
namespace "first" { export const api = fallback; api.local(); }
namespace "second" { api.fromOuter(); }
api.fetch();
`,
			counts: map[string]int{"fromOuter": 1, "fetch": 1},
		},
		{
			name: "dotted and explicit nested namespaces share exports",
			source: `
namespace Outer {
  const privateAPI = require("library");
  export const outerAPI = require("library");
  export namespace Middle {
    export const middleAPI = require("library");
    export namespace Inner {
      export const api = require("library");
      privateAPI.local();
    }
  }
}
namespace Outer /* after the first segment */ . Middle.Inner {
  export const reverseAPI = require("library");
  api.fromDotted();
  outerAPI.fromOuter();
  middleAPI.fromMiddle();
  privateAPI.unrelated();
}
namespace Outer {
  export namespace Middle {
    export namespace Inner { reverseAPI.fromExplicit(); }
  }
  namespace Middle.Inner { api.unrelated(); }
}
namespace Other.Middle.Inner { api.unrelated(); }
`,
			counts: map[string]int{"local": 1, "fromDotted": 1, "fromOuter": 1, "fromMiddle": 1, "fromExplicit": 1},
		},
	}

	parser := newSourceParser()
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := []byte(test.source)
			tree, err := parser.Parse(t.Context(), "source.ts", source)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Close()
			if tree.RootNode().HasError() {
				t.Fatal("invalid TypeScript fixture")
			}

			file := analyzeFile(tree, source, "source.ts")
			usage := collectDependencyImportUsage(ScanResult{Files: []FileScan{file}}, "library")
			if !maps.Equal(usage.Counts, test.counts) || len(usage.UnusedImports) != test.unused {
				t.Errorf("usage counts = %#v and unused imports = %d, want %#v and %d", usage.Counts, len(usage.UnusedImports), test.counts, test.unused)
			}
		})
	}
}
