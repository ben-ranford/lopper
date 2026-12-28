//go:build windows && regressionproof

package scripts

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestNativeWindowsFixtureRootSelection(t *testing.T) {
	const pwsh = `C:\Program Files\PowerShell\7\pwsh.exe`
	const rootName = "lopper-native-root-1994-1"
	const evidenceName = "lopper-native-proof-1994-1"
	const overlap = "Explicit fixture root rejected (overlaps the evidence directory)"
	source, err := filepath.Abs("native-windows-ci-fixture.ps1")
	if err != nil {
		t.Fatal(err)
	}
	root := nativeFixtureTestTemp(t)
	wrapper := filepath.Join(root, "fixture.ps1")
	transform := filepath.Join(root, "fixture-adapter.ps1")
	if err := os.WriteFile(transform, []byte(nativeFixtureTestAdapter), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := runNativeFixturePowerShell(t, pwsh, nil, transform, source, wrapper); err != nil {
		t.Fatalf("prepare fixture test adapter: %v\n%s", err, output)
	}

	for _, scenario := range []struct {
		name, runnerFormat, userFormat, chosen, override, failure string
		explicitEmpty, identityUnavailable                        bool
	}{
		{name: "eligible runner", runnerFormat: "NTFS", userFormat: "NTFS", chosen: "runner"},
		{name: "ReFS runner", runnerFormat: "ReFS", userFormat: "NTFS", chosen: "user"},
		{name: "nonlocal runner", runnerFormat: "remote", userFormat: "NTFS", chosen: "user"},
		{name: "neither eligible", runnerFormat: "ReFS", userFormat: "FAT32", failure: "No eligible native NTFS fixture working parent (runner temp: drive is not NTFS, local user temp: drive is not NTFS)"},
		{name: "explicit eligible", runnerFormat: "NTFS", userFormat: "NTFS", override: filepath.Join("user", rootName)},
		{name: "explicit ineligible", runnerFormat: "NTFS", userFormat: "FAT32", override: filepath.Join("user", rootName), failure: "Explicit fixture root rejected (drive is not NTFS)"},
		{name: "explicit occupied root", runnerFormat: "NTFS", userFormat: "NTFS", override: "user", failure: "Explicit fixture root rejected (fixture root already exists)"},
		{name: "unavailable parent identity", runnerFormat: "NTFS", userFormat: "NTFS", override: filepath.Join("user", rootName), identityUnavailable: true, failure: "Explicit fixture root rejected (unable to establish directory identity)"},
		{name: "explicit empty", runnerFormat: "NTFS", userFormat: "NTFS", explicitEmpty: true, failure: "Explicit fixture root rejected (empty path)"},
		{name: "explicit evidence root", runnerFormat: "NTFS", userFormat: "NTFS", override: filepath.Join("runner", evidenceName), failure: overlap},
		{name: "explicit fixture inside evidence", runnerFormat: "NTFS", userFormat: "NTFS", override: filepath.Join("runner", evidenceName, rootName), failure: overlap},
		{name: "explicit evidence inside fixture", runnerFormat: "NTFS", userFormat: "NTFS", override: "runner", failure: overlap},
		{name: "explicit sibling with evidence prefix", runnerFormat: "NTFS", userFormat: "NTFS", override: filepath.Join("runner", evidenceName+"-sibling")},
		{name: "explicit sibling that prefixes evidence", runnerFormat: "NTFS", userFormat: "NTFS", override: filepath.Join("runner", "lopper-native-proof-1994")},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			work, err := os.MkdirTemp(root, "case-")
			if err != nil {
				t.Fatal(err)
			}
			runner, userTemp := filepath.Join(work, "runner"), filepath.Join(work, "user")
			for _, parent := range []string{runner, userTemp} {
				if err := os.Mkdir(parent, 0700); err != nil {
					t.Fatal(err)
				}
			}
			env := []string{
				"RUNNER_TEMP=" + runner, "GITHUB_RUN_ID=1994", "GITHUB_RUN_ATTEMPT=1", "GITHUB_WORKFLOW=ci",
				"GITHUB_EVENT_NAME=pull_request", "GITHUB_SHA=" + strings.Repeat("a", 40), "GITHUB_REF=refs/pull/1994/merge",
				"LOPPER_FIXTURE_TEST_USER_TEMP=" + userTemp, "LOPPER_FIXTURE_TEST_RUNNER_FORMAT=" + scenario.runnerFormat,
				"LOPPER_FIXTURE_TEST_USER_FORMAT=" + scenario.userFormat,
			}
			if scenario.identityUnavailable {
				env = append(env, "LOPPER_FIXTURE_TEST_UNAVAILABLE_ID="+userTemp)
			}
			if output, err := runNativeFixturePowerShell(t, pwsh, env, wrapper, "-Mode", "bootstrap"); err != nil {
				t.Fatalf("bootstrap evidence under runner temp %q: %v\n%s", runner, err, output)
			}
			args := []string{wrapper, "-Mode", "execute"}
			evidence := filepath.Join(runner, evidenceName)
			selected := filepath.Join(work, scenario.chosen, rootName)
			if scenario.override != "" {
				selected = filepath.Join(work, scenario.override)
				args = append(args, "-TrustedRoot", selected)
			} else if scenario.explicitEmpty {
				args = append(args, "-TrustedRoot", "")
			}
			output, err := runNativeFixturePowerShell(t, pwsh, env, args...)
			if err == nil {
				t.Fatal("fixture test unexpectedly continued after root selection")
			}
			receipt := filepath.Join(evidence, "result.json")
			expectedReceiptFailure := scenario.failure
			if scenario.failure == "" {
				expectedReceiptFailure = "Synthetic fixture owner stops before launching subject"
			}
			checkNativeFixtureSelection(t, receipt, output, selected, scenario.failure, expectedReceiptFailure)
			if output, err := runNativeFixturePowerShell(t, pwsh, env, wrapper, "-Mode", "finally"); err != nil {
				t.Fatalf("finalize runner evidence: %v\n%s", err, output)
			}
		})
	}
}

