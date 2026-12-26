# keeps what the clipboard holds (in this process only) and puts it back when the flag file goes
param([string]$flag)
Add-Type -AssemblyName System.Windows.Forms
$c=[Windows.Forms.Clipboard]; $kind='none'; $v=$null
if($c::ContainsFileDropList()){$kind='files';$v=$c::GetFileDropList()} elseif($c::ContainsImage()){$kind='image';$v=$c::GetImage()} elseif($c::ContainsText()){$kind='text';$v=$c::GetText()}
Set-Content $flag $kind
for($i=0;$i -lt 1200 -and (Test-Path $flag);$i++){Start-Sleep -Milliseconds 250}
switch($kind){'files'{$c::SetFileDropList($v)}'image'{$c::SetImage($v)}'text'{$c::SetText($v)}'none'{$c::Clear()}}
