# Works the windows of one program (and of the browser processes it started), by process id, with
# window messages: no mouse, no keyboard, nothing of the user's other programs is touched.
param([uint32]$own, [string]$do, [string]$path = "")
Add-Type @"
using System; using System.Text; using System.Collections.Generic; using System.Runtime.InteropServices;
public class W {
  public static HashSet<uint> Own = new HashSet<uint>();
  public delegate bool P(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumWindows(P p, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumChildWindows(IntPtr h, P p, IntPtr l);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassNameW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetWindowTextW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint p);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
  [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr h, int id);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr SendMessageW(IntPtr h, uint m, IntPtr w, string l);
  [DllImport("user32.dll", CharSet=CharSet.Unicode, EntryPoint="SendMessageW")] static extern IntPtr GetText(IntPtr h, uint m, IntPtr w, StringBuilder l);
  // put in as if typed: the dialog hears of a change by the keyboard, and may not of a text that was set
  [DllImport("user32.dll", EntryPoint="SendMessageW")] static extern IntPtr Send(IntPtr h, uint m, IntPtr w, IntPtr l);
  public static void Type(IntPtr h, string t) { Send(h, 0xB1, IntPtr.Zero, (IntPtr)(-1)); SendMessageW(h, 0xC2, (IntPtr)1, t); Send(h, 0xB9, (IntPtr)1, IntPtr.Zero); }
  public static string Text(IntPtr h) { var s = new StringBuilder(1000); GetText(h, 0x0D, (IntPtr)1000, s); return s.ToString(); }
  [DllImport("user32.dll")] public static extern bool PostMessageW(IntPtr h, uint m, IntPtr w, IntPtr l);
  static string Cls(IntPtr h) { var s = new StringBuilder(200); GetClassNameW(h, s, 200); return s.ToString(); }
  static string Txt(IntPtr h) { var s = new StringBuilder(400); GetWindowTextW(h, s, 400); return s.ToString(); }
  public static IntPtr Find(string cls, bool visible) { IntPtr r = IntPtr.Zero; EnumWindows((h, l) => { uint p; GetWindowThreadProcessId(h, out p); if (Own.Contains(p) && Cls(h) == cls && (!visible || IsWindowVisible(h))) { r = h; return false; } return true; }, IntPtr.Zero); return r; }
  [DllImport("user32.dll")] static extern int GetDlgCtrlID(IntPtr h);
  [DllImport("user32.dll")] public static extern bool ShowWindowAsync(IntPtr h, int n);
  // the file name's box: 1001 in a save dialog, 1148 in an open one; else the last box there is
  public static IntPtr Edit(IntPtr d) { IntPtr r = IntPtr.Zero, best = IntPtr.Zero; EnumChildWindows(d, (h, l) => { if (IsWindowVisible(h) && Cls(h) == "Edit") { r = h; int id = GetDlgCtrlID(h); if (id == 1001 || id == 1148) best = h; } return true; }, IntPtr.Zero); return best != IntPtr.Zero ? best : r; }
  public static string Edits(IntPtr d) { var s = ""; EnumChildWindows(d, (h, l) => { if (Cls(h) == "Edit") s += " " + GetDlgCtrlID(h) + (IsWindowVisible(h) ? "" : "-") + "=" + Text(h); return true; }, IntPtr.Zero); return s; }
  [DllImport("user32.dll")] public static extern int GetMenuItemCount(IntPtr m);
  [DllImport("user32.dll")] public static extern uint GetMenuState(IntPtr m, uint i, uint by);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetMenuStringW(IntPtr m, uint i, StringBuilder s, int n, uint by);
  public static string Item(IntPtr m, uint i) { var s = new StringBuilder(300); GetMenuStringW(m, i, s, 300, 0x400); return s.ToString(); }
  public static List<string> All() { var r = new List<string>(); EnumWindows((h, l) => { uint p; GetWindowThreadProcessId(h, out p); if (Own.Contains(p) && IsWindowVisible(h)) r.Add(p + "|" + Cls(h) + "|" + Txt(h)); return true; }, IntPtr.Zero); return r; }
}
"@
[void][W]::Own.Add($own); $all = Get-CimInstance Win32_Process
do { $n = [W]::Own.Count; foreach ($x in $all) { if ([W]::Own.Contains([uint32]$x.ParentProcessId)) { [void][W]::Own.Add([uint32]$x.ProcessId) } } } while ([W]::Own.Count -gt $n)
$zero = [IntPtr]::Zero
if ($do -eq "list") { [W]::All(); exit 0 }
if ($do -in "choose", "cancel") {
  $d = $zero; foreach ($i in 1..100) { $d = [W]::Find("#32770", $true); if ($d -ne $zero) { break }; Start-Sleep -m 200 }
  if ($d -eq $zero) { "no dialog"; exit 2 }
  Start-Sleep -m 500
  if ($do -eq "cancel") { [void][W]::PostMessageW($d, 0x111, [IntPtr]2, $zero) }
  else {
    if ($path) { # a dialog still being filled puts its own name back: written until it stays
      $want = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($path)); $kept = 0
      foreach ($i in 1..30) { $e = [W]::Edit($d); if ($e -ne $zero -and [W]::Text($e) -eq $want) { if (++$kept -ge 3) { break } } else { $kept = 0; if ($e -ne $zero) { [W]::Type($e, $want) } }; Start-Sleep -m 250 }
    }
    $edits = [W]::Edits($d); [void][W]::PostMessageW([W]::GetDlgItem($d, 1), 0xF5, $zero, $zero)
  }
  foreach ($i in 1..25) { Start-Sleep -m 200; if ([W]::Find("#32770", $true) -eq $zero) { "closed$edits"; exit 0 } }
  "still open"; exit 4
}
# The tray icon's menu, opened as by a right click: its lines are told, and the one named (-path) is chosen with the
# menu's own keys. "-" is a separator.
if ($do -eq "tray") {
  $t = [W]::Find("SystrayClass", $false); if ($t -eq $zero) { "no tray icon"; exit 2 }
  [void][W]::PostMessageW($t, 0x401, $zero, [IntPtr]0x205); $m = $zero
  foreach ($i in 1..25) { Start-Sleep -m 200; $m = [W]::Find("#32768", $true); if ($m -ne $zero) { break } }
  if ($m -eq $zero) { "no menu"; exit 3 }
  $want = if ($path) { [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($path)) }; $h = [W]::SendMessageW($m, 0x1E1, $zero, $null); $downs = 0; $at = 0; $all = @()
  foreach ($i in 0..([W]::GetMenuItemCount($h) - 1)) {
    $s = [W]::GetMenuState($h, $i, 0x400); if ($s -band 0x800) { $all += "-"; continue }
    $x = [W]::Item($h, $i); $downs++; $all += $x + $(if ($s -band 3) { " [off]" }) + $(if ($s -band 8) { " [x]" }); if ($want -and $x -eq $want) { $at = $downs }
  }
  if ($at) { foreach ($i in 1..$at) { [void][W]::PostMessageW($t, 0x100, [IntPtr]0x28, $zero); Start-Sleep -m 60 }; [void][W]::PostMessageW($t, 0x100, [IntPtr]0x0D, $zero) } else { [void][W]::PostMessageW($t, 0x100, [IntPtr]0x1B, $zero) }
  foreach ($i in 1..15) { Start-Sleep -m 200; if ([W]::Find("#32768", $true) -eq $zero) { break } }
  [Console]::OutputEncoding = [Text.UTF8Encoding]::new(); $all; if ($want -and !$at) { "not in the menu: $want"; exit 5 }; exit 0
}
$w = [W]::Find("wailsWindow", $false); if ($w -eq $zero) { "no window"; exit 2 }
switch ($do) {
  "close" { [void][W]::PostMessageW($w, 0x10, $zero, $zero) }
  "minimise" { [void][W]::PostMessageW($w, 0x112, [IntPtr]0xF020, $zero) }
  "restore" { [void][W]::PostMessageW($w, 0x112, [IntPtr]0xF120, $zero) }
  "maximise" { [void][W]::PostMessageW($w, 0x112, [IntPtr]0xF030, $zero) }
}
foreach ($i in 1..5) { Start-Sleep -m 1200; $w = [W]::Find("wailsWindow", $false); if ($w -eq $zero -or $do -notin "minimise", "restore" -or [W]::IsIconic($w) -eq ($do -eq "minimise")) { break }; if ($do -eq "minimise") { [void][W]::ShowWindowAsync($w, 6) } }
if ($w -eq $zero) { "gone" } else { "visible=$([W]::IsWindowVisible($w)) minimised=$([W]::IsIconic($w))" }
