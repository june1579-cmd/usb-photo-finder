"""윈도우에서만: 내보낼 sort.exe 를 그대로 열어 본다.

    python tests/upgrade.py <sort.exe> <parts 폴더> <소트박스의 소스 폴더> <sort 1.1 의 소스 폴더> <그림 넣을 폴더>

1. 처음 쓰는 PC: 조각을 풀고 열린다, 바탕 화면에 아이콘이 한 번만 생긴다, 갑자기 꺼져도 엔진이 남지 않는다
2. 소트박스를 쓰던 PC: 예전 창이 열려 있어도 물어보고 닫은 뒤, 기록과 실행 파일을 이어받고 예전 폴더를 치운다
3. sort 1.1 을 쓰던 PC: sort.exe 만 바꿔 넣으면 새 판으로 열리고, 해 둔 표시가 그대로 있다
"""
import ctypes
import os
import shutil
import sqlite3
import subprocess
import sys
import time
from ctypes import wintypes

NEW, PARTS, BEFORE, LAST, OUT = (os.path.abspath(a) for a in sys.argv[1:6])
DATA = os.environ["LOCALAPPDATA"]
WORK = os.path.join(os.path.dirname(NEW), "new")
fails = []
u = ctypes.windll.user32
for f in (u.FindWindowW, u.GetDlgItem, u.FindWindowExW):
    f.restype = wintypes.HWND
u.GetDlgItem.argtypes = [wintypes.HWND, ctypes.c_int]
u.FindWindowExW.argtypes = [wintypes.HWND, wintypes.HWND, ctypes.c_wchar_p, ctypes.c_wchar_p]
u.PostMessageW.argtypes = [wintypes.HWND, ctypes.c_uint, ctypes.c_size_t, ctypes.c_size_t]


def ok(what, good, extra=""):
    print(("  맞음  " if good else "  틀림  ") + what + (f"  [{extra}]" if extra != "" else ""), flush=True)
    if not good:
        fails.append(what)


def ps(code):
    r = subprocess.run(["powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; " + code], capture_output=True, encoding="utf-8", errors="replace")
    return r.stdout.strip()


def shot(name):
    ps("Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=[System.Windows.Forms.Screen]::PrimaryScreen.Bounds; $i=New-Object System.Drawing.Bitmap $b.Width,$b.Height; "
       "[System.Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save('" + os.path.join(OUT, name + ".png") + "')")


def until(test, sec):
    t = time.time()
    while time.time() - t < sec:
        if test():
            return True
        time.sleep(0.2)
    return False


def starts(folder):
    try:
        with open(os.path.join(DATA, folder, "log.txt"), encoding="utf-8") as f:
            return f.read().count("시작")
    except OSError:
        return 0


def engines():
    return [x for x in ps("(Get-CimInstance Win32_Process -Filter \"Name='pythonw.exe'\").CommandLine").splitlines() if "run.py" in x]


def close(cls, proc=None):
    u.PostMessageW(u.FindWindowW(cls, None), 0x0010, 0, 0)
    if proc is None:                                          # 아이콘으로 열면 프로그램을 우리가 띄운 것이 아니다
        return 0 if until(lambda: not ps("(Get-Process sort -ErrorAction SilentlyContinue).Id"), 30) else "닫히지 않음"
    try:
        return proc.wait(30)
    except subprocess.TimeoutExpired:
        return "닫히지 않음"


def clean():
    for d in ("sort", "SortBox"):
        shutil.rmtree(os.path.join(DATA, d), ignore_errors=True)
    if os.path.exists(LNK):
        os.remove(LNK)


DESK = ps("[Environment]::GetFolderPath('Desktop')")
LNK = os.path.join(DESK, "sort.lnk")
os.makedirs(OUT, exist_ok=True)
shutil.rmtree(WORK, ignore_errors=True)

