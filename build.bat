@echo off
echo ============================================
echo Building Remote Manager
echo ============================================

:: Create build directory
if not exist build mkdir build

set CGO_ENABLED=0
set VERSION=1.2.2

:: Get Git Commit
set GIT_COMMIT=unknown
where git >nul 2>nul
if %errorlevel% equ 0 (
    for /f "delims=" %%i in ('git rev-parse --short HEAD') do set GIT_COMMIT=%%i
)

:: Get Build Date
for /f "tokens=2 delims==" %%I in ('wmic os get localdatetime /value') do set datetime=%%I
set BUILD_DATE=%datetime:~0,4%-%datetime:~4,2%-%datetime:~6,2%

echo Version: %VERSION%
echo Commit: %GIT_COMMIT%
echo Date: %BUILD_DATE%

set LDFLAGS="-s -w -X 'remote-manager/pkg/version.Version=%VERSION%' -X 'remote-manager/pkg/version.GitCommit=%GIT_COMMIT%' -X 'remote-manager/pkg/version.BuildDate=%BUILD_DATE%'"

:: Build Agent (Windows)
echo.
echo [1/4] Building Agent (Windows)...
set GOOS=windows
set GOARCH=amd64
cd agent
go build -ldflags=%LDFLAGS% -o ..\build\agent.exe .
if %errorlevel% neq 0 goto :error
cd ..

:: Build CLI (Windows)
echo [2/4] Building CLI (Windows)...
cd cli
go build -ldflags=%LDFLAGS% -o ..\build\cli.exe .
if %errorlevel% neq 0 goto :error
cd ..

:: Build Relay (Windows)
echo [3/4] Building Relay (Windows)...
cd relay
go build -ldflags=%LDFLAGS% -o ..\build\relay.exe .
if %errorlevel% neq 0 goto :error

:: Build Relay (Linux)
echo [4/4] Building Relay (Linux)...
set GOOS=linux
set GOARCH=amd64
go build -ldflags=%LDFLAGS% -o ..\build\relay .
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
