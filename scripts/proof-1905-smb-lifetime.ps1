# Isolated native provider observation. These are synthetic, current-account-only
# shares on this disposable hosted machine, never an existing share or user data.
Set-StrictMode -Version Latest
$ErrorActionPreference='Stop'
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
$account=$identity.Name
$sid=$identity.User
function ObservedShare($name,$path) {
  $share=Get-SmbShare -Name $name -ErrorAction Stop
  if ($share.Name -cne $name -or $share.Path -cne $path -or -not $share.Temporary) { throw 'Synthetic share identity changed; retain' }
  $rules=@(Get-SmbShareAccess -Name $name -ErrorAction Stop)
  if ($rules.Count -ne 1 -or $rules[0].AccessControlType -ne 'Allow' -or $rules[0].AccessRight -ne 'Full' -or ([Security.Principal.NTAccount]::new($rules[0].AccountName).Translate([Security.Principal.SecurityIdentifier])).Value -cne $sid.Value) { throw 'Synthetic share ACL drift; retain' }
  if ($share.CurrentUsers -isnot [uint32]) {throw 'Synthetic share count unavailable; retain'}
  $share
}
function MatchingOpens($path) {
  $prefix=$path.TrimEnd('\')+'\'
  $matches=0
  foreach($item in @(Get-SmbOpenFile -IncludeHidden -ErrorAction Stop)){
    if ([string]::IsNullOrWhiteSpace($item.Path) -or -not [IO.Path]::IsPathFullyQualified($item.Path)) { throw 'Open-file observation unavailable; retain' }
    $p=[IO.Path]::GetFullPath($item.Path)
    if($p.Equals($path,[StringComparison]::OrdinalIgnoreCase) -or $p.StartsWith($prefix,[StringComparison]::OrdinalIgnoreCase)){$matches++}
  }
  $matches
}
function Snapshot($name,$path,$stage,$scheme) {
  $s=ObservedShare $name $path
  $connections=@(Get-SmbConnection -ErrorAction Stop | Where-Object {$_.ShareName -ceq $name})
  $numOpens=$null
  if($connections.Count -eq 0){$numOpens=0}
  elseif(@($connections|Where-Object{$null -eq $_.PSObject.Properties['NumOpens']}).Count -eq 0){$numOpens=($connections|Measure-Object -Property NumOpens -Sum).Sum}
  $result=[ordered]@{scheme=$scheme;stage=$stage;users=[uint32]$s.CurrentUsers;connections=$connections.Count;client_opens=$numOpens}
  $result|ConvertTo-Json -Compress|Write-Host
  $result
}
function Exercise([string]$scheme) {
  $nonce=[guid]::NewGuid().ToString('N')
  $name="lopper-1905-proof-$nonce"
  $path=Join-Path $env:RUNNER_TEMP $name
  if(Test-Path -LiteralPath $path){throw 'Unexpected proof path'}
  New-Item -ItemType Directory -Path $path|Out-Null
  $acl=[Security.AccessControl.DirectorySecurity]::new()
  $acl.SetOwner($sid);$acl.SetAccessRuleProtection($true,$false)
  $inherit=[Security.AccessControl.InheritanceFlags]::ContainerInherit -bor [Security.AccessControl.InheritanceFlags]::ObjectInherit
  $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($sid,'FullControl',$inherit,'None','Allow'))
  Set-Acl -LiteralPath $path -AclObject $acl
  $file=Join-Path $path 'synthetic.txt';[IO.File]::WriteAllText($file,'owned proof')
  New-SmbShare -Name $name -Path $path -Temporary -FullAccess $account -ErrorAction Stop|Out-Null
  $unc="\\localhost\$name"
  $mappingCreated=$false
  try {
    $null=Snapshot $name $path 'created' $scheme
    if($scheme -eq 'explicit'){
      if(@(Get-SmbMapping -ErrorAction Stop|Where-Object{$_.RemotePath -ceq $unc}).Count -ne 0){throw 'Unexpected existing mapping; retain'}
      New-SmbMapping -RemotePath $unc -Persistent:$false -ErrorAction Stop|Out-Null
      if(@(Get-SmbMapping -ErrorAction Stop|Where-Object{$_.RemotePath -ceq $unc}).Count -ne 1){throw 'Mapping creation unavailable; retain'}
      $mappingCreated=$true
    }
    $env:LOPPER_1905_SYNTHETIC_FILE="$unc\synthetic.txt"
    & pwsh -NoLogo -NoProfile -NonInteractive -Command 'if([IO.File]::ReadAllText($env:LOPPER_1905_SYNTHETIC_FILE) -cne "owned proof"){exit 1}; exit 0'
    if($LASTEXITCODE -ne 0){throw 'Synthetic child read failed'}
    Remove-Item Env:LOPPER_1905_SYNTHETIC_FILE
    $null=Snapshot $name $path 'child-exited' $scheme
    foreach($delay in @(1,2,5,10)) {
      Start-Sleep -Seconds $delay
      $null=Snapshot $name $path "after-$delay-seconds" $scheme
    }
    $openCount=MatchingOpens $path
    [ordered]@{scheme=$scheme;stage='pre-disposal';server_open_files=$openCount}|ConvertTo-Json -Compress|Write-Host
    if($mappingCreated){
      # Remove only the exact explicit, nonpersistent mapping this exercise
      # created. Never force or touch another mapping, share or session.
      $s=Snapshot $name $path 'before-mapping-disposal' $scheme
      if($openCount -eq 0 -and $s.client_opens -eq 0 -and @(Get-SmbMapping -ErrorAction Stop|Where-Object{$_.RemotePath -ceq $unc}).Count -eq 1){
        Remove-SmbMapping -RemotePath $unc -Confirm:$false -ErrorAction Stop
        $mappingCreated=$false
        Start-Sleep -Seconds 1
        $null=Snapshot $name $path 'mapping-disposed' $scheme
      } else {Write-Host 'Owned mapping retained: opens or mapping identity not verified'}
    }
    $final=Snapshot $name $path 'final' $scheme
    if($final.users -eq 0 -and $final.connections -eq 0 -and (MatchingOpens $path) -eq 0 -and -not $mappingCreated){
      $second=Snapshot $name $path 'final-recheck' $scheme
      if($second.users -ne 0 -or $second.connections -ne 0 -or (MatchingOpens $path) -ne 0){Write-Host "Synthetic allocation retained: recheck no longer quiescent";return}
      if((ObservedShare $name $path).CurrentUsers -ne 0){Write-Host "Synthetic allocation retained: final count changed";return}
      Remove-SmbShare -Name $name -Confirm:$false -ErrorAction Stop
      if(Test-Path -LiteralPath $file){Remove-Item -LiteralPath $file}
      Remove-Item -LiteralPath $path
      Write-Host "Synthetic $scheme allocation removed only after zero users/connections/opens"
    } else { Write-Host "Synthetic $scheme allocation retained in disposable runner; no cleanup success claimed" }
  } catch {
    Write-Host "Synthetic $scheme observation unavailable or retained ($($_.Exception.GetType().Name)); no cleanup success claimed"
  }
}
Exercise 'implicit'
Exercise 'explicit'
