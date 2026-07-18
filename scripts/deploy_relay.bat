@echo off
setlocal EnableExtensions
cd /d "%~dp0.."

set RELAY_HOST=root@47.93.156.119
set RELAY_PORT=22
set RELAY_ROOT=/opt/remote-manager-v2

echo [Deploy] Building Relay Server (Linux)...

set VERSION=
for /f "tokens=2 delims==" %%I in ('type build.bat ^| findstr /b /c:"set VERSION="') do set VERSION=%%I
set VERSION=%VERSION: =%
if not defined VERSION (
    echo Could not read VERSION from build.bat.
    exit /b 1
)

set CGO_ENABLED=0
set GIT_COMMIT=unknown
where git >nul 2>nul
if %errorlevel% equ 0 (
    for /f "delims=" %%i in ('git rev-parse --short HEAD') do set GIT_COMMIT=%%i
)
for /f "delims=" %%I in ('powershell -NoLogo -NoProfile -Command "(Get-Date).ToUniversalTime().ToString('yyyyMMddHHmmss')"') do set datetime=%%I
if not defined datetime (
    echo Could not determine UTC build timestamp.
    exit /b 1
)
set BUILD_DATE=%datetime:~0,4%-%datetime:~4,2%-%datetime:~6,2%
set RELEASE_ID=v%VERSION%-%GIT_COMMIT%-%datetime:~0,8%T%datetime:~8,6%
set REMOTE_STAGE=%RELAY_ROOT%/releases/%RELEASE_ID%
set LDFLAGS="-s -w -X 'remote-manager/pkg/version.Version=%VERSION%' -X 'remote-manager/pkg/version.GitCommit=%GIT_COMMIT%' -X 'remote-manager/pkg/version.BuildDate=%BUILD_DATE%'"

cd relay
set GOOS=linux
set GOARCH=amd64
go build -ldflags=%LDFLAGS% -o ..\build\relay-server-linux .
if %errorlevel% neq 0 (
    echo Build failed!
    cd ..
    exit /b 1
)
cd ..

echo [Deploy] Creating immutable remote staging directory...
ssh -p %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes %RELAY_HOST% "test ! -e %REMOTE_STAGE% && mkdir -p %REMOTE_STAGE%"
if %errorlevel% neq 0 (
    echo Remote staging directory already exists or could not be created.
    exit /b 1
)

echo [Deploy] Uploading complete release while the service stays online...
scp -P %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes build\relay-server-linux %RELAY_HOST%:%REMOTE_STAGE%/relay-server
if %errorlevel% neq 0 goto :upload_error
scp -P %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes relay\versions.json %RELAY_HOST%:%REMOTE_STAGE%/versions.json
if %errorlevel% neq 0 goto :upload_error
scp -P %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes -r relay\web %RELAY_HOST%:%REMOTE_STAGE%/web
if %errorlevel% neq 0 goto :upload_error
scp -P %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes scripts\deploy_relay_remote.sh %RELAY_HOST%:%REMOTE_STAGE%/deploy_relay_remote.sh
if %errorlevel% neq 0 goto :upload_error

set LOCAL_SHA256=
for /f "delims=" %%H in ('powershell -NoLogo -NoProfile -Command "(Get-FileHash -Algorithm SHA256 'build\relay-server-linux').Hash.ToLowerInvariant()"') do set LOCAL_SHA256=%%H
set REMOTE_SHA256=
for /f "tokens=1" %%H in ('ssh -p %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes %RELAY_HOST% "sha256sum %REMOTE_STAGE%/relay-server"') do set REMOTE_SHA256=%%H
if /I not "%LOCAL_SHA256%"=="%REMOTE_SHA256%" (
    echo Relay binary checksum mismatch.
    exit /b 1
)

set ALLOW_REPLACE=0
if "%ALLOW_RELAY_DOWNGRADE%"=="1" set ALLOW_REPLACE=1

echo [Deploy] Promoting release transactionally...
ssh -p %RELAY_PORT% -o BatchMode=yes -o StrictHostKeyChecking=yes %RELAY_HOST% "bash %REMOTE_STAGE%/deploy_relay_remote.sh %REMOTE_STAGE% %VERSION% %ALLOW_REPLACE%"
if %errorlevel% neq 0 (
    echo Promotion failed. The remote script keeps or restores the previous running release.
    exit /b 1
)

echo [Deploy] Done!
exit /b 0

:upload_error
echo Upload failed. The running Relay service was not stopped or modified.
exit /b 1
