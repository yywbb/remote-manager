@echo off
echo ============================================
echo Building Remote Manager
echo ============================================

:: Create build directory
if not exist build mkdir build

set CGO_ENABLED=0

:: Build Agent (Windows)
echo.
echo [1/4] Building Agent (Windows)...
set GOOS=windows
set GOARCH=amd64
cd agent
go build -ldflags="-s -w" -o ..\build\agent.exe .
if %errorlevel% neq 0 goto :error
cd ..

:: Build CLI (Windows)
echo [2/4] Building CLI (Windows)...
cd cli
go build -ldflags="-s -w" -o ..\build\cli.exe .
if %errorlevel% neq 0 goto :error
cd ..

:: Build Relay (Windows)
echo [3/4] Building Relay (Windows)...
cd relay
go build -ldflags="-s -w" -o ..\build\relay.exe .
if %errorlevel% neq 0 goto :error

:: Build Relay (Linux)
echo [4/4] Building Relay (Linux)...
set GOOS=linux
set GOARCH=amd64
go build -ldflags="-s -w" -o ..\build\relay .
if %errorlevel% neq 0 goto :error
cd ..

echo.
echo ============================================
echo Build successful!
echo ============================================
echo Output files:
dir /b build\
goto :end

:error
echo.
echo Build failed!
exit /b 1

:end
