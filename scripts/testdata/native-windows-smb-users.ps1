param([string]$Source)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$tokens = $null
$parseErrors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($Source, [ref]$tokens, [ref]$parseErrors)
if ($parseErrors.Count -ne 0) { throw ($parseErrors -join ' | ') }
$guard = $ast.Find({
    param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -ceq 'Assert-NoObservedUse'
}, $false)
if ($null -eq $guard) { throw 'SMB use guard missing' }
. ([scriptblock]::Create($guard.Extent.Text))

# Model only the share observation. The next guard throws a sentinel so the
# probe can detect when the production count check lets execution continue.
$script:allocation = [pscustomobject]@{share='fixture'; path='fixture'}
function Get-ObservedShare { $script:observedShare }
function Get-ObservedShareAccess { throw 'SMB ACL check reached' }

$unavailable = 'SMB share user count unavailable; RETENTION'
$occupied = 'SMB share has current users; RETENTION'
$cases = @(
    @{name='zero'; count=[uint32]0; expected='SMB ACL check reached'}
    @{name='occupied'; count=[uint32]1; expected=$occupied}
    @{name='largest count'; count=[uint32]::MaxValue; expected=$occupied}
    @{name='missing'; expected=$unavailable}
    @{name='null'; count=$null; expected=$unavailable}
    @{name='malformed'; count='unexpected'; expected=$unavailable}
    @{name='string zero'; count='0'; expected=$unavailable}
    @{name='fraction'; count=0.1; expected=$unavailable}
)
$failures = foreach ($case in $cases) {
    $script:observedShare = [pscustomobject]@{Name='fixture'; Path='fixture'; Temporary=$true}
    if ($case.ContainsKey('count')) {
        $script:observedShare | Add-Member -NotePropertyName CurrentUsers -NotePropertyValue $case.count
    }
    $observed = ''
    try { Assert-NoObservedUse } catch { $observed = $_.Exception.Message }
    if ($observed -cne $case.expected) { "$($case.name): expected '$($case.expected)', got '$observed'" }
}
if ($failures) { throw ($failures -join "`n") }

# Exercise the same production wait logic without sleeping or touching SMB.
# The hosted native owner fixture independently exercises these controls.
foreach ($functionName in @('Wait-ObservedShareIdle','Get-VerifiedShareIdleCount','Wait-ShareIdlePoll','Get-TextDigest','Assert-Deadline')) {
    $definition = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -ceq $functionName
    }, $false)
    if ($null -eq $definition) { throw "Wait guard function $functionName missing" }
    . ([scriptblock]::Create($definition.Extent.Text))
}
$identity=[Security.Principal.WindowsIdentity]::GetCurrent()
$SID=$identity.User.Value
$script:allocation=[pscustomobject]@{share='fixture';path='fixture';share_acl_sha256=(Get-TextDigest "$SID|Allow|Full")}
$script:SelfTestActive=$true
$script:SelfTestAdapter=[pscustomobject]@{
    trace=[Collections.Generic.List[string]]::new()
    idleAfterPoll=2
    share=[pscustomobject]@{Name='fixture';Path='fixture';Temporary=$true;CurrentUsers=[uint32]1}
}
$script:observedShare=$script:SelfTestAdapter.share
$script:aclReads=0
$script:sessionReads=0
function Get-ObservedShareAccess {
    $script:aclReads++
    [pscustomobject]@{AccountName=$identity.Name;AccessControlType='Allow';AccessRight='Full'}
}
function Assert-NoObservedSessions { $script:sessionReads++ }
$Mode='self-test'
Assert-NoObservedUse -WaitForIdle
Assert-NoObservedUse
if ($script:observedShare.CurrentUsers -ne 0 -or $script:sessionReads -ne 2 -or $script:aclReads -lt 4 -or $script:SelfTestAdapter.trace.Count -ne 2) {
    throw 'Transient count did not reach both complete zero-use checks'
}
$script:SelfTestAdapter.idleAfterPoll=0
$script:SelfTestAdapter.trace.Clear()
$script:observedShare.CurrentUsers=[uint32]1
$observed=''
try { Assert-NoObservedUse -WaitForIdle } catch { $observed=$_.Exception.Message }
if ($observed -cne $occupied -or $script:SelfTestAdapter.trace.Count -ne 30 -or $script:sessionReads -ne 2) {
    throw "Occupied share did not retain within the polling bound: $observed"
}
