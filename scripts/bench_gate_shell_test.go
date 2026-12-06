package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBenchGatePreservesArtifactDirectoryNames(t *testing.T) {
	t.Parallel()

	repo, benchVars := newBenchGateShellFixture(t)
	benchVars["MEMORY_BENCH_BASE"] = "refs/heads/does-not-exist"
	benchVars["BENCH_BASE_OUTPUT"] = "bench artifacts/base.out"
	benchVars["BENCH_HEAD_OUTPUT"] = "bench\tartifacts/head.out"
	benchVars["MEMORY_BENCH_SUMMARY"] = "bench\nartifacts/summary.md"
	benchVars["MEMORY_BENCH_STATUS"] = "bench[xy]*artifacts/status.txt"
	if err := os.Mkdir(filepath.Join(repo, "benchx-other-artifacts"), 0o755); err != nil {
		t.Fatalf("create directory matching artifact glob: %v", err)
	}

	output, _ := runMakeTargetInDirExpectExitCode(t, repo, "bench-gate", benchVars, 2)
	want := "requested base ref 'refs/heads/does-not-exist' is missing or invalid"
	if !strings.Contains(output, want) {
		t.Fatalf("bench-gate output missing %q:\n%s", want, output)
	}
	for _, variable := range []string{"BENCH_BASE_OUTPUT", "BENCH_HEAD_OUTPUT", "MEMORY_BENCH_SUMMARY", "MEMORY_BENCH_STATUS"} {
		dir := filepath.Join(repo, filepath.Dir(benchVars[variable]))
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("artifact directory %q was not created: %v", dir, err)
		}
	}
	assertMemoryBenchArtifactsAtPaths(t, repo, benchVars["MEMORY_BENCH_SUMMARY"], benchVars["MEMORY_BENCH_STATUS"], "2\n", []string{want}, nil)
	assertPathAbsent(t, filepath.Join(repo, "bench"))
	assertPathAbsent(t, filepath.Join(repo, "artifacts"))
}

func TestBenchGatePreservesPackageSplittingAndCleansFailedRun(t *testing.T) {
	t.Parallel()

	repo, benchVars := newBenchGateShellFixture(t)
	for _, name := range []string{"benchpkg with space", "benchpkgone", "benchpkgtwo"} {
		if err := os.Mkdir(filepath.Join(repo, name), 0o755); err != nil {
			t.Fatalf("create package glob fixture: %v", err)
		}
	}
	tempDir := filepath.Join(t.TempDir(), "bench temp '[x]\nfiles")
	if err := os.Mkdir(tempDir, 0o755); err != nil {
		t.Fatalf("create benchmark temporary directory: %v", err)
	}
	benchVars["TMPDIR"] = tempDir
	benchVars["MEMORY_BENCH_PACKAGES"] = " \t./benchpkg*\n./literal'quote\t./back\\slash ./nomatch? \n"
	mktempBin, err := exec.LookPath("mktemp")
	if err != nil {
		t.Fatalf("resolve mktemp: %v", err)
	}
	toolDir := t.TempDir()
	tempLog := filepath.Join(repo, "temporary-paths")
	wrapper := `#!/bin/sh
set -eu
created=$(` + shellQuote(mktempBin) + ` "$@")
if [ -d "$created" ] && [ ! -e ` + shellQuote(tempLog) + ` ]; then
  module_dir="$created/module-cache/example.org/module@v1"
  mkdir -p "$module_dir"
  touch "$module_dir/go.mod"
  chmod 0555 "$module_dir"
fi
printf '%s\0' "$created" >> ` + shellQuote(tempLog) + `
printf '%s\n' "$created"
`
	writeExecutableFile(t, filepath.Join(toolDir, "mktemp"), wrapper)
	benchVars["PATH"] = toolDir + string(os.PathListSeparator) + os.Getenv("PATH")

	output, _ := runMakeTargetInDirExpectExitCode(t, repo, "bench-gate", benchVars, 2)
	wantDiagnostic := "head benchmark package targets could not be resolved."
	if !strings.Contains(output, wantDiagnostic) {
		t.Fatalf("bench-gate output missing %q:\n%s", wantDiagnostic, output)
	}
	argv, err := os.ReadFile(filepath.Join(repo, "package-argv"))
	if err != nil {
		t.Fatalf("read package arguments: %v", err)
	}
	got := strings.Split(strings.TrimSuffix(string(argv), "\x00"), "\x00")
	want := []string{"./benchpkg with space", "./benchpkgone", "./benchpkgtwo", "./literal'quote", "./back\\slash", "./nomatch?"}
	if !slices.Equal(got, want) {
		t.Fatalf("package arguments = %q, want %q", got, want)
	}
	assertMemoryBenchArtifacts(t, repo, "2\n", []string{wantDiagnostic}, nil)
	temporaryPaths, err := os.ReadFile(tempLog)
	if err != nil {
		t.Fatalf("read benchmark temporary paths: %v", err)
	}
	paths := strings.Split(strings.TrimSuffix(string(temporaryPaths), "\x00"), "\x00")
	if len(paths) < 5 {
		t.Fatalf("expected benchmark worktree and four temporary files, got %q", paths)
	}
	for _, path := range paths {
		assertPathAbsent(t, path)
	}
}

