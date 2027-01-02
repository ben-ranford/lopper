package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCIMakeTargetsRetainAndPartitionTheCIPrerequisiteGraph(t *testing.T) {
	t.Parallel()

	const runtimePycacheCheck = "runtime-pycache-check"
	wantCI := []string{
		"fuzz-corpus-check", "benchdelta-cov", "automation-integrity", "format-check", "mod-check",
		"feature-flag-check", "lint", "actionlint", "shellcheck", "dup-check", "suppression-check", "safeio-read-check",
		"security", "vuln-check", "stave-ui-check", "test", "test-leaks", "test-tui", "test-race", "bench-gate", "build", "cov",
		runtimePycacheCheck,
	}
	wantTests := []string{"stave-ui-check", "test", "test-leaks", "test-tui", runtimePycacheCheck}
	wantChecks := []string{
		"fuzz-corpus-check", "benchdelta-cov", "automation-integrity", "format-check", "mod-check",
		"feature-flag-check", "lint", "actionlint", "shellcheck", "dup-check", "suppression-check", "safeio-read-check",
		"security", "vuln-check", "test-race", "bench-gate", "build", "cov", runtimePycacheCheck,
	}

	for _, tc := range []struct {
		name string
		want []string
	}{
		{name: "ci", want: wantCI},
		{name: "ci-tests", want: wantTests},
		{name: "ci-checks", want: wantChecks},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := makePrerequisites(t, tc.name, nil); !sameStrings(got, tc.want) {
				t.Fatalf("make %s prerequisites = %q, want %q", tc.name, got, tc.want)
			}
		})
	}

	combined := append(append([]string{}, wantTests...), wantChecks...)
	counts := make(map[string]int)
	for _, target := range combined {
		counts[target]++
	}
	for _, target := range wantCI {
		wantCount := 1
		if target == runtimePycacheCheck {
			wantCount = 2
		}
		if counts[target] != wantCount {
			t.Fatalf("partition count for %s = %d, want %d", target, counts[target], wantCount)
		}
	}
}

func TestCIMakePartitionsCannotBeOverridden(t *testing.T) {
	t.Parallel()

	overrides := map[string]string{
		"CI_TEST_TARGETS":  "skipped-test",
		"CI_CHECK_TARGETS": "skipped-check",
	}
	if got := makePrerequisites(t, "ci-tests", overrides); !sameStrings(got, []string{"stave-ui-check", "test", "test-leaks", "test-tui", "runtime-pycache-check"}) {
		t.Fatalf("ci-tests prerequisites changed through overrides: %q", got)
	}
	if got := makePrerequisites(t, "ci-checks", overrides); strings.Contains(strings.Join(got, " "), "skipped-") {
		t.Fatalf("ci-checks prerequisites changed through overrides: %q", got)
	}
}

func TestRacePackagePlanPreservesAllPackages(t *testing.T) {
	t.Parallel()

	const packages = "github.com/ben-ranford/lopper/"
	const fakeGo = `#!/bin/sh
set -eu
case "$1" in
  env) printf '%s\n' arm64 ;;
  list)
    if [ "$2" = ./scripts ]; then
      printf '%s\n' github.com/ben-ranford/lopper/scripts
    else
      printf '%s\n' github.com/ben-ranford/lopper/internal/app github.com/ben-ranford/lopper/internal/analysis github.com/ben-ranford/lopper/scripts github.com/ben-ranford/lopper/tools/scripts
    fi ;;
  test)
    printf 'TEST %s\n' "$*"
    for argument in "$@"; do
      if [ "$argument" = "${RACE_PLAN_FAIL:-}" ]; then exit 1; fi
    done ;;
  *) exit 1 ;;
esac
`
	for _, tc := range []racePackageCase{
		{name: "macOS", goos: "darwin", want: [][]string{
			{packages + "internal/analysis", packages + "tools/scripts"},
			{packages + "scripts"}, {"-tags", "lockfiledrift_head", "./internal/app"},
		}},
		{name: "Linux", goos: "linux", want: [][]string{
			{packages + "internal/analysis", packages + "scripts", packages + "tools/scripts"},
			{"-tags", "lockfiledrift_head", "./internal/app"},
		}},
		{name: "macOS scripts failure", goos: "darwin", fail: packages + "scripts", want: [][]string{
			{packages + "internal/analysis", packages + "tools/scripts"}, {packages + "scripts"},
		}},
		{name: "macOS other failure", goos: "darwin", fail: packages + "internal/analysis", want: [][]string{
			{packages + "internal/analysis", packages + "tools/scripts"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output := racePackagePlanOutput(t, tc, fakeGo)
			assertRacePackageInvocations(t, output, tc.want)
		})
	}
}

type racePackageCase struct {
	name, goos, fail string
	want             [][]string
}

func racePackagePlanOutput(t *testing.T, tc racePackageCase, fakeGo string) []byte {
	t.Helper()
	fakePath := filepath.Join(t.TempDir(), "fake-go.sh")
	if err := os.WriteFile(fakePath, []byte(fakeGo), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "test-race", "HOST_GOOS="+tc.goos, "GO=sh '"+fakePath+"'")
	cmd.Dir = repoPath(t, ".")
	cmd.Env = makeTestEnvironment(map[string]string{"RACE_PLAN_FAIL": tc.fail})
	output, err := cmd.CombinedOutput()
	if (err != nil) != (tc.fail != "") {
		t.Fatalf("make test-race error=%v, expected failure=%v:\n%s", err, tc.fail != "", output)
	}
	return output
}

func collectRacePackageInvocations(t *testing.T, output []byte) [][]string {
	t.Helper()
	var got [][]string
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.HasPrefix(line, "TEST ") {
			continue
		}
		_, tail, ok := strings.Cut(line, " -race ")
		if !ok {
			t.Fatalf("race flags missing: %s", line)
		}
		fields := strings.Fields(tail)
		if !strings.HasPrefix(tail, "-tags ") {
			if len(fields) == 0 || fields[0] != "-timeout=15m" {
				t.Fatalf("race timeout changed: %s", line)
			}
			fields = fields[1:]
		}
		got = append(got, fields)
	}
	return got
}

