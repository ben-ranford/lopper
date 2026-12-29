# Disposable hosted runner, one new synthetic local share; no existing share touched.
Set-StrictMode -Version Latest
$ErrorActionPreference='Stop'
$tokens=$null;$parseErrors=$null
$source=Join-Path $PSScriptRoot 'native-windows-hook-fixture.ps1'
$ast=[Management.Automation.Language.Parser]::ParseFile($source,[ref]$tokens,[ref]$parseErrors)
if($parseErrors.Count -ne 0){throw ($parseErrors -join ' | ')}
$names=@('Assert-Deadline','Get-ObservedShare','Get-ObservedShareAccess','Get-ObservedOpenFiles','Get-ObservedConnections','Get-TextDigest','Test-PathWithinRoot','Assert-NoObservedSessions','Get-VerifiedShareIdleCount','Wait-ShareIdlePoll','Wait-ObservedShareIdle','Assert-NoObservedUse')
foreach($name in $names){
  $node=$ast.Find({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -ceq $name},$false)
  if($null -eq $node){throw "Missing $name"}
  . ([scriptblock]::Create($node.Extent.Text))
}
$script:SelfTestActive=$false
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
$SID=$identity.User.Value
$name='lopper-1905-regression-'+[guid]::NewGuid().ToString('N')
$path=Join-Path $env:RUNNER_TEMP $name
if(Test-Path -LiteralPath $path){throw 'Unexpected existing path'}
[IO.Directory]::CreateDirectory($path)|Out-Null
$acl=[Security.AccessControl.DirectorySecurity]::new()
$acl.SetOwner($identity.User);$acl.SetAccessRuleProtection($true,$false)
$inherit=[Security.AccessControl.InheritanceFlags]::ContainerInherit -bor [Security.AccessControl.InheritanceFlags]::ObjectInherit
$acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($identity.User,'FullControl',$inherit,'None','Allow'))
Set-Acl -LiteralPath $path -AclObject $acl
$file=Join-Path $path 'synthetic.txt';[IO.File]::WriteAllText($file,'owned proof')
New-SmbShare -Name $name -Path $path -Temporary -FullAccess $identity.Name -ErrorAction Stop|Out-Null
$script:allocation=[pscustomobject]@{share=$name;path=$path;share_acl_sha256=(Get-TextDigest "$SID|Allow|Full")}
$Mode='finally'
$DeadlineUTC=[DateTimeOffset]::UtcNow.AddSeconds(240).ToString('o')
try {
  $env:LOPPER_1905_SYNTHETIC_FILE="\\localhost\$name\synthetic.txt"
  & pwsh -NoLogo -NoProfile -NonInteractive -Command 'if([IO.File]::ReadAllText($env:LOPPER_1905_SYNTHETIC_FILE) -cne "owned proof"){exit 1}; exit 0'
  if($LASTEXITCODE -ne 0){throw 'Synthetic child read failed'}
  Remove-Item Env:LOPPER_1905_SYNTHETIC_FILE
  $initial=Get-ObservedShare
  [ordered]@{stage='child-exit';users=$initial.CurrentUsers}|ConvertTo-Json -Compress|Write-Host
  if($initial.CurrentUsers -isnot [uint32] -or $initial.CurrentUsers -eq 0){throw 'Did not reproduce occupied observation; no regression proof'}
  $strict=''
  try {Assert-NoObservedUse} catch {$strict=$_.Exception.Message}
  if($strict -cne 'SMB share has current users; RETENTION'){throw "Baseline strict guard unexpected: $strict"}
  $timer=[Diagnostics.Stopwatch]::StartNew()
  Assert-NoObservedUse -WaitForIdle
  Assert-Deadline
  Assert-NoObservedUse
  Assert-Deadline
  [ordered]@{stage='two-strict-zero-observations';elapsed_seconds=$timer.Elapsed.TotalSeconds;users=(Get-ObservedShare).CurrentUsers}|ConvertTo-Json -Compress|Write-Host
  Remove-SmbShare -Name $name -Confirm:$false -ErrorAction Stop
  [IO.File]::Delete($file);[IO.Directory]::Delete($path,$false)
} catch {Write-Warning 'Synthetic allocation retained on any ambiguous evidence';throw}
