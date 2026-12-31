import ctypes, os, subprocess, sys, threading, time

def folder(n):
    d = rf"C:\시험 {n}\사진 모음"
    os.makedirs(d, exist_ok=True)
    fs = []
    for i in range(6):
        p = os.path.join(d, f"IMG_{i:03d}.jpg")
        open(p, "wb").write(b"x" * 100)
        fs.append(p)
    return d, fs

def seen():
    r = subprocess.run(["powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; (New-Object -ComObject Shell.Application).Windows() | % { $w=$_; $s=@($w.Document.SelectedItems() | % { $_.Name }) -join ','; \"$($w.LocationName) | $($w.Document.Folder.Self.Path) | $s\" }"], capture_output=True, encoding="utf-8", errors="replace")
    return r.stdout.strip().splitlines(), r.stderr[-300:]

def pidls():
    sh = ctypes.windll.shell32
    sh.ILCreateFromPathW.restype = sh.ILFindLastID.restype = ctypes.c_void_p
    sh.ILCreateFromPathW.argtypes, sh.ILFindLastID.argtypes, sh.ILFree.argtypes = [ctypes.c_wchar_p], [ctypes.c_void_p], [ctypes.c_void_p]
    sh.SHOpenFolderAndSelectItems.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_void_p, ctypes.c_ulong]
    return sh

def way(paths, init="sta", hold=0.0, pump=False, absolute=False):
    sh, ole = pidls(), ctypes.windll.ole32
    r0 = ole.CoInitializeEx(None, 2 if init == "sta" else 0)
    home = sh.ILCreateFromPathW(os.path.dirname(paths[0]))
    ids = [sh.ILCreateFromPathW(p) for p in paths]
    arr = (ctypes.c_void_p * len(ids))(*[i if absolute else sh.ILFindLastID(i) for i in ids])
    t = time.time()
    r = sh.SHOpenFolderAndSelectItems(home, len(ids), arr, 0)
    took = time.time() - t
    if pump:
        from ctypes import wintypes
        m = wintypes.MSG(); u = ctypes.windll.user32
        while time.time() - t < hold:
            while u.PeekMessageW(ctypes.byref(m), None, 0, 0, 1):
                u.TranslateMessage(ctypes.byref(m)); u.DispatchMessageW(ctypes.byref(m))
            time.sleep(0.02)
    elif hold:
        time.sleep(hold)
    if r0 >= 0:
        ole.CoUninitialize()
    return hex(r & 0xFFFFFFFF), round(took, 2), hex(r0 & 0xFFFFFFFF)

ways = {
    "지금 방식(STA, 바로 끝냄)": dict(),
    "STA 뒤에 3초 기다림": dict(hold=3),
    "STA 와 메시지 돌리기 3초": dict(hold=3, pump=True),
    "MTA": dict(init="mta"),
    "MTA 3초": dict(init="mta", hold=3),
}
for k, (name, opt) in enumerate(ways.items()):
    for pick in (1, 3):
        d, fs = folder(f"{k}{pick}")
        out = []
        th = threading.Thread(target=lambda: out.append(way(fs[1:1 + pick], **opt)))
        th.start(); th.join()
        got = []
        for wait in (1, 2, 4):
            time.sleep(wait)
            got.append([x.split(" | ")[2] if x.count(" | ") >= 2 else x for x in seen()[0] if d in x])
        print(name, pick, out, got, flush=True)
print(seen())
# 같은 폴더가 이미 열려 있을 때
d, fs = folder("01")
print("이미 열린 폴더", way(fs[4:6]), end=" "); time.sleep(3); print([x for x in seen()[0] if d in x])
subprocess.run(f'explorer.exe /select,"{fs[5]}"'); time.sleep(3); print("explorer /select", [x for x in seen()[0] if d in x])
