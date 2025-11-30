@echo off
echo Building Remote Agent...

:: 下载依赖
go mod tidy

:: 编译 Windows 版本
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64

go build -ldflags="-s -w" -o remote-agent.exe .

if %errorlevel% == 0 (
    echo.
    echo Build successful!
    echo Output: remote-agent.exe
    dir remote-agent.exe
) else (
    echo Build failed!
)
