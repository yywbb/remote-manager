@echo off
cd %~dp0..\build

echo Stopping old Agent...
taskkill /F /IM agent.exe >nul 2>&1
timeout /t 2 >nul

set SERVER=http://115.190.85.224:8851
set KEY=a81f1b407e09d598190e7cd5ca84fcb98aee40bba73e8d7cc77c89542795df4a
set AGENT_ID=test-ops-agent-%RANDOM%

echo Starting Agent (%AGENT_ID%)...
start /B agent.exe -server %SERVER% -id %AGENT_ID% -key %KEY% > agent.log 2>&1
timeout /t 5 >nul

echo Preparing test environment...
if exist tools\7za.exe del tools\7za.exe

echo Running file operation tests...
(
echo mkdir test_dir
echo touch test_dir/file1.txt
echo cp test_dir/file1.txt test_dir/file2.txt
echo mv test_dir/file2.txt test_dir/file3.txt
echo ls -R test_dir
echo compress test_dir test_archive.zip
echo rm -r test_dir
echo extract test_archive.zip restored_dir
echo ls -R restored_dir
echo exit
) | cli.exe -server %SERVER% -target %AGENT_ID% -key %KEY%

echo.
echo Tests completed. Checking logs...
echo ----------------------------------------
type agent.log
echo ----------------------------------------

echo Stopping Agent...
taskkill /F /IM agent.exe >nul 2>&1
