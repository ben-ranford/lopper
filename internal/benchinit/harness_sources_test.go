package benchinit

import (
	"slices"
	"testing"
)

func TestHarnessSourcesDigestBindsCompilerInputs(t *testing.T) {
	const variant = "example.org/fixture [example.org/fixture.test]"
	const testDigest = "sha256:be6590a72e2cdc6fc479a149c52bfd5f7877f7b8e48543495eb9b2c8ead8b47d"
	const fixtureDigest = "sha256:4952983203ca618bc6dc545294e9ac09684182506743c680772c76400c26a4dc"
	sources := []HarnessSource{
		{Variant: variant, Kind: "test", Path: "reader_test.go", SHA256: testDigest},
		{Variant: variant, Kind: "embed", Path: "reader.txt", SHA256: fixtureDigest},
	}
	want := HarnessSourcesDigest(sources)
	reversed := slices.Clone(sources)
	slices.Reverse(reversed)
	if got := HarnessSourcesDigest(reversed); got != want {
		t.Fatalf("compiler inventory order changed the digest: %s, want %s", got, want)
	}
	for _, tc := range []struct {
		name   string
		source HarnessSource
	}{
		{"different body", HarnessSource{variant, "test", "reader_test.go", fixtureDigest}},
		{"different path", HarnessSource{variant, "test", "moved_reader_test.go", testDigest}},
		{"different test package variant", HarnessSource{"example.org/fixture_test [example.org/fixture.test]", "test", "reader_test.go", testDigest}},
		{"different input kind", HarnessSource{variant, "embed", "reader_test.go", testDigest}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HarnessSourcesDigest([]HarnessSource{tc.source, sources[1]}); got == want {
				t.Fatalf("input change preserved the reviewed digest: %s", got)
			}
		})
	}
	if got := HarnessSourcesDigest(sources[:1]); got == want {
		t.Fatalf("the reviewed digest omitted the embedded input: %s", got)
	}
}