func assertRacePackageInvocations(t *testing.T, output []byte, want [][]string) {
	t.Helper()
	got := collectRacePackageInvocations(t, output)
	if len(got) != len(want) {
		t.Fatalf("race invocations = %q, want %q:\n%s", got, want, output)
	}
	for i := range got {
		if !sameStrings(got[i], want[i]) {
			t.Fatalf("race invocation %d = %q, want %q:\n%s", i, got[i], want[i], output)
		}
	}
}

func TestStaveUICheckSelectsEveryPreviewCommandTest(t *testing.T) {
	t.Parallel()

	cmd := exec.Command("make", "-n", "stave-ui-check")
	cmd.Dir = repoPath(t, ".")
	cmd.Env = makeTestEnvironment(nil)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("dry-run stave-ui-check: %v\n%s", err, output)
	}

	want := "./cmd/lopper -run '^(TestStaveTUI.*|TestTUIWithoutStaveFlagUsesLegacyLinePath)$'"
	if !strings.Contains(string(output), want) {
		t.Fatalf("stave-ui-check command selector missing or changed:\n%s", output)
	}
}

func makePrerequisites(t *testing.T, target string, overrides map[string]string) []string {
	t.Helper()

	// Do not name the target here: -n still allows recursive $(MAKE) commands
	// for named goals to run. The make database contains every target without
	// invoking a recursive CI prerequisite.
	cmd := exec.Command("make", "-prRn")
	cmd.Dir = repoPath(t, ".")
	cmd.Env = makeTestEnvironment(overrides)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("read make database for %s: %v\n%s", target, err, output)
	}

	pattern := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(target) + `:\s*(.*)$`)
	match := pattern.FindStringSubmatch(string(output))
	if len(match) == 0 {
		t.Fatalf("make database has no %s target", target)
	}
	return strings.Fields(match[1])
}

func makeTestEnvironment(overrides map[string]string) []string {
	environment := make([]string, 0, len(os.Environ())+len(overrides)+2)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "MAKEFLAGS=") ||
			strings.HasPrefix(entry, "MAKEOVERRIDES=") ||
			strings.HasPrefix(entry, "CI_TEST_TARGETS=") ||
			strings.HasPrefix(entry, "CI_CHECK_TARGETS=") {
			continue
		}
		environment = append(environment, entry)
	}
	// Exercise make's strongest environment precedence while keeping inherited
	// flags and propagated overrides from altering this graph assertion.
	environment = append(environment, "MAKEFLAGS=-e", "MAKEOVERRIDES=CI_TEST_TARGETS=skipped-test CI_CHECK_TARGETS=skipped-check")
	for name, value := range overrides {
		environment = append(environment, name+"="+value)
	}
	return environment
}

func sameStrings(got, want []string) bool {
	return strings.Join(got, "\x00") == strings.Join(want, "\x00")
}
