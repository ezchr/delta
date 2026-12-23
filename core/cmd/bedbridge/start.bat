@echo off
rem Starts bedbridge. Asks for the server, or give it: start.bat address:port
cd /d "%~dp0"
"%~dp0bedbridge.exe" %*
pause
