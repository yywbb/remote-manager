@echo off
echo Building Remote CLI...

if not exist ..\build mkdir ..\build

set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64
go build -ldflags="-s -w" -o ..\build\cli.exe .

if %errorlevel% == 0 (
    echo Build successful!
    echo Output: ..\build\cli.exe
) else (
    echo Build failed!
)
