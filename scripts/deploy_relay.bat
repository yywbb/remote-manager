@echo off
cd %~dp0..
echo [Deploy] Building Relay Server (Linux)...

:: Extract version from build.bat
set VERSION=
for /f "tokens=2 delims==" %%I in ('type build.bat ^| findstr /b /c:"set VERSION="') do set VERSION=%%I
set VERSION=%VERSION: =%

:: Set build vars
set CGO_ENABLED=0
set GIT_COMMIT=unknown
where git >nul 2>nul
if %errorlevel% equ 0 (
    for /f "delims=" %%i in ('git rev-parse --short HEAD') do set GIT_COMMIT=%%i
)
for /f "tokens=2 delims==\" %%I in ('wmic os get localdatetime /value') do set datetime=%%I
set BUILD_DATE=%datetime:~0,4%-%datetime:~4,2%-%datetime:~6,2%
set LDFLAGS="-s -w -X 'remote-manager/pkg/version.Version=%VERSION%' -X 'remote-manager/pkg/version.GitCommit=%GIT_COMMIT%' -X 'remote-manager/pkg/version.BuildDate=%BUILD_DATE%'"

:: Build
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

echo [Deploy] Stopping service...
ssh -p 18276 root@115.190.85.224 "systemctl stop remote-manager-v2"
if %errorlevel% neq 0 (
    echo Stop failed!
    exit /b 1
)

echo [Deploy] Uploading binary...
scp -P 18276 build\relay-server-linux root@115.190.85.224:/opt/remote-manager-v2/relay-server
if %errorlevel% neq 0 (
    echo Upload binary failed!
    exit /b 1
)

echo [Deploy] Uploading versions.json...
scp -P 18276 relay\versions.json root@115.190.85.224:/opt/remote-manager-v2/versions.json
if %errorlevel% neq 0 (
    echo Upload versions.json failed!
    exit /b 1
)

echo [Deploy] Uploading Web UI...
scp -P 18276 -r relay\web root@115.190.85.224:/opt/remote-manager-v2/
if %errorlevel% neq 0 (
    echo Upload web failed!
    exit /b 1
)

echo [Deploy] Starting service...
ssh -p 18276 root@115.190.85.224 "systemctl start remote-manager-v2"
if %errorlevel% neq 0 (
    echo Start failed!
    exit /b 1
)

echo [Deploy] Done!
