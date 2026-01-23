@echo off
cd %~dp0..\build

echo Starting Relay...
start /B relay.exe -config relay_config.json -port 8851 > relay.log 2>&1
timeout /t 5 >nul

echo Starting Agent...
start /B agent.exe -server http://localhost:8851 -id test-agent -key a81f1b407e09d598190e7cd5ca84fcb98aee40bba73e8d7cc77c89542795df4a > agent.log 2>&1
timeout /t 5 >nul

echo Running CLI update check...
(
echo update
echo exit
) | cli.exe -server http://localhost:8851 -target test-agent -key a81f1b407e09d598190e7cd5ca84fcb98aee40bba73e8d7cc77c89542795df4a

echo.
echo Stopping processes...
taskkill /F /IM agent.exe >nul 2>&1
taskkill /F /IM relay.exe >nul 2>&1
