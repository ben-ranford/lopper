package swift

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/language"
	"github.com/ben-ranford/lopper/internal/report"
	"github.com/ben-ranford/lopper/internal/testutil"
)

const missingSwiftCatalogSuffix = " not found"

func TestSwiftAdapterDetectWithNestedPackageRoots(t *testing.T) {
	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, packageManifestName), "// root package\n")
	testutil.MustWriteFile(t, filepath.Join(repo, "Sources", "App", swiftMainFileName), "import Foundation\n")
	testutil.MustWriteFile(t, filepath.Join(repo, "Packages", "Feature", packageManifestName), "// nested package\n")

	detection, err := NewAdapter().DetectWithConfidence(context.Background(), repo)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if !detection.Matched {
		t.Fatalf("expected swift detection to match")
	}
	if detection.Confidence <= 0 {
		t.Fatalf("expected positive confidence, got %d", detection.Confidence)
	}
	if !slices.Contains(detection.Roots, repo) {
		t.Fatalf("expected repo root in detection roots, got %#v", detection.Roots)
	}
	nested := filepath.Join(repo, "Packages", "Feature")
	if !slices.Contains(detection.Roots, nested) {
		t.Fatalf("expected nested package root in detection roots, got %#v", detection.Roots)
	}
}

func TestSwiftAdapterAnalyseDependencyAndTopN(t *testing.T) {
	repo := t.TempDir()
	dependencies := []swiftFixtureDependency{
		alamofireFixtureDependency(),
		swiftNIOFixtureDependency(),
	}
	mainContent := `import Alamofire
import struct NIO.ByteBuffer
func run() {
  _ = Session.default
  _ = ByteBufferAllocator().buffer(capacity: 8)
}`
	writeSwiftDemoPackage(t, repo, dependencies, mainContent)

	adapter := NewAdapter()
	depReport := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: "alamofire"})
	if depReport.Language != swiftAdapterID {
		t.Fatalf("expected swift language, got %q", depReport.Language)
	}
	if depReport.TotalExportsCount == 0 {
		t.Fatalf("expected mapped import signals for alamofire, got %#v", depReport)
	}

	topReport, err := adapter.Analyse(context.Background(), language.Request{RepoPath: repo, TopN: 10})
	if err != nil {
		t.Fatalf("analyse topN: %v", err)
	}
	names := make([]string, 0, len(topReport.Dependencies))
	for _, dep := range topReport.Dependencies {
		names = append(names, dep.Name)
	}
	if !slices.Contains(names, "alamofire") {
		t.Fatalf("expected alamofire in topN output, got %#v", names)
	}
	if !slices.Contains(names, swiftNIOID) {
		t.Fatalf("expected %s in topN output, got %#v", swiftNIOID, names)
	}
}

func TestSwiftAdapterCountsUnqualifiedSingleDependencyUsage(t *testing.T) {
	dependencies := []swiftFixtureDependency{alamofireFixtureDependency()}
	mainContent := `import Alamofire
func run() {
  _ = Session.default
}`
	reportData := analyseSwiftDependencyUsage(t, dependencies, mainContent)
	if reportData.UsedExportsCount < 1 {
		t.Fatalf("expected unqualified usage to count as used, got %#v", reportData)
	}
}

func TestSwiftAdapterDoesNotAttributeAmbiguousUnqualifiedUsage(t *testing.T) {
	dependencies := []swiftFixtureDependency{
		alamofireFixtureDependency(),
		{identity: "kingfisher", url: "https://github.com/onevcat/Kingfisher.git", version: "7.9.0", productName: "Kingfisher"},
	}
	mainContent := `import Alamofire
import Kingfisher
func run() {
  _ = Session.default
}`
	reportData := analyseSwiftDependencyUsage(t, dependencies, mainContent)
	if reportData.UsedExportsCount != 0 {
		t.Fatalf("expected ambiguous unqualified usage to remain unattributed, got %#v", reportData)
	}
}

