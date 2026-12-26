# Installs, updates and uninstalls Rihtim with the setup, as a user without administrator rights would.
# It changes the account it runs in: for CI, not for a computer with Rihtim on it.
#   pwsh installer/windows/test.ps1 -Setup <rihtim-windows-amd64-setup.exe>
param([Parameter(Mandatory)][string]$Setup)
$ErrorActionPreference = 'Stop'

$dir = "$env:LOCALAPPDATA\Programs\Rihtim"
$app = "$dir\rihtim-desktop.exe"
$name = "R$([char]0x131)ht$([char]0x131)m"
$shortcut = "$([Environment]::GetFolderPath('Programs'))\$name.lnk"
$uninstallKeys = 'Software\Microsoft\Windows\CurrentVersion\Uninstall'
$logs = Join-Path ([IO.Path]::GetTempPath()) 'rihtim-setup.log'

function Check([bool]$ok, [string]$what) {
    if (-not $ok) {
        if (Test-Path $logs) { Get-Content $logs -Tail 60 | Out-Host }
        throw "FAILED: $what"
    }
    Write-Host "ok: $what"
}

# The user's PATH as it is written, %VARIABLES% not expanded.
function UserPath { (Get-Item 'HKCU:\Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames') }
function Entries { @((UserPath) -split ';' | Where-Object { $_ -eq $dir }).Count }
function Installed { @(Get-ChildItem "HKCU:\$uninstallKeys" -ErrorAction SilentlyContinue | Where-Object { $_.GetValue('DisplayName') -eq $name }) }
function Run([string]$exe, [string[]]$more) {
    $p = Start-Process $exe -ArgumentList (@('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$logs`"") + $more) -PassThru
    if (-not $p.WaitForExit(300000)) { $p.Kill(); throw "$exe did not end in 5 minutes" }
    $p.ExitCode
}

Check (-not (Test-Path $dir)) 'nothing is installed before'
$oldPath = '%USERPROFILE%\bin;C:\Some Tools'
Set-ItemProperty 'HKCU:\Environment' Path $oldPath -Type ExpandString

# What the app keeps, shared with the portable version.
$settings = "$env:APPDATA\rihtim"
New-Item -ItemType Directory -Force $settings | Out-Null
Set-Content "$settings\kept.txt" 'kept'

Check ((Run $Setup) -eq 0) 'the setup ends well'
Check ((Test-Path $app) -and (Test-Path "$dir\rihtim.exe")) 'the app and the CLI are in the user''s programs'
Check (Test-Path -LiteralPath $shortcut) 'the Start menu has it'
$entry = Installed
Check ($entry.Count -eq 1) 'Windows'' list of apps has it, for this user'
Check (@(Get-ChildItem "HKLM:\$uninstallKeys", "HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall" | Where-Object { $_.GetValue('DisplayName') -eq $name }).Count -eq 0) 'nothing is installed for the whole computer'
Check ((UserPath) -eq "$oldPath;$dir") 'PATH has the folder at its end, the rest as it was'
& "$dir\rihtim.exe" version | Out-Host
Check ($LASTEXITCODE -eq 0) 'the CLI runs'

# The same setup over it, with the old file changed: an update.
Set-Content "$dir\rihtim.exe" 'an older build'
Check ((Run $Setup) -eq 0) 'the setup updates an installed one'
Check ((Get-Item "$dir\rihtim.exe").Length -gt 1MB) 'the file is replaced'
Check (((Installed).Count -eq 1) -and ((Entries) -eq 1)) 'it is listed once, and once on PATH'

# While the app runs neither the setup nor the uninstall touches it.
$running = Start-Process $app -PassThru
$mutex = $null
foreach ($i in 1..60) {
    if ([Threading.Mutex]::TryOpenExisting('wails-app-rihtim-desktop-7a3d91c2sim', [ref]$mutex)) { break }
    Start-Sleep 1
}
Check ($null -ne $mutex) 'the app starts from the installed folder'
$mutex.Dispose()
Check ((Run $Setup) -ne 0) 'the setup refuses while the app runs'
$uninstall = "$dir\unins000.exe"
Run $uninstall | Out-Null
Check ((Test-Path $app) -and -not $running.HasExited) 'the uninstall refuses as well, and the app goes on'
Stop-Process -Id $running.Id -Force
$running.WaitForExit()
Start-Sleep 2

# The uninstaller goes on in a copy of itself: wait for the folder.
Run $uninstall | Out-Null
foreach ($i in 1..60) { if (-not (Test-Path $dir)) { break }; Start-Sleep 1 }
Check (-not (Test-Path $dir)) 'the folder is gone'
Check (-not (Test-Path -LiteralPath $shortcut)) 'the Start menu entry is gone'
Check ((Installed).Count -eq 0) 'Windows'' list of apps has it no more'
Check ((UserPath) -eq $oldPath) 'PATH is as it was before'
Check (Test-Path "$settings\kept.txt") 'the settings stay'

# Without the PATH task.
Check ((Run $Setup @('/TASKS=desktopicon')) -eq 0) 'the setup runs without the PATH task'
Check ((UserPath) -eq $oldPath) 'PATH is left alone'
Check (Test-Path -LiteralPath "$([Environment]::GetFolderPath('Desktop'))\$name.lnk") 'the desktop has the shortcut asked for'
Run $uninstall | Out-Null
foreach ($i in 1..60) { if (-not (Test-Path $dir)) { break }; Start-Sleep 1 }
Check (-not (Test-Path $dir)) 'uninstalled again'
Write-Host 'The setup works.'
