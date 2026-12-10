@echo off
rem dev <command>: rihtim from this checkout, for those who build it themselves (README.md).
rem With a released rihtim.exe on the PATH, rihtim <command> is the same.
pushd "%~dp0"
if exist bin\rihtim.exe (
  bin\rihtim.exe %*
) else (
  go run ./cmd/rihtim %*
)
set code=%errorlevel%
popd
exit /b %code%
