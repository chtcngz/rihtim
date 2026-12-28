# Works the setup's own screens as a person would, in Turkish and in English: its folder, its choices, the offer to open
# Rıhtım at the end, what it says while Rıhtım runs, and the uninstall's questions. test.ps1 has the silent install.
# It changes the account it runs in: for CI, not for a computer with Rıhtım on it.
#   pwsh installer/windows/wizard.ps1 -Setup <rihtim-windows-amd64-setup.exe> [-Pictures <folder>]
param([Parameter(Mandatory)][string]$Setup, [string]$Pictures)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
Add-Type -TypeDefinition @'
using System; using System.Collections.Generic; using System.Runtime.InteropServices; using System.Text;
public static class Win {
    delegate bool Each(IntPtr w, IntPtr p);
    [StructLayout(LayoutKind.Sequential)] public struct Rect { public int Left, Top, Right, Bottom; }
    [DllImport("user32.dll")] static extern bool EnumWindows(Each f, IntPtr p);
    [DllImport("user32.dll")] static extern bool EnumChildWindows(IntPtr w, Each f, IntPtr p);
    [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr w);
    [DllImport("user32.dll")] public static extern bool IsWindowEnabled(IntPtr w);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr w, out Rect r);
    [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr w, IntPtr dc, uint how);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr w, uint m, IntPtr a, IntPtr b);
    [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr w, out uint pid);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetClassName(IntPtr w, StringBuilder s, int n);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern IntPtr SendMessageTimeout(IntPtr w, uint m, IntPtr a, StringBuilder s, uint how, uint ms, out IntPtr r);
    public static string Class(IntPtr w) { var s = new StringBuilder(256); GetClassName(w, s, 256); return s.ToString(); }
    public static string Text(IntPtr w) { var s = new StringBuilder(4096); IntPtr r; SendMessageTimeout(w, 0x000D, (IntPtr)4096, s, 2, 2000, out r); return s.ToString(); }
    public static uint Owner(IntPtr w) { uint pid; GetWindowThreadProcessId(w, out pid); return pid; }
    public static IntPtr[] Top() { var l = new List<IntPtr>(); EnumWindows((w, p) => { if (IsWindowVisible(w)) l.Add(w); return true; }, IntPtr.Zero); return l.ToArray(); }
    public static IntPtr[] Inside(IntPtr top) { var l = new List<IntPtr>(); EnumChildWindows(top, (w, p) => { if (IsWindowVisible(w)) l.Add(w); return true; }, IntPtr.Zero); return l.ToArray(); }
}
'@
[void][Win]::SetProcessDPIAware()

$dir = "$env:LOCALAPPDATA\Programs\Rihtim"
$app = "$dir\rihtim-desktop.exe"
$startMenu = "$([Environment]::GetFolderPath('Programs'))\Rıhtım.lnk"
$onDesktop = "$([Environment]::GetFolderPath('Desktop'))\Rıhtım.lnk"
$script:shot = 0

# The setup's window or question that is up now. Both belong to the copy it runs in, a .tmp file.
function Screen {
    foreach ($w in [Win]::Top()) {
        if ([Win]::Class($w) -notin 'TWizardForm', 'TUninstallProgressForm', '#32770') { continue }
        $p = Get-Process -Id ([Win]::Owner($w)) -ErrorAction SilentlyContinue
        if ($p -and ($p.ProcessName -match '\.tmp$|^_unins|^_iu|^unins|setup')) { $w }
    }
}
function Words($w) { (@([Win]::Text($w)) + @([Win]::Inside($w) | ForEach-Object { [Win]::Text($_) }) | Where-Object { $_ }) -join ' | ' }
function Everything { (Screen | ForEach-Object { "[$([Win]::Class($_))] $(Words $_)" }) -join "`n" }
function Picture($w) {
    if (-not $Pictures) { return }
    New-Item -ItemType Directory -Force $Pictures | Out-Null
    $r = New-Object Win+Rect
    [void][Win]::GetWindowRect($w, [ref]$r)
    $b = New-Object Drawing.Bitmap ([Math]::Max(1, $r.Right - $r.Left)), ([Math]::Max(1, $r.Bottom - $r.Top))
    $g = [Drawing.Graphics]::FromImage($b); $dc = $g.GetHdc()
    [void][Win]::PrintWindow($w, $dc, 2)
    $g.ReleaseHdc($dc); $g.Dispose()
    $script:shot++
    $b.Save((Join-Path $Pictures ('{0:00}.png' -f $script:shot))); $b.Dispose()
}
# Waits for a screen that says this and gives it.
function Await([string]$says, [int]$seconds = 60) {
    for ($end = (Get-Date).AddSeconds($seconds); (Get-Date) -lt $end; Start-Sleep -Milliseconds 200) {
        foreach ($w in Screen) { if ((Words $w) -match $says) { Start-Sleep -Milliseconds 300; Picture $w; return $w } }
    }
    throw "FAILED: no screen says '$says'. There is:`n$(Everything)"
}
function Press($w, [string]$button) {
    foreach ($c in [Win]::Inside($w)) {
        if ([Win]::Class($c) -match 'Button' -and [Win]::IsWindowEnabled($c) -and ([Win]::Text($c) -replace '&') -match $button) {
            [void][Win]::PostMessage($c, 0x00F5, 0, 0) # BM_CLICK
            return
        }
    }
    throw "FAILED: no button '$button' on: $(Words $w)"
}
function Key($w, [int]$key) { [void][Win]::PostMessage($w, 0x0100, $key, 0); [void][Win]::PostMessage($w, 0x0101, $key, 0); Start-Sleep -Milliseconds 200 }
function Check([bool]$ok, [string]$what) { if (-not $ok) { throw "FAILED: $what`n$(Everything)" }; Write-Host "ok: $what" }
function Until([string]$what, [scriptblock]$is, [int]$seconds = 60) {
    for ($end = (Get-Date).AddSeconds($seconds); (Get-Date) -lt $end; Start-Sleep -Milliseconds 300) { if (& $is) { Write-Host "ok: $what"; return } }
    throw "FAILED: $what`n$(Everything)"
}
function AppRuns { $m = $null; $is = [Threading.Mutex]::TryOpenExisting('wails-app-rihtim-desktop-7a3d91c2sim', [ref]$m); if ($m) { $m.Dispose() }; $is }
function QuitApp { Get-Process rihtim-desktop -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $app } | Stop-Process -Force; Until 'the app is closed' { -not (AppRuns) } }
function OnPath { @(((Get-Item 'HKCU:\Environment').GetValue('Path', '', 'DoNotExpandEnvironmentNames')) -split ';' | Where-Object { $_ -eq $dir }).Count }
# From the folder to the last screen, which is left up. $choose works the list of choices.
function Walk([hashtable]$t, [scriptblock]$choose) {
    $w = Await $t.tasks
    if ($choose) { $list = [Win]::Inside($w) | Where-Object { [Win]::Class($_) -eq 'TNewCheckListBox' } | Select-Object -First 1; Check ($null -ne $list) 'the choices are there'; & $choose $list; Picture $w }
    Press $w $t.next
    Press (Await $t.ready) $t.install
    Await $t.done 180
}