print("처음 쓰는 PC")
clean()
home = os.path.join(WORK, "처음", "sort")
os.makedirs(home)
exe = shutil.copy(NEW, home)
shutil.copytree(PARTS, os.path.join(home, "parts"))
t = time.time()
p = subprocess.Popen([exe])
time.sleep(3)
shot("새 PC 1")
ok("열린다", until(lambda: starts("sort") == 1, 240), f"{time.time() - t:.0f}초")
ok("창 이름이 sort", bool(u.FindWindowW("sortWindow", "sort")))
ok("바탕 화면에 아이콘이 생긴다", until(lambda: os.path.exists(LNK), 15), LNK)
info = ps(f"$l=(New-Object -ComObject Shell.Application).NameSpace('{DESK}').ParseName('sort.lnk').GetLink; $l.Path; $l.WorkingDirectory; $l.Description").splitlines()
ok("아이콘이 sort.exe 를 가리킨다", info == [exe, home, "사진과 동영상 정리"], info)
ok("다 푼 조각은 치운다", not os.path.exists(os.path.join(home, "parts")))
time.sleep(4)
shot("새 PC 2")
ps("(New-Object -ComObject Shell.Application).MinimizeAll()")
time.sleep(1.5)
shot("바탕 화면")
doors = ps("$i=(Get-Process pythonw).Id; Get-NetTCPConnection -State Listen | ? { $_.OwningProcess -in $i } | % LocalAddress").split()
ok("밖으로 열린 창구가 없다", doors and set(doors) == {"127.0.0.1"}, doors)
p.kill()
ok("갑자기 꺼져도 엔진이 남지 않는다", until(lambda: not engines(), 8), engines())
t = time.time()
os.startfile(LNK)
ok("아이콘을 두 번 누르면 바로 열린다", until(lambda: starts("sort") == 2, 60), f"{time.time() - t:.1f}초")
time.sleep(2)
os.startfile(LNK)
time.sleep(3)
ok("또 눌러도 하나만 열려 있다", len(ps("(Get-Process sort).Id").split()) == 1 and len(engines()) == 1 and starts("sort") == 2)
ok("닫힌다", close("sortWindow") == 0)
os.remove(LNK)
p = subprocess.Popen([exe])
ok("아이콘을 지우고도 열린다", until(lambda: starts("sort") == 3, 60))
time.sleep(4)
ok("지운 아이콘은 다시 만들지 않는다", not os.path.exists(LNK))
ok("닫힌다", close("sortWindow", p) == 0)
ok("엔진도 끝난다", until(lambda: not engines(), 8))

print("소트박스를 쓰던 PC")
clean()
base = os.path.join(WORK, "쓰던 PC")
old, home = os.path.join(base, "sortbox"), os.path.join(base, "sort")
os.makedirs(old)
was = shutil.copy(os.path.join(BEFORE, "launcher", "SortBox.exe"), old)
for n in ("사용법.txt", "라이선스.txt"):
    shutil.copy(os.path.join(BEFORE, n), old)
shutil.copytree(PARTS, os.path.join(old, "parts"))
o = subprocess.Popen([was])
ok("예전 소트박스가 열린다", until(lambda: starts("SortBox") == 1, 240))
time.sleep(3)
db = sqlite3.connect(os.path.join(DATA, "SortBox", "sortbox.sqlite"), timeout=20)
db.execute("INSERT OR REPLACE INTO settings VALUES ('theme', '\"plum\"')")
db.execute("INSERT INTO settings VALUES ('시험', '\"보존\"')")
db.commit()
db.close()
with open(os.path.join(DATA, "SortBox", "theme.txt"), "w") as f:
    f.write("plum")
os.makedirs(home)
exe = shutil.copy(NEW, home)
shutil.copytree(PARTS, os.path.join(home, "parts"))          # 조각도 함께 준다. 이어받으면 풀지 않고 치운다
with open(os.path.join(old, "runtime", "예전 것.txt"), "w") as f:
    f.write("이어받았는지 보려고")
