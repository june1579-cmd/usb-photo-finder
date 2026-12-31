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

def folder_n(n, count):
    d = rf"C:\시험 {n}\사진 모음"
    os.makedirs(d, exist_ok=True)
    fs = []
    for i in range(count):
        p = os.path.join(d, f"IMG_{i:05d}.jpg")
        open(p, "wb").write(b"x" * 100)
        fs.append(p)
    return d, fs

def look(d):
    r = subprocess.run(["powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; (New-Object -ComObject Shell.Application).Windows() | % { \"$($_.Document.Folder.Self.Path)|$($_.Document.SelectedItems().Count)\" }"], capture_output=True, encoding="utf-8", errors="replace")
    return [x.split("|")[1] for x in r.stdout.strip().splitlines() if x.split("|")[0] == d]

k = 0
for gaps in ((0.0,), (0.3,), (0.7,), (1.2,), (0.4, 0.8), (0.4, 0.8, 1.2)):
    for total, pick in ((6, 1), (6, 3), (3000, 2500)):
        k += 1
        d, fs = folder_n(f"b{k}", total)
        out = []
        def go():
            out.append(way(fs[1:1 + pick]))
            for g in gaps:
                time.sleep(g)
                out.append(way(fs[1:1 + pick]))
        t = time.time()
        th = threading.Thread(target=go); th.start(); th.join()
        used = round(time.time() - t, 2)
        time.sleep(1.5)
        print("사이", gaps, "파일", total, "고름", pick, "걸린", used, [o[1] for o in out], "창마다 골라진 수", look(d), flush=True)
