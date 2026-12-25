# Run only in a fresh github-hosted Windows runner workspace.
$ErrorActionPreference = 'Stop'
if (-not $IsWindows -or $env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
    throw 'Refusing to install outside a GitHub-hosted Windows runner'
}
$msi = (Resolve-Path -LiteralPath '.\ZColin_SuSearch_Setup.msi').Path
$hash = (Get-FileHash -LiteralPath '.\ZColin_SuSearch.exe' -Algorithm SHA256).Hash
$root = Join-Path $env:LOCALAPPDATA 'Programs\SuSearch'
$exe = Join-Path $root 'ZColin_SuSearch.exe'
$link = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\SuSearch.lnk'
$run = [guid]::NewGuid().ToString('N')
$data = Join-Path $root "SuSearchData\probe-$run.txt"

function Read-MsiProperties {
    $wi = New-Object -ComObject WindowsInstaller.Installer
    $db = $wi.GetType().InvokeMember('OpenDatabase','InvokeMethod',$null,$wi,@($msi,0))
    $view = $db.GetType().InvokeMember('OpenView','InvokeMethod',$null,$db,@('SELECT `Property`, `Value` FROM `Property`'))
    $view.Execute()
    $fields = @{}
    while ($record = $view.Fetch()) { $fields[$record.StringData(1)] = $record.StringData(2) }
    $view.Close()
    return $fields
}
$props = Read-MsiProperties
$code = $props.ProductCode
if ($code -notmatch '^\{[0-9A-F-]{36}\}$' -or $props.ProductName -notmatch 'SuSearch') { throw 'Unexpected MSI identity' }
# Enumerate Windows Installer product contexts directly, not a guessed ARP path.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class InstallerContext {
    [DllImport("msi.dll",CharSet=CharSet.Unicode)]
    static extern uint MsiEnumProductsEx(string code,string sid,uint scopes,uint index,StringBuilder product,out uint context,IntPtr user,IntPtr length);
    public static int Query(string code) {
        uint ctx;
        var p=new StringBuilder(39);
        uint ret=MsiEnumProductsEx(code,null,7,0,p,out ctx,IntPtr.Zero,IntPtr.Zero);
        if (ret==259) return 0;
        if (ret!=0 || !string.Equals(p.ToString(),code,StringComparison.OrdinalIgnoreCase))
            throw new Exception("MSI enumeration failed: "+ret);
        uint next;
        if (MsiEnumProductsEx(code,null,7,1,p,out next,IntPtr.Zero,IntPtr.Zero)!=259)
            throw new Exception("Duplicate registrations");
        return (int)ctx;
    }
}
'@
if ((Test-Path -LiteralPath $root) -or (Test-Path -LiteralPath $link) -or [InstallerContext]::Query($code)) {
    throw 'Existing SuSearch files or registration found. No changes made.'
}
function Invoke-MsiCheck([string]$Action) {
    $log = Join-Path $env:RUNNER_TEMP "SuSearch-$run-$Action.log"
    $line = '/{0} "{1}" /qn /norestart /L*v "{2}"' -f $Action,$msi,$log
    $p = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $line -PassThru
    if (-not $p.WaitForExit(90000) -or $p.ExitCode -notin 0,3010) {
        if (Test-Path -LiteralPath $log) {
            Select-String -LiteralPath $log -Pattern 'Return value 3|Error [0-9]{3,}|MainEngineThread is returning|Installation failed' -Context 2,0 |
                Select-Object -Last 6 | Out-String | Write-Host
        }
        throw "msiexec /$Action failed or timed out, exit=$($p.ExitCode)"
    }
}
function Assert-Install {
    if ((Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -ne $hash) { throw 'Installed EXE mismatch' }
    if (-not (Test-Path -LiteralPath $link -PathType Leaf)) { throw 'Missing Start menu shortcut' }
    $context = [InstallerContext]::Query($code)
    Write-Host "Windows Installer context=$context"
    if ($context -ne 2) { throw 'Expected a current-user unmanaged registration' }
    $marker = Get-ItemPropertyValue -LiteralPath 'HKCU:\Software\ZotinColin\SuSearch' -Name InstalledVersion
    if ($marker -ne (Get-Item $exe).VersionInfo.FileVersion) { throw 'Per-user version mismatch' }
}
Invoke-MsiCheck i
try {
    Assert-Install
    Write-Host 'PASS per-user installation, SHA256, shortcut and uninstall entry'
    [void][IO.Directory]::CreateDirectory((Split-Path -Parent $data))
    [void](New-Item -Path $data -ItemType File)
    Invoke-MsiCheck fa
    Assert-Install
    if ((Get-Item -LiteralPath $data).Length -ne 0) { throw 'Repair changed user data' }
    Write-Host 'PASS forced repair retained data and exactly one registration'
} finally {
    Invoke-MsiCheck x
}
if ((Test-Path -LiteralPath $exe) -or (Test-Path -LiteralPath $link) -or [InstallerContext]::Query($code)) {
    throw 'Uninstall left application files or registration'
}
if ((Get-Item -LiteralPath $data).Length -ne 0) { throw 'Uninstall changed user data' }
Write-Host 'PASS uninstall removed application, shortcut and registration, retaining user data'
