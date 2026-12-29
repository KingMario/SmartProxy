# Internal helper for service.ps1 Upgrade. The caller verifies the SCM path.
param([Parameter(Mandatory)][string]$Root, [Parameter(Mandatory)][string]$Source)
$ErrorActionPreference='Stop'
$exe=Join-Path $Root 'SmartProxy-Service.exe'
$stage=Join-Path $Root ("upgrade-{0}.tmp" -f [guid]::NewGuid())
$stamp=Get-Date -Format 'yyyyMMddHHmmss'
$backup=Join-Path $Root "previous-$stamp.exe"

function Start-CheckedService {
    Start-Service -Name SmartProxy
    # SmartProxy reports Running only after initializing its listeners.
    if ((Get-Service -Name SmartProxy).Status -ne 'Running') {
        throw 'SmartProxy did not reach Running'
    }
}

function Remove-OldServiceBackups {
    # Always retain this rollback point, even after a system clock change.
    $older=Get-ChildItem -LiteralPath $Root -File | Where-Object {
        $_.Name -cmatch '^previous-[0-9]{14}\.exe$' -and
        $_.FullName -ne $backup -and
        -not ($_.Attributes -band [IO.FileAttributes]::ReparsePoint)
    } | Sort-Object Name -Descending | Select-Object -Skip 1
    foreach ($file in $older) {
        try {Remove-Item -LiteralPath $file.FullName}
        catch {Write-Warning "Cannot remove $($file.Name): $_"}
    }
}

$sourcePath=(Get-Item -LiteralPath $Source).FullName
$lock=[IO.FileStream]::new((Join-Path $Root 'upgrade.lock'),[IO.FileMode]::CreateNew,
    [IO.FileAccess]::Write,[IO.FileShare]::None,4096,[IO.FileOptions]::DeleteOnClose)
try {
    if (Test-Path -LiteralPath $backup) {throw 'Backup already exists for this second'}
    [IO.File]::Copy($sourcePath,$stage)
    if ((Get-FileHash -LiteralPath $stage).Hash -eq (Get-FileHash -LiteralPath $exe).Hash) {
        Write-Output 'Service is already up to date'
        return
    }
    Stop-Service -Name SmartProxy
    $replaced=$false
    try {
        [IO.File]::Replace($stage,$exe,$backup)
        $replaced=$true
        Start-CheckedService
    } catch {
        $failure=$_
        if ($replaced) {
            Stop-Service -Name SmartProxy
            [IO.File]::Replace($backup,$exe,$stage)
        }
        Start-CheckedService
        throw $failure
    }
    try {Remove-OldServiceBackups}
    catch {Write-Warning "Service upgraded but backup cleanup failed: $_"}
} finally {
    $lock.Dispose()
    if (Test-Path -LiteralPath $stage) {Remove-Item -LiteralPath $stage}
}
