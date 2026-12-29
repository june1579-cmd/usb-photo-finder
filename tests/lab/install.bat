@echo off
set S=\\host.lan\Data
echo start > %S%\started.txt
copy C:\OEM\mtpprobe.exe C:\mtpprobe.exe
timeout /t 25 /nobreak
C:\mtpprobe.exe -delete delete_me.jpg > C:\probe.txt 2>&1
copy C:\probe.txt %S%\probe.txt
pnputil /enum-devices /connected > %S%\devices.txt 2>&1
echo done > %S%\done.txt
