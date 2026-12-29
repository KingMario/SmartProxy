# Real file replacement in an isolated directory, no SCM or admin access.
$ErrorActionPreference='Stop'
$dir=[IO.Directory]::CreateDirectory((Join-Path $env:TEMP ([guid]::NewGuid().ToString())))
$live=Join-Path $dir.FullName 'SmartProxy-Service.exe'
$build=Join-Path $dir.FullName 'build.exe'
$mock=@{stamp='';running=$true;stops=0}
function Get-Date($Format) { $mock.stamp }
function Stop-Service($Name) { $mock.running=$false; $mock.stops++ }
function Start-Service($Name) {
    if ([IO.File]::ReadAllText($live) -eq 'broken') {throw 'mock startup failure'}
    $mock.running=$true
}
function Get-Service($Name) {
    if ($mock.running) {return @{Status='Running'}}
    return @{Status='Stopped'}
}
function Invoke-TestUpgrade($stamp,$version) {
    $mock.stamp=$stamp
    [IO.File]::WriteAllText($build,$version)
    & "$PSScriptRoot\upgrade-service.ps1" -Root $dir.FullName -Source $build
}
function Assert-Backups($expected) {
    $copies=Get-ChildItem -LiteralPath $dir.FullName -File |
        Where-Object Name -Match '^previous-[0-9]{14}\.exe$' | Sort-Object Name
    $actual=($copies | ForEach-Object {[IO.File]::ReadAllText($_.FullName)}) -join ','
    if ($actual -ne $expected) {throw "Unexpected backups: $actual"}
}
try {
    [IO.File]::WriteAllText($live,'a')
    $keep=@('previous-custom.exe','config-20260101000000.bak','route-history.json')
    foreach ($name in $keep) {[IO.File]::WriteAllText((Join-Path $dir.FullName $name),'keep')}
    Invoke-TestUpgrade 20260101000001 'b'
    Assert-Backups 'a'
    Invoke-TestUpgrade 20260101000002 'c'
    Invoke-TestUpgrade 20260101000003 'd'
    Assert-Backups 'b,c'
    Invoke-TestUpgrade 20260101000004 'd'
    if ($mock.stops -ne 3) {throw 'Identical build restarted service'}
    try {
        Invoke-TestUpgrade 20260101000005 'broken'
        throw 'Expected upgrade failure'
    } catch {if ($_.Exception.Message -ne 'mock startup failure') {throw}}
    Assert-Backups 'b,c'
    if (!$mock.running -or [IO.File]::ReadAllText($live) -ne 'd') {throw 'Rollback failed'}
    foreach ($name in $keep) {
        if ([IO.File]::ReadAllText((Join-Path $dir.FullName $name)) -ne 'keep') {throw $name}
    }
    if ($dir.GetFiles('*.tmp').Count -or $dir.GetFiles('*.lock').Count) {throw 'Upgrade debris'}
    'Upgrade tests passed'
} finally {
    foreach ($file in $dir.GetFiles()) {Remove-Item -LiteralPath $file.FullName}
    $dir.Delete()
}
