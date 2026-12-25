# Build a current-user MSI from the existing portable EXE with WiX Toolset 3.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
Push-Location (Split-Path -Parent $PSScriptRoot)
$work = Join-Path ([IO.Path]::GetTempPath()) ('SuSearch-wix-' + [guid]::NewGuid().ToString('N'))
try {
    $bin = if ($env:WIX) { Join-Path $env:WIX 'bin' } else { Split-Path (Get-Command candle.exe).Source }
    $version = [version](Get-Item 'dist\ZColin_SuSearch.exe').VersionInfo.FileVersion
    # MSI compares three fields and limits them to 255, 255 and 65535.
    if ($version.Major -lt 2000 -or $version.Major -gt 2255 -or $version.Revision -notin (0..999)) {
        throw "Unsupported EXE version: $version"
    }
    $msiVersion = '{0}.{1}.{2}' -f ($version.Major-2000), $version.Minor, ($version.Build*1000+$version.Revision)
    $code = 'A75508C9-08C8-49A4-B4B7-{0:D4}{1:D2}{2:D2}{3:D4}' -f $version.Major,$version.Minor,$version.Build,$version.Revision
    [void][IO.Directory]::CreateDirectory($work)
    $rtf = Join-Path $work 'license.rtf'
    $license = Get-Content -LiteralPath 'LICENSE' -Raw -Encoding utf8
    $license = $license.Replace('\','\\').Replace('{','\{').Replace('}','\}').Replace([string][char]0x2014,'\emdash ')
    $license = $license.Replace("`r",'').Replace("`n","\par`n")
    [IO.File]::WriteAllText($rtf, '{\rtf1\ansi{\fonttbl{\f0 Segoe UI;}}\f0\fs18 ' + $license + '}', [Text.Encoding]::ASCII)
    $obj = Join-Path $work 'SuSearch.wixobj'
    & "$bin\candle.exe" -nologo -arch x64 "-dProductCode=$code" "-dAppVersion=$version" "-dMsiVersion=$msiVersion" "-dLicenseFile=$rtf" -out $obj installer\SuSearch.wxs
    if ($LASTEXITCODE) { throw 'WiX compilation failed' }
    # ICE64 would require removing the shared LocalAppData\Programs folder.
    # Only the empty SuSearch child is ours to remove.
    & "$bin\light.exe" -nologo -spdb -sice:ICE64 -ext WixUIExtension -cultures:zh-cn -out dist\ZColin_SuSearch_Setup.msi $obj
    if ($LASTEXITCODE) { throw 'MSI linking failed' }
    Write-Host "SuSearch $version -> MSI $msiVersion"
} finally {
    if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force }
    Pop-Location
}
