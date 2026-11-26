@echo off
rem Runs as SYSTEM after Setup, before the first logon.
powershell -NoProfile -ExecutionPolicy Bypass -File C:\box\prov\setup.ps1 -Media C:\box\prov >> C:\Windows\Temp\box-setup.log 2>&1