func TestSwiftAdapterDoesNotCountLocalTypeUsageAsDependencyUsage(t *testing.T) {
	dependencies := []swiftFixtureDependency{alamofireFixtureDependency()}
	mainContent := `import Alamofire
struct LocalThing {
  let id: String
}
func run() {
  let thing = LocalThing(id: "1")
  _ = thing.id
}`
	reportData := analyseSwiftDependencyUsage(t, dependencies, mainContent)
	if reportData.UsedExportsCount != 0 {
		t.Fatalf("expected local-only symbols to not count as dependency usage, got %#v", reportData)
	}
}

func TestSwiftAdapterDoesNotCountCrossFileLocalTypeUsageAsDependencyUsage(t *testing.T) {
	repo := t.TempDir()
	writeSwiftDemoPackage(t, repo, []swiftFixtureDependency{swiftNIOFixtureDependency()}, `import NIO
func render(_ model: SharedModel) {
  print(model)
}
func buildModel() -> SharedModel {
  SharedModel()
}`)
	testutil.MustWriteFile(t, filepath.Join(repo, "Sources", "Demo", "SharedModel.swift"), "struct SharedModel {}\n")

	reportData := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: swiftNIOID})
	if reportData.UsedExportsCount != 0 {
		t.Fatalf("expected cross-file local symbols to not count as dependency usage, got %#v", reportData)
	}
}

func TestSwiftAdapterKeepsUnqualifiedUsageWhenDeclarationIsInAnotherTarget(t *testing.T) {
	repo := t.TempDir()
	writeSwiftDemoPackage(t, repo, []swiftFixtureDependency{alamofireFixtureDependency()}, `import Alamofire
func run() {
  _ = Session.default
}`)
	testutil.MustWriteFile(t, filepath.Join(repo, "Sources", "Other", "Session.swift"), "struct Session {}\n")

	reportData := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: "alamofire"})
	if reportData.UsedExportsCount == 0 {
		t.Fatalf("expected declarations in another target to preserve inferred dependency usage, got %#v", reportData)
	}
}

func TestSwiftAdapterParsesResolvedVariants(t *testing.T) {
	t.Run("v1_object_pins", func(t *testing.T) {
		repo := t.TempDir()
		resolvedContent := `{
  "object": {
    "pins": [
      {
        "package": "Kingfisher",
        "repositoryURL": "https://github.com/onevcat/Kingfisher.git",
        "state": {"revision": "abc", "version": "7.9.0"}
      }
    ]
  },
  "version": 1
}`
		testutil.MustWriteFile(t, filepath.Join(repo, packageResolvedName), resolvedContent)
		testutil.MustWriteFile(t, filepath.Join(repo, "Sources", "App", swiftMainFileName), "import Kingfisher\n_ = KingfisherManager.shared\n")

		reportData := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: "kingfisher"})
		if reportData.TotalExportsCount == 0 {
			t.Fatalf("expected import mapped from v1 pins, got %#v", reportData)
		}
	})

	t.Run("v2_top_level_pins", func(t *testing.T) {
		repo := t.TempDir()
		resolvedContent := `{
  "pins": [
    {
      "identity": "swift-collections",
      "location": "https://github.com/apple/swift-collections.git",
      "state": {"revision": "abc", "version": "1.1.0"}
    }
  ],
  "version": 2
}`
		testutil.MustWriteFile(t, filepath.Join(repo, packageResolvedName), resolvedContent)
		testutil.MustWriteFile(t, filepath.Join(repo, "Sources", "App", swiftMainFileName), "import SwiftCollections\n")

		reportData := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: "swift-collections"})
		if len(reportData.UnusedImports) == 0 && len(reportData.UsedImports) == 0 {
			t.Fatalf("expected import mapped from v2 pins, got %#v", reportData)
		}
	})
}

func TestSwiftAdapterWarningsForMissingManifestAndResolved(t *testing.T) {
	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, "Sources", "App", swiftMainFileName), "import Foundation\n")

	reportData := mustAnalyseSwiftRequest(t, language.Request{RepoPath: repo, TopN: 5})
	assertWarningContains(t, reportData.Warnings, packageManifestName+missingSwiftCatalogSuffix)
	assertWarningContains(t, reportData.Warnings, packageResolvedName+missingSwiftCatalogSuffix)
	assertWarningContains(t, reportData.Warnings, "no Swift dependencies were discovered")
}

