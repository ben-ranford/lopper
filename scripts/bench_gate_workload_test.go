package scripts

import (
	"regexp"
	"strings"
	"testing"
)

func TestBenchGateReportsIndependentWorkloadFingerprint(t *testing.T) {
	const benchmark = "package benchpkg\n\n" +
		"import (\"testing\"; _ \"embed\")\n" +
		"//go:embed fixture.txt\n" +
		"var fixture string\n" +
		"var sink int\n" +
		"func BenchmarkValue(b *testing.B) { for i := 0; i < b.N; i++ { sink += fixtureSize() } }\n" +
		"func fixtureSize() int { return len(fixture) + 1 }\n"
	const main = "package benchpkg\n\nimport (\"testing\"; \"os\")\n" +
		"func TestMain(m *testing.M) { os.Exit(m.Run()) }\n"
	const initialization = "package benchpkg\n\nvar ordinary = 1\n"

	for _, test := range []struct {
		name, file, content string
		sameWorkload        bool
		byteOnlyChange      bool
	}{
		{"initializer only", "init_test.go", strings.Replace(initialization, "1", "2", 1), true, false},
		{"benchmark entrypoint", "bench_test.go", strings.Replace(benchmark, "sink +=", "sink -=", 1), false, false},
		{"reachable fixture helper", "bench_test.go", strings.Replace(benchmark, "len(fixture) + 1", "len(fixture) + 2", 1), false, false},
		{"embedded fixture bytes", "fixture.txt", "updated contents\n", false, false},
		{"test main", "main_test.go", strings.Replace(main, "os.Exit(m.Run())", "status := m.Run(); os.Exit(status)", 1), false, false},
		{"raw fixture bytes", "README.md", "head\n", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newBenchGateFixture(t, "benchpkg")
			fixture.writeBenchmarkPackage("benchpkg", map[string]string{
				"bench_test.go": benchmark,
				"main_test.go":  main,
				"init_test.go":  initialization,
				"fixture.txt":   "original contents\n",
			})
			if test.byteOnlyChange {
				fixture.writeFile(".gitattributes", "benchpkg/fixture.txt text eol=lf\n")
			}
			fixture.commit("base")
			if test.byteOnlyChange {
				fixture.writeFile(test.file, test.content)
			} else {
				fixture.writeBenchmarkPackage("benchpkg", map[string]string{test.file: test.content})
			}
			fixture.commit("head")
			if test.byteOnlyChange {
				fixture.writeFile("benchpkg/fixture.txt", "original contents\r\n")
			}

			output, code := fixture.runBenchGate()
			assertWorkloadFingerprint(t, output, code, test.byteOnlyChange, test.sameWorkload)
		})
	}
}

func assertWorkloadFingerprint(t *testing.T, output string, code int, byteOnlyChange, sameWorkload bool) {
	t.Helper()
	if byteOnlyChange {
		if code != 0 {
			t.Fatalf("expected unchanged full fingerprint to retain admission, code=%d\n%s", code, output)
		}
	} else if code != 2 || !strings.Contains(output, "does not match the resolved head harness fingerprint") {
		t.Fatalf("expected existing full fingerprint to reject the comparison, code=%d\n%s", code, output)
	}
	match := regexp.MustCompile("(?m)^Benchmark workload evidence: package=[^ ]+ selection=\\^\\(BenchmarkValue\\)\\$ " +
		"base=git-hash-object:([a-f0-9]+) head=git-hash-object:([a-f0-9]+)$").FindStringSubmatch(output)
	if len(match) != 3 {
		t.Fatalf("missing exact workload evidence\n%s", output)
	}
	if (match[1] == match[2]) != sameWorkload {
		t.Fatalf("base/head workload equality = %v, want %v\n%s", match[1] == match[2], sameWorkload, output)
	}
}
