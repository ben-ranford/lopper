package scripts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRollingCIFixtureUsesItsOwnMakeUnderAct(t *testing.T) {
	outer := t.TempDir()
	bin := filepath.Join(outer, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	writeExecutableFile(t, filepath.Join(bin, "make"), "#!/bin/sh\necho 'outer make called' >&2\nexit 23\n")
	t.Setenv("GOPATH", outer)
	t.Setenv("ACT", "true")
	exercisePRBaseWorkflowJob(t, prBaseWorkflowJobConfig{
		jobName: "verify-rolling-checks", runStepName: "Run CI target with rolling defaults",
		runLabel: "verify-rolling-checks", buildChannel: "rolling",
	})
}
