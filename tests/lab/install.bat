@echo off
set S=\\host.lan\Data
echo start > %S%\started.txt
xcopy /e /i /y C:\OEM\frontend C:\frontend
copy C:\OEM\labserver.exe C:\labserver.exe
copy C:\OEM\mtpprobe.exe C:\mtpprobe.exe
netsh advfirewall firewall add rule name=lab dir=in action=allow protocol=TCP localport=9444
start "" /b C:\labserver.exe -page C:\frontend -addr :9444 > C:\lab.txt 2>&1
echo ready > %S%\ready.txt
:wait
timeout /t 5 /nobreak
copy C:\lab\movebox_log.txt %S%\movebox_log.txt
if not exist %S%\probe.go goto wait
taskkill /f /im labserver.exe
C:\mtpprobe.exe > C:\probe.txt 2>&1
copy C:\probe.txt %S%\probe.txt
pnputil /enum-devices /connected > %S%\devices.txt 2>&1
echo done > %S%\done.txt