func TestBenchGateKeepsLookupDiagnosticsOutOfPackageNames(t *testing.T) {
	t.Parallel()

	for _, fixture := range []struct {
		name        string
		expect      string
		diagnostic  string
		lookupFails bool
		moveHarness bool
	}{
		{
			name:       "same workload measures despite download notice",
			expect:     "0",
			diagnostic: "go: downloading example.invalid/fixture v1.0.0",
		},
		{
			name:        "failed lookup preserves its diagnostic",
			expect:      "2",
			diagnostic:  "fixture module lookup failed",
			lookupFails: true,
		},
		{
			name:        "unreviewed helper move still requires approval",
			expect:      "2",
			diagnostic:  "does not match the resolved head harness fingerprint",
			moveHarness: true,
		},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			repo, benchVars := newColdLookupBenchGateFixture(t, fixture.lookupFails, fixture.moveHarness)
			exitCode := 0
			if fixture.expect == "2" {
				exitCode = 2
			}
			output, _ := runMakeTargetInDirExpectExitCode(t, repo, "bench-gate", benchVars, exitCode)
			if !strings.Contains(output, fixture.diagnostic) {
				t.Fatalf("benchmark gate did not report %q:\n%s", fixture.diagnostic, output)
			}
			if strings.Contains(output, "could not be resolved from package 'go: downloading") {
				t.Fatalf("download diagnostic became a package name:\n%s", output)
			}
			var summaryFields []string
			if fixture.expect == "0" {
				summaryFields = []string{"BenchmarkColdLookup", "Base benchmarks: 1", "Head benchmarks: 1"}
			} else if fixture.lookupFails {
				summaryFields = []string{"head benchmark package targets could not be resolved"}
			}
			assertMemoryBenchArtifacts(t, repo, fixture.expect+"\n", summaryFields, nil)
		})
	}
}