func nativeFixtureTestTemp(t *testing.T) string {
	t.Helper()
	temp := t.TempDir()
	input, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		t.Fatal(err)
	}
	// Hosted Go builds can inherit an 8.3 TEMP path. Expand the existing
	// directory before deriving children for the wrapper's canonical check.
	buffer := make([]uint16, 32768)
	n, err := windows.GetLongPathName(input, &buffer[0], uint32(len(buffer)))
	if err != nil || n == 0 || n >= uint32(len(buffer)) {
		t.Fatalf("expand test temp %q: length %d, error %v", temp, n, err)
	}
	path := windows.UTF16ToString(buffer[:n])
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || filepath.Clean(path) != path {
		t.Fatalf("test temp %q did not resolve to an ordinary canonical DOS path: %q", temp, path)
	}
	return path
}

func checkNativeFixtureSelection(t *testing.T, receipt, output, selected, failure, receiptFailure string) {
	t.Helper()
	if failure == "" {
		if !strings.Contains(output, "selected fixture root="+selected+"\n") {
			t.Fatalf("owner did not receive eligible fixture root %q\n%s", selected, output)
		}
	} else if !strings.Contains(output, failure) || strings.Contains(output, "selected fixture root=") {
		t.Fatalf("expected failure %q before owner launch\n%s", failure, output)
	}
	raw, err := os.ReadFile(receipt)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		TestStatus string `json:"test_status"`
		Failure    string `json:"failure"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.TestStatus != "not_launched" || result.Failure != receiptFailure {
		t.Fatalf("evidence receipt did not preserve the unlaunched subject: %+v", result)
	}
}

func runNativeFixturePowerShell(t *testing.T, executable string, environment []string, arguments ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	args := append([]string{"-NoLogo", "-NoProfile", "-NonInteractive", "-File"}, arguments...)
	command := exec.CommandContext(ctx, executable, args...)
	command.Env = append(os.Environ(), environment...)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("fixture PowerShell timed out: %v\n%s", ctx.Err(), output)
	}
	return strings.ReplaceAll(string(output), "\r\n", "\n"), err
}

// Only the host volume observations and owner launch are replaced. The
// wrapper's real commands and receipt still run in separate processes.
const nativeFixtureTestAdapter = `
param([string]$Source,[string]$Destination)
$ErrorActionPreference='Stop'
$tokens=$null; $parseErrors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($Source,[ref]$tokens,[ref]$parseErrors)
if ($parseErrors.Count -gt 0) { throw ($parseErrors -join ' | ') }
$body=[IO.File]::ReadAllText($Source)
$replacements=@{
  'Get-UserFixtureTemp' = 'function Get-UserFixtureTemp { $env:LOPPER_FIXTURE_TEST_USER_TEMP }'
  'Get-FixtureDrive' = @'
function Get-FixtureDrive([string]$Parent) {
  $format = if ($Parent -ceq $env:RUNNER_TEMP) { $env:LOPPER_FIXTURE_TEST_RUNNER_FORMAT } else { $env:LOPPER_FIXTURE_TEST_USER_FORMAT }
  [pscustomobject]@{
    DriveFormat=if ($format -ceq 'remote') { 'NTFS' } else { $format }
    DriveType=if ($format -ceq 'remote') { [IO.DriveType]::Network } else { [IO.DriveType]::Fixed }
  }
}
'@
  'Invoke-Owner' = @'
function Invoke-Owner {
  [Console]::Error.WriteLine("selected fixture root=$TrustedRoot")
  throw 'Synthetic fixture owner stops before launching subject'
}
'@
}
foreach ($definition in $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst]},$false)) {
  if ($definition.Name -ceq 'Get-NativeDirectoryIdentity') {
    $original = $definition.Extent.Text
    $body=$body.Replace($original,$original.Insert($original.IndexOf('{')+1,' if ($Path -ceq $env:LOPPER_FIXTURE_TEST_UNAVAILABLE_ID) { throw "Unavailable test identity" } '))
  }
  if ($replacements.ContainsKey($definition.Name)) { $body=$body.Replace($definition.Extent.Text,$replacements[$definition.Name]) }
}
[IO.File]::WriteAllText($Destination,$body)
`
