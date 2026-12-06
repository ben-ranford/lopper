//go:build windows && regressionproof

package scripts

import (
	"path/filepath"
	"testing"
)

func TestNativeWindowsSMBUserCountDiagnostics(t *testing.T) {
	const pwsh = `C:\Program Files\PowerShell\7\pwsh.exe`
	source, err := filepath.Abs("native-windows-hook-fixture.ps1")
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join("testdata", "native-windows-smb-users.ps1")
	if output, err := runNativeFixturePowerShell(t, pwsh, nil, probe, source); err != nil {
		t.Fatalf("verify SMB user count diagnostics: %v\n%s", err, output)
	}
}
