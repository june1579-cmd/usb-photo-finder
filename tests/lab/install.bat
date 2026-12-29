@echo off
set S=\\host.lan\Data
echo start > %S%\started.txt
xcopy /e /i /y C:\OEM\frontend C:\frontend
copy C:\OEM\labserver.exe C:\labserver.exe
copy C:\OEM\mtpprobe.exe C:\mtpprobe.exe
netsh advfirewall firewall add rule name=lab dir=in action=allow protocol=TCP localport=9444
start "" /b C:\labserver.exe -page C:\frontend -addr :9444 > C:\lab.txt 2>&1
start "" /b C:\mtpprobe.exe -watch labserver.exe http://127.0.0.1:9444/api/state %S% > C:\watch.txt 2>&1
echo ready > %S%\ready.txt
:wait
timeout /t 3 /nobreak
call :keep
if not exist %S%\probe.go goto wait
taskkill /f /im labserver.exe
taskkill /f /im mtpprobe.exe
timeout /t 3 /nobreak
C:\mtpprobe.exe -cut http://172.17.0.1:4001 > C:\cut.txt 2>&1
copy C:\cut.txt %S%\cut.txt
C:\mtpprobe.exe > C:\probe.txt 2>&1
copy C:\probe.txt %S%\probe.txt
pnputil /enum-devices /connected > %S%\devices.txt 2>&1
call :keep
echo done > %S%\done.txt
exit /b
:keep
copy /y C:\lab\movebox_log.txt %S%\movebox_log.txt
copy /y C:\lab\tick.txt %S%\tick.txt
copy /y C:\lab.txt %S%\lab.txt
copy /y C:\watch.txt %S%\watch.txt
exit /b
