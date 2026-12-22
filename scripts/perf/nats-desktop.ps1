# Run from the repository root in PowerShell 7. Requires Docker and Go.
# The default takes about a minute. Add -Soak for the five minute run that shows slow growth.
param([switch]$Soak)
$ErrorActionPreference="Stop"
$root=(Get-Location).Path
$src=Join-Path $root "cmd/rihtim-desktop"
$dir=Join-Path $PSScriptRoot ("out/nats-"+[guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $dir | Out-Null
Write-Output $dir
$main=Get-Content -Raw -LiteralPath (Join-Path $src "main.go")
$main=$main.Replace("rihtim-desktop-7a3d91c2","rihtim-desktop-benchmark").Replace("OnStartup:", "StartHidden: true, OnDomReady: benchDesktop(app), OnStartup:").Replace('windows.Options{Theme: theme}', 'windows.Options{Theme: theme,WebviewUserDataPath:"webview"}')
Set-Content -LiteralPath "$dir/main.go.in" -Value $main
Copy-Item -LiteralPath "$PSScriptRoot/nats-desktop.js" -Destination "$dir/driver.js"
$files=@{}
$files[(Join-Path $src "main.go")]="$dir/main.go.in"
$files[(Join-Path $src "bench_nats.go")]=(Join-Path $PSScriptRoot "nats-desktop.go.in")
@{Replace=$files}|ConvertTo-Json|Set-Content -LiteralPath "$dir/overlay.json"
go build -overlay "$dir/overlay.json" -tags "desktop,production" -ldflags "-s -w -H windowsgui" -o "$dir/bench.exe" ./cmd/rihtim-desktop
if($LASTEXITCODE){throw "build failed"}
$server=docker run --rm -d -p 127.0.0.1::4222 nats:2.11-alpine -js
if($LASTEXITCODE -or $server -notmatch '^[0-9a-f]{64}$'){throw "test server failed"}
try {
  $address=docker port $server 4222/tcp
  if($address -notmatch '^127\.0\.0\.1:(\d+)$'){throw "unexpected port"}
  $vars=@{BENCH_SOAK=$(if($Soak){"45"}else{"3"});BENCH_PORT=$Matches[1];APPDATA=$dir;LOCALAPPDATA=$dir;RIHTIM_HOME=$dir;WEBVIEW2_USER_DATA_FOLDER="$dir/webview"}
  $p=Start-Process -FilePath "$dir/bench.exe" -WorkingDirectory $dir -Environment $vars -WindowStyle Hidden -PassThru
  if(!$p.WaitForExit(600000)){throw "test timed out"}
  Get-Content "$dir/samples.log"
  if((Get-Content "$dir/samples.log" -Tail 1) -notmatch ' done '){throw "test incomplete"}
} finally {
  docker rm -f $server | Out-Null
}