p = subprocess.Popen([exe])
box = []
ok("예전 창을 닫아도 되는지 묻는다", until(lambda: box.append(u.FindWindowW("#32770", "sort")) or box[-1], 20))
time.sleep(1)
shot("이름 바꾸기 1")
ok("묻는 동안 예전 창은 그대로", o.poll() is None)
t = time.time()
u.PostMessageW(u.GetDlgItem(box[-1], 1) or u.FindWindowExW(box[-1], None, "Button", None), 0x00F5, 0, 0)
ok("이어받아 열린다", until(lambda: starts("sort") == 2, 120), f"{time.time() - t:.1f}초")
ok("예전 창은 스스로 닫혔다", o.poll() == 0, o.poll())
time.sleep(5)
shot("이름 바꾸기 2")
ok("기록 폴더가 새 이름으로 옮겨졌다", not os.path.exists(os.path.join(DATA, "SortBox")), os.listdir(os.path.join(DATA, "sort")))
db = sqlite3.connect(os.path.join(DATA, "sort", "sortbox.sqlite"), timeout=20)
ok("기록이 그대로 있다", db.execute("SELECT value FROM settings WHERE key='시험'").fetchall() == [('"보존"',)])
db.close()
ok("예전 폴더는 치웠다", until(lambda: not os.path.exists(old), 20), os.listdir(base))
ok("실행 파일도 이어받았다", os.path.exists(os.path.join(home, "runtime", "예전 것.txt")))
ok("조각은 치웠다", not os.path.exists(os.path.join(home, "parts")), os.listdir(home))
ok("바탕 화면에 아이콘이 생긴다", os.path.exists(LNK))
ok("닫힌다", close("sortWindow", p) == 0)
with open(os.path.join(DATA, "sort", "log.txt"), encoding="utf-8") as f:
    log = f.read()
ok("기록에 오류 없음", "Traceback" not in log, log[-800:] if "Traceback" in log else "")

print("sort 1.1 을 쓰던 PC")
clean()
home = os.path.join(WORK, "고치기", "sort")
os.makedirs(home)
exe = shutil.copy(os.path.join(LAST, "launcher", "sort.exe"), home)
shutil.copytree(PARTS, os.path.join(home, "parts"))
p = subprocess.Popen([exe])
ok("1.1 이 열린다", until(lambda: starts("sort") == 1, 240))
time.sleep(3)
ok("닫힌다", close("sortWindow", p) == 0)
ok("조각은 이미 없다", not os.path.exists(os.path.join(home, "parts")))
db = sqlite3.connect(os.path.join(DATA, "sort", "sortbox.sqlite"), timeout=20)
db.executemany("INSERT INTO marks VALUES (?,?,0)", [(7001, "keep"), (7002, "del")])
db.commit()
db.close()
app = os.path.join(home, "runtime", "app")
was = os.listdir(app)
shutil.copy(NEW, home)                                       # 실행 파일만 바꿔 넣는다
t = time.time()
p = subprocess.Popen([exe])
ok("실행 파일만 바꿔도 바로 열린다", until(lambda: starts("sort") == 2, 60), f"{time.time() - t:.1f}초")
time.sleep(4)
shot("고친 뒤")
now = os.listdir(app)
ok("새 판으로 바뀌었다", len(now) == 1 and now != was, [was, now])
db = sqlite3.connect(os.path.join(DATA, "sort", "sortbox.sqlite"), timeout=20)
ok("해 둔 표시가 그대로 있다", sorted(db.execute("SELECT file_id, state FROM marks").fetchall()) == [(7001, "off"), (7002, "del")])
db.close()
ok("닫힌다", close("sortWindow", p) == 0)
with open(os.path.join(DATA, "sort", "log.txt"), encoding="utf-8") as f:
    log = f.read()
ok("기록에 오류 없음", "Traceback" not in log, log[-800:] if "Traceback" in log else "")
print(f"\n틀린 것 {len(fails)}개" if fails else "\n모두 맞음")
sys.exit(1 if fails else 0)