func TestSwiftAdapterSwiftPMMissingResolvedRiskCue(t *testing.T) {
	repo := t.TempDir()
	testutil.MustWriteFile(t, filepath.Join(repo, packageManifestName), buildSwiftManifestContent([]swiftFixtureDependency{alamofireFixtureDependency()}))
	writeSwiftDemoSourceFile(t, repo, `import Alamofire
let value = Session.default`)

	reportData := mustAnalyseSwiftRequest(t, language.Request{RepoPath: repo, Dependency: "alamofire"})
	if len(reportData.Dependencies) != 1 {
		t.Fatalf(expectedOneDependencyReport, len(reportData.Dependencies))
	}
	dep := reportData.Dependencies[0]
	if !hasRiskCueCode(dep, "missing-lock-resolution") {
		t.Fatalf("expected Package.resolved risk cue, got %#v", dep.RiskCues)
	}
	if !hasRecommendationCode(dep, "refresh-package-resolved") {
		t.Fatalf("expected Package.resolved recommendation, got %#v", dep.Recommendations)
	}
	assertWarningContains(t, reportData.Warnings, packageResolvedName+missingSwiftCatalogSuffix)
}

func TestParseSwiftImportsPatterns(t *testing.T) {
	importsContent := []byte(`import Alamofire
@testable import NIO
import struct Foundation.Date
import class MyLib.Client`)
	imports := parseSwiftImports(importsContent, swiftMainFileName)
	modules := make([]string, 0, len(imports))
	for _, imported := range imports {
		modules = append(modules, imported.Module)
	}
	if !slices.Equal(modules, []string{"Alamofire", "NIO", "Foundation", "MyLib"}) {
		t.Fatalf("unexpected parsed modules: %#v", modules)
	}
}

func TestParseSwiftAccessLevelImports(t *testing.T) {
	importsContent := []byte(`public import PublicKit // trailing comment
internal import InternalKit
package import PackageKit
fileprivate import FileKit
private import struct ScopedKit.Entry
@testable internal import TestKit
open import InvalidKit
/* public import CommentedKit */
let message = "private import StringKit"
`)
	imports := parseSwiftImports(importsContent, swiftMainFileName)
	modules := make([]string, 0, len(imports))
	for _, imported := range imports {
		modules = append(modules, imported.Module)
	}
	if !slices.Equal(modules, []string{"PublicKit", "InternalKit", "PackageKit", "FileKit", "ScopedKit", "TestKit"}) {
		t.Fatalf("unexpected modules in access-level imports: %v", modules)
	}
}

func TestSwiftAdapterCountsAccessLevelImportUsage(t *testing.T) {
	dependencies := []swiftFixtureDependency{alamofireFixtureDependency()}
	mainContent := `internal import Alamofire
func run() {
  _ = Alamofire.Session.default
}`
	reportData := analyseSwiftDependencyUsage(t, dependencies, mainContent)
	if reportData.UsedExportsCount < 1 {
		t.Fatalf("expected access-level import to count as used, got %#v", reportData)
	}
}

func TestParseSwiftImportsKeepsStatementLocations(t *testing.T) {
	content := []byte("let note = \"; import Phantom\"\n import First; let marker = 0;  internal import Second\nlet pattern = #/; import Phantom/#")
	got := parseSwiftImports(content, swiftMainFileName)
	if len(got) != 2 || got[0].Module != "First" || got[1].Module != "Second" {
		t.Fatalf("unexpected imports: %#v", got)
	}
	if got[0].Location.Line != 2 || got[0].Location.Column != 2 ||
		got[1].Location.Line != 2 || got[1].Location.Column != 33 {
		t.Fatalf("unexpected import positions: %#v", got)
	}
}

