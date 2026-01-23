@echo off
cd %~dp0..

:: 0. Build Release Tool
echo [Release] Building release tool...
set GOOS=windows
set GOARCH=amd64
go build -o release-tool.exe cmd/release/main.go
if %errorlevel% neq 0 (
    echo Build release tool failed!
    exit /b 1
)

:: 1. Auto-increment Version
echo [Release] Bumping version in build.bat...
.\release-tool.exe -bump -file build.bat
if %errorlevel% neq 0 (
    echo Version bump failed!
    del release-tool.exe
    exit /b 1
)

:: 2. Extract new version from build.bat
set VERSION=
for /f "tokens=2 delims==" %%I in ('type build.bat ^| findstr /b /c:"set VERSION="') do set VERSION=%%I
:: Trim spaces just in case
set VERSION=%VERSION: =%

if "%VERSION%"=="" (
    echo Error: Could not extract version from build.bat
    del release-tool.exe
    exit /b 1
)

echo ============================================
echo Releasing Version: %VERSION%
echo ============================================

:: 3. Build binaries
call build.bat
if %errorlevel% neq 0 (
    echo Build failed!
    del release-tool.exe
    exit /b 1
)

:: 4. Upload and Register
echo.
echo [Release] Uploading Agent and updating registry...

:: Reset GOOS/GOARCH (build.bat might have changed them)
set GOOS=windows
set GOARCH=amd64

:: Get API Key from config (optional, hardcoded for now or use environment variable)
:: Assuming default dev key for now. In prod, this should be passed securely.
set RELAY_API_KEY=test-api-key-123

.\release-tool.exe -version %VERSION% -file build/agent.exe -config build/relay_config.json -registry relay/versions.json -reload-url http://localhost:8080/api/version/update -api-key %RELAY_API_KEY%
if %errorlevel% neq 0 (
    echo Release failed!
    del release-tool.exe
    exit /b 1
)

echo.
echo [Release] Done! Version %VERSION% released.
del release-tool.exe