func newColdLookupBenchGateFixture(t *testing.T, lookupFails, moveHarness bool) (string, map[string]string) {
	t.Helper()

	repo, benchVars := newBenchGateShellFixture(t)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("resolve Go executable: %v", err)
	}
	if !filepath.IsAbs(goBin) {
		t.Fatalf("expected absolute Go executable, got %q", goBin)
	}
	cache, err := callerGoCache()
	if err != nil {
		t.Fatalf("resolve benchmark fixture Go cache: %v", err)
	}
	home := t.TempDir()
	failure := ""
	if lookupFails {
		failure = "printf '%s\\n' 'example.invalid/partial'\n  printf '%s\\n' 'fixture module lookup failed' >&2\n  exit 7\n"
	}
	writeExecutableFile(t, benchVars["GO_BIN"], `#!/bin/sh
set -eu
if [ "$#" -eq 2 ] && [ "$1" = list ] && [ "$2" = ./benchpkg ]; then
  printf '%s\n' 'go: downloading example.invalid/fixture v1.0.0' >&2
  `+failure+`fi
exec `+shellQuote(goBin)+` "$@"
`)
	benchVars["GOENV"] = "off"
	benchVars["GOWORK"] = "off"
	benchVars["GOPROXY"] = "off"
	benchVars["HOME"] = home
	benchVars["GOCACHE"] = cache
	benchVars["GOMODCACHE"] = filepath.Join(home, "module-cache")
	benchVars["GITHUB_EVENT_NAME"] = ""
	benchVars["BENCH_COUNT"] = "1"
	// Amortize one-time runtime allocations across enough 32-byte operations.
	benchVars["BENCH_TIME"] = "100000x"
	writeFile(t, filepath.Join(repo, "go.mod"), "module github.com/ben-ranford/lopper\n\ngo 1.26.0\n")
	writeBenchGateSafeioStub(t, repo)
	writeFile(t, filepath.Join(repo, "tools", "benchdelta", "main.go"), readConfig(t, "tools/benchdelta/main.go"))
	const benchmark = `package benchpkg

import "testing"

var allocated []byte

func BenchmarkColdLookup(b *testing.B) {
	for i := 0; i < b.N; i++ {
		allocated = allocateBenchData()
	}
}
`
	benchmarkPath := filepath.Join(repo, "benchpkg", "bench_test.go")
	writeFile(t, benchmarkPath, benchmark)
	helperPath := filepath.Join(repo, "benchpkg", "helper_test.go")
	writeFile(t, helperPath, "package benchpkg\n\nfunc allocateBenchData() []byte { return make([]byte, 32) }\n")
	runGitCommand(t, repo, "add", "go.mod", "internal", "tools", "benchpkg")
	runGitCommand(t, repo, "commit", "-m", "add offline benchmark fixture")
	if moveHarness {
		writeFile(t, filepath.Join(repo, "benchpkg", "render", "alloc.go"), "package render\n\nfunc Allocate() []byte { return make([]byte, 32) }\n")
		writeFile(t, helperPath, `package benchpkg

import "github.com/ben-ranford/lopper/benchpkg/render"

func allocateBenchData() []byte { return render.Allocate() }
`)
	} else {
		writeFile(t, filepath.Join(repo, "README.md"), "head\n")
	}
	runGitCommand(t, repo, "add", "README.md", "benchpkg")
	runGitCommand(t, repo, "commit", "-m", "prepare the comparison revision")
	benchVars["MEMORY_BENCH_BASE"] = "HEAD~1"
	return repo, benchVars
}

func newBenchGateShellFixture(t *testing.T) (string, map[string]string) {
	t.Helper()

	repo := newTempBenchGateRepo(t)
	goBin := filepath.Join(repo, "go-fixture")
	writeExecutableFile(t, goBin, `#!/bin/sh
set -eu
case "$1" in
  env) printf 'go1.shell-fixture\n' ;;
  version) printf 'go version go1.shell-fixture test/test\n' ;;
  build) exit 0 ;;
  list)
    shift
    printf '%s\0' "$@" > package-argv
    exit 7
    ;;
  *) exit 9 ;;
esac
`)
	return repo, map[string]string{
		"GO":                    goBin,
		"GO_BIN":                goBin,
		"GO_TOOLCHAIN":          "local",
		"GO_TEST_LDFLAGS":       "",
		"MEMORY_BENCH_BASE":     "HEAD",
		"MEMORY_BENCH_ENFORCE":  "1",
		"MEMORY_BENCH_PACKAGES": "./benchpkg",
		"BENCH_BASE_OUTPUT":     ".artifacts/bench-base.out",
		"BENCH_HEAD_OUTPUT":     ".artifacts/bench-head.out",
		"MEMORY_BENCH_SUMMARY":  ".artifacts/memory-bench-summary.md",
		"MEMORY_BENCH_STATUS":   ".artifacts/memory-bench-status.txt",
		"LC_ALL":                "C",
	}
}