func TestParseSwiftImportsIgnoresLiteralSemicolons(t *testing.T) {
	cases := []struct {
		name   string
		source string
	}{
		{"bare regex", `let pattern = /x; import NIO; y/; internal import RealKit`},
		{"bare regex escaped slash", `let pattern = /x\/; import NIO; y/; internal import RealKit`},
		{"block comment after forced try", `let match = try! /* comment */ /x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y"); internal import RealKit`},
		{"prefix bang after comment", `let b = try! /* comment */!/x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y")!.output.isEmpty; internal import RealKit`},
		{"custom prefix operator after forced try", `let b = try! !!/x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y")!.output.isEmpty; internal import RealKit`},
		{"custom prefix operator after parenthesis", `let b = try! bind(^!/x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y")!.output.isEmpty); internal import RealKit`},
		{"unicode prefix operator after comment", `let b = try! /* comment */⊕!/x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y")!.output.isEmpty; internal import RealKit`},
		{"prefix operator with a combining mark", `let b = try! ^́!/x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y")!.output.isEmpty; internal import RealKit`},
		{"dot prefix operator", `let b = try! .!/x; import Phantom; y/.wholeMatch(in: "x; import Phantom; y")!.output.isEmpty; internal import RealKit`},
		{"bare regex after forced try", `let match = try! /x; import Phantom; y/.wholeMatch(in: "x"); internal import RealKit`},
		{"bare regex after prefix bang", `let test = !/x; import Phantom; y/.isEmpty; internal import RealKit`},
		{"prefix bang after parenthesis", `let test = f(!/x; import Phantom; y/.isEmpty); internal import RealKit`},
		{"bare regex in call", `let pattern = f(/x; import NIO; y/); internal import RealKit`},
		{"bare regex after division", `let q = n/d/d; internal import RealKit`},
		{"unapplied division", `let op = f(/); internal import RealKit; let q = n/d`},
		{"bare regex with groups and classes", `let pattern = /([a-z]); import NIO; [(]y[)]/; internal import RealKit`},
		{"bare regex after return", "func pattern() -> Regex<Substring> { return /x; import NIO; y/ }\ninternal import RealKit"},
		{"bare regex at start of line", "/x; import NIO; y/\ninternal import RealKit"},
		{"unfinished bare regex", "let pattern = /unfinished\ninternal import RealKit"},
		{"unfinished bare regex at end of file", "internal import RealKit\nlet pattern = /unfinished"},
		{"bare regex with open group", `let pattern = /(unfinished/; internal import RealKit`},
		{"bare regex with trailing space", `let pattern = /unfinished /; internal import RealKit`},
		{"unfinished bare regex escape", "let pattern = /unfinished\\\ninternal import RealKit"},
		{"unapplied division at end of file", "internal import RealKit\nlet divide = /"},
		{"ordinary backslash in extended string", `let text = #"literal \"#; internal import RealKit`},
		{"escaped multiline string", `let text = """
escaped \"""; import NIO;
"""; internal import RealKit`},
		{"escaped extended multiline string", `let text = #"""
escaped \#"""#; import NIO;
"""#; internal import RealKit`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSwiftImports([]byte(tc.source), swiftMainFileName)
			if len(got) != 1 || got[0].Module != "RealKit" {
				t.Fatalf("expected only RealKit, got %#v", got)
			}
		})
	}
}

func TestSwiftRegexAfterBlockComment(t *testing.T) {
	dependencies := []swiftFixtureDependency{alamofireFixtureDependency(), swiftNIOFixtureDependency()}
	for _, source := range []string{
		`let p = /* comment */ /x; import NIO; y/`,
		`let p = /* outer /* nested */ tail */ /* again */ /x; import NIO; y/`,
		"let n = 1 /* note\n */ /x; import NIO; y/",
		"let n = 1 /* outer /* nested\r\n */ tail */ /* again */ /x; import NIO; y/",
		`func f() -> Regex<Substring> { return /* inside */ /x; import NIO; y/ }`,
	} {
		got := analyseSwiftDependencyUsage(t, dependencies, "import Alamofire\n"+source+"\nlet session = Session.default")
		if got.UsedExportsCount != 1 {
			t.Errorf("dependency usage for Alamofire after %q = %d, want 1", source, got.UsedExportsCount)
		}
	}
}