Check (-not (Test-Path $dir)) 'nothing is installed before'
$en = @{ next = '^Next'; tasks = 'Select Additional Tasks'; ready = 'Ready to Install'; install = '^Install'; done = 'Completing the'; finish = '^Finish' }
$tr = @{ next = '^Sonraki'; tasks = 'Ek işlemleri'; ready = 'Kurulmaya hazır'; install = '^Kur'; done = 'kurulum yardımcısı tamamlanıyor'; finish = '^Bitti' }

# In Turkish, with a shortcut on the desktop, and opened at the end.
Start-Process $Setup '/LANG=tr'
$w = Await '\\Programs\\Rihtim'
Check ((Words $w) -match 'Rıhtım') 'the first screen has the name and the folder'
Press $w $tr.next
$w = Walk $tr { param($list) Key $list 0x23; Key $list 0x20 } # End, Space: the last choice, the desktop's icon
Check (Test-Path $app) 'the app is installed'
Check ((Test-Path -LiteralPath $startMenu) -and (Test-Path -LiteralPath $onDesktop)) 'the Start menu has it, and the desktop as chosen'
Check ((OnPath) -eq 1) 'the command is on PATH'
Press $w $tr.finish
Until 'the app opens at the end' { AppRuns }

# Over it while it runs: it asks to quit it, in the reader's language, and goes on by itself afterwards.
Start-Process $Setup '/LANG=tr'
$w = Await 'Rıhtım şu anda açık'
Check ((Words $w) -match 'Konteynerleriniz çalışmaya devam eder') 'it says how to quit the app, and that containers go on'
QuitApp
Press $w '^(Tamam|OK)$'
$w = Await $tr.tasks
Press $w '^İptal'
Press (Await 'Kurulum yardımcısından çıkılsın mı') '^(Evet|Yes)'
Until 'given up half way it ends' { -not (Screen) }
Check (Test-Path $app) 'the installed one stays'

# In English, an update; the app is not opened.
Start-Process $Setup '/LANG=en'
$w = Walk $en
$run = [Win]::Inside($w) | Where-Object { [Win]::Class($_) -eq 'TNewCheckListBox' } | Select-Object -First 1
Check ($null -ne $run) 'the offer to open it is there'
Key $run 0x20
Press $w $en.finish
Until 'the setup ends' { -not (Screen) }
Start-Sleep 3
Check (-not (AppRuns)) 'the app does not open when it is not wanted'

# The uninstall asks first, and tells when it is done.
Start-Process "$dir\unins000.exe"
Press (Await 'Are you sure') '^No$'
Until 'answered No, it ends' { -not (Screen) }
Check (Test-Path $app) 'and nothing is removed'
Start-Process "$dir\unins000.exe"
Press (Await 'Are you sure') '^Yes$'
Press (Await 'successfully removed' 120) '^OK$'
Until 'the folder is gone' { -not (Test-Path $dir) }
Check (-not (Test-Path -LiteralPath $startMenu) -and -not (Test-Path -LiteralPath $onDesktop)) 'both shortcuts are gone'
Check ((OnPath) -eq 0) 'PATH has it no more'
