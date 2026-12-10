@echo off
rem dev <command>: devenv from this checkout, for those who build it themselves (README.md).
rem With a released devenv.exe on the PATH, devenv <command> is the same.
pushd "%~dp0"
if exist bin\devenv.exe (
  bin\devenv.exe %*
) else (
  go run ./cmd/devenv %*
)
set code=%errorlevel%
popd
exit /b %code%
