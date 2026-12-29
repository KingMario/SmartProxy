#Requires -RunAsAdministrator
param([ValidateSet('Install','Upgrade','Remove')][string]$Action='Install',
      [string]$Source="$PSScriptRoot\SmartProxy-Service.exe")
$ErrorActionPreference='Stop'
$root=Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'SmartProxy Service'
$state="$root\state"
$exe="$root\SmartProxy-Service.exe"
$run='HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$binary='"{0}" -service -state-dir "{1}"' -f $exe,$state
$tray='"{0}" -tray -state-dir "{1}"' -f $exe,$state
$previous=(Get-ItemProperty $run).SmartProxy
function Restore-Login {
    $saved=Get-Content "$root\login.json" -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($saved.sid -ne $sid) {throw 'Use the original operator account'}
    if ((Get-ItemProperty $run).SmartProxy -eq $tray) {
        if ($saved.value) {Set-ItemProperty $run SmartProxy $saved.value}
        else {Remove-ItemProperty $run SmartProxy}
    }
}
function Remove-Registration {
    Stop-Service SmartProxy
    sc.exe delete SmartProxy
    if ($LASTEXITCODE) {throw 'Service removal failed'}
}
if ($Action -in 'Remove','Upgrade') {
    $svc=Get-CimInstance Win32_Service -Filter "Name='SmartProxy'"
    if ($svc.PathName -ne $binary) {throw 'Unexpected service path'}
    if ($Action -eq 'Upgrade') {
        if ($svc.State -ne 'Running') {throw 'Start SmartProxy before upgrading'}
        if ((Get-Item -LiteralPath $root).Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw 'Unexpected service directory link'
        }
        & "$PSScriptRoot\upgrade-service.ps1" -Root $root -Source $Source
        return
    }
    Restore-Login
    Remove-Registration
    return
}
if (Get-Service -Name SmartProxy -ErrorAction SilentlyContinue) {throw 'Already installed'}
if (Get-Process SmartProxy,SmartProxy-Service -ErrorAction SilentlyContinue) {throw 'Exit the desktop app and tray first'}
if (Test-Path $root) {throw 'Archive the existing installation directory first'}
New-Item -ItemType Directory -Path $root | Out-Null
Copy-Item -LiteralPath $Source -Destination $exe
@{sid=$sid;value=$previous} | ConvertTo-Json | Set-Content "$root\login.json" -Encoding UTF8
New-Service -Name SmartProxy -BinaryPathName $binary -StartupType Manual | Out-Null
try {
    sc.exe config SmartProxy obj= 'NT AUTHORITY\LocalService'
    if ($LASTEXITCODE) {throw 'Cannot select LocalService'}
    sc.exe sidtype SmartProxy unrestricted
    if ($LASTEXITCODE) {throw 'Cannot enable service SID'}
    New-Item -ItemType Directory -Path $state | Out-Null
    icacls.exe $state /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' 'NT SERVICE\SmartProxy:(OI)(CI)M' "*${sid}:(OI)(CI)RX"
    if ($LASTEXITCODE) {throw 'Cannot secure state directory'}
    $file="$HOME\.smart-proxy\config.json"
    if (Test-Path $file) {
        $cfg=Get-Content $file -Raw -Encoding UTF8 | ConvertFrom-Json
        $settings=@{port=[int]$cfg.port;autoStart=[bool]$cfg.autoStart;verboseLog=[bool]$cfg.verboseLog}
        if ($settings.port -lt 1 -or $settings.port -gt 65535) {throw 'Invalid port'}
        if ($cfg.interfaceRules) { $settings.interfaceRules=$cfg.interfaceRules }
        if ($cfg.hybrid) { $settings.hybrid=$cfg.hybrid }
        [IO.File]::WriteAllText("$state\config.json", ($settings | ConvertTo-Json -Depth 5))
    }
    Start-Service SmartProxy
    Set-Service SmartProxy -StartupType Automatic
    sc.exe failure SmartProxy reset= 86400 actions= restart/5000/restart/15000/restart/60000
    if ($LASTEXITCODE) {throw 'Cannot configure recovery'}
    Set-ItemProperty $run SmartProxy $tray
} catch {
    Restore-Login
    Remove-Registration
    throw
}
