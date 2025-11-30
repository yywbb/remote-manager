@echo off
echo Building Remote CLI...

go mod tidy

set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64
go build -ldflags="-s -w" -o remote-cli.exe .

echo.
echo Build complete:
dir remote-cli.exe