func TestSwiftAdapterScansStatementsAfterImport(t *testing.T) {
	dependencies := []swiftFixtureDependency{alamofireFixtureDependency(), swiftNIOFixtureDependency()}
	cases := []struct {
		name     string
		source   string
		wantUsed bool
	}{
		{"same line", "internal import Foundation; let session = Session.default", true},
		{"regex after comment and prefix bang", `let b = try! /* outer /* inner */ */!/Session.default/.wholeMatch(in: "x")!.output.isEmpty`, false},
		{"regex after custom prefix operator", `let b = try! !!/x; Session.default; y/.wholeMatch(in: "x; Session.default; y")!.output.isEmpty`, false},
		{"regex after forced try", `let match = try! /Session.default/.wholeMatch(in: "x")`, false},
		{"division after an identifier ending in try", `let value = entry!/Session.default.value/2`, true},
		{"division after a Unicode identifier", `let value = café!/Session.default.value/2`, true},
		{"division after two unwraps", `let value = nested!!/Session.default.value/2`, true},
		{"division after a member with comment trivia", `let value = object. /* name */ try!/Session.default.value/2`, true},
		{"division after a member named try", `let value = object.try!/Session.default.value/2`, true},
		{"regex after forced try and comment", `let match = try! /* try */ /Session.default/.wholeMatch(in: "x")`, false},
		{"division after unwrapped member and comment", `let x = object.try! /* divisor */ /Session.default.value/2`, true},
		{"division after comment", "let q = n /* comment */ /Session.default/d", true},
		{"division after string operand", `let q = "a" /* trivia */ /Session.default/d`, true},
		{"division after regex operand", `let q = /a/ /* trivia */ /Session.default/d`, true},
		{"real use after bare regex", `internal import Foundation; let pattern = /x; import NIO; y/; let session = Session.default`, true},
		{"real use after return regex", "func pattern() -> Regex<Substring> { return /x; import NIO; y/ }\nlet session = Session.default", true},
		{"real use after unfinished regex escape", "let pattern = /unfinished\\\ninternal import Foundation; let session = Session.default", true},
		{"separate lines", "internal import Foundation\nlet session = Session.default", true},
		{"scoped import only", "internal import struct Foundation.URL", false},
		{"masked semicolons", `internal import Foundation; let note = "; Session.default" // ; Session.default`, false},
		{"escaped quote in string", `let p = #/plain/#; let note = "quote: \" Alamofire.foo"`, false},
		{"qualified use after escaped quote", `let p = #/plain/#; let note = "quote: \" still text"; let s = Alamofire.Session.default`, true},
		{"interleaved import", "let marker = 0; import NIO; let b = ByteBufferAllocator()", false},
		{"qualified name inside regex", "let pattern = #/Alamofire.Session.default/#", false},
		{"extended regex", "let pattern = #/Session.default/#", false},
		{"escaped apparent close", `let p = #/a\/#Session.default/#`, false},
		{"even escapes before close", `let p = #/a\\/#; let s = Session.default`, true},
		{"unterminated single line", "let p = #/unfinished\nlet s = Session.default", true},
		{"multiline regex", "let pattern = ##/\n  /#; import Phantom; Session.default\n/##", false},
		{"real use after regex", "let pattern = #/; import Phantom; /#; let session = Session.default", true},
		{"local declaration", "internal import Foundation; struct Session {}\nlet session = Session()", false},
		{"ambiguous imports", "internal import Foundation; import NIO; let session = Session.default", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := analyseSwiftDependencyUsage(t, dependencies, "import Alamofire\n"+tc.source)
			if used := got.UsedExportsCount > 0; used != tc.wantUsed {
				t.Errorf("dependency usage for Alamofire = %t, want %t", used, tc.wantUsed)
			}
		})
	}
}

func TestSwiftAdapterCreditsDivisionAfterForceUnwrap(t *testing.T) {
	repo := t.TempDir()
	dependency := swiftNIOFixtureDependency()
	dependency.productName = "NIOCore"
	writeSwiftDemoPackage(t, repo, []swiftFixtureDependency{dependency},
		"import NIOCore\nlet n: Int64? = 12\nlet result = n!/TimeAmount.milliseconds(1).nanoseconds/2")
	got := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: swiftNIOID})
	if got.UsedExportsCount != 1 {
		t.Fatalf("used NIOCore exports = %d, want 1", got.UsedExportsCount)
	}
}

func TestSwiftAdapterCreditsQualifiedUseAfterInterleavedImport(t *testing.T) {
	repo := t.TempDir()
	writeSwiftDemoPackage(t, repo, []swiftFixtureDependency{alamofireFixtureDependency(), swiftNIOFixtureDependency()},
		"import Alamofire; let marker = 0; import NIO; let b = NIO.ByteBufferAllocator()")
	for dep, want := range map[string]bool{"alamofire": false, swiftNIOID: true} {
		got := mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: dep})
		if got.TotalExportsCount == 0 || (got.UsedExportsCount > 0) != want {
			t.Errorf("%s: mapped exports %d, used exports %d, want mapped and used=%t", dep, got.TotalExportsCount, got.UsedExportsCount, want)
		}
	}
}

type swiftFixtureDependency struct {
	identity     string
	manifestName string
	url          string
	version      string
	productName  string
}

func analyseSwiftDependencyUsage(t *testing.T, dependencies []swiftFixtureDependency, mainContent string) report.DependencyReport {
	t.Helper()

	repo := t.TempDir()
	writeSwiftDemoPackage(t, repo, dependencies, mainContent)
	return mustSingleSwiftDependencyReport(t, language.Request{RepoPath: repo, Dependency: "alamofire"})
}

func buildSwiftManifestContent(dependencies []swiftFixtureDependency) string {
	lines := []string{
		"import PackageDescription",
		"let package = Package(",
		`  name: "Demo",`,
		"  dependencies: [",
	}
	for index, dependency := range dependencies {
		suffix := ","
		if index == len(dependencies)-1 {
			suffix = ""
		}
		if dependency.manifestName != "" {
			lines = append(lines, fmt.Sprintf("    .package(name: %q, url: %q, from: %q)%s", dependency.manifestName, dependency.url, dependency.version, suffix))
			continue
		}
		lines = append(lines, fmt.Sprintf("    .package(url: %q, from: %q)%s", dependency.url, dependency.version, suffix))
	}
	lines = append(lines, "  ],", "  targets: [")
	if len(dependencies) == 1 {
		lines = append(lines, fmt.Sprintf("    .target(name: %q, dependencies: [.product(name: %q, package: %q)])", "Demo", dependencies[0].productName, dependencies[0].identity))
	} else {
		lines = append(lines, `    .target(`, `      name: "Demo",`, "      dependencies: [")
		for index, dependency := range dependencies {
			suffix := ","
			if index == len(dependencies)-1 {
				suffix = ""
			}
			lines = append(lines, fmt.Sprintf("        .product(name: %q, package: %q)%s", dependency.productName, dependency.identity, suffix))
		}
		lines = append(lines, "      ]", "    )")
	}
	lines = append(lines, "  ]", ")")
	return strings.Join(lines, "\n")
}

func buildSwiftResolvedContent(dependencies []swiftFixtureDependency) string {
	lines := []string{"{", `  "pins": [`}
	for index, dependency := range dependencies {
		suffix := ","
		if index == len(dependencies)-1 {
			suffix = ""
		}
		entryLines := []string{
			"    {",
			fmt.Sprintf(`      "identity": %q,`, dependency.identity),
			fmt.Sprintf(`      "location": %q,`, dependency.url),
			fmt.Sprintf(`      "state": {"revision": %q, "version": %q}`, "abc", dependency.version),
			"    }" + suffix,
		}
		lines = append(lines, entryLines...)
	}
	lines = append(lines, `  ],`, `  "version": 2`, "}")
	return strings.Join(lines, "\n")
}

func assertWarningContains(t *testing.T, warnings []string, substring string) {
	t.Helper()
	for _, warning := range warnings {
		if strings.Contains(warning, substring) {
			return
		}
	}
	t.Fatalf("expected warning containing %q, got %#v", substring, warnings)
}
