"""Windows 와 이야기하는 일: 탐색기에서 골라 보이기, 연결된 프로그램으로 열기, 컷박스로 보내기, 디스크에서 다시 읽기."""
from __future__ import annotations

import ctypes
import json
import os
import subprocess
import sys
import threading
import time

from .vols import WIN, lp

log: list = []                            # 시험할 때 무엇을 열었는지 본다


def select(*groups: list[str]) -> int:
    """파일들이 든 폴더를 탐색기로 열고 그 파일들을 고른 상태로 둔다. 한 묶음은 한 폴더의 파일들이다."""
    groups = [g for g in ([p for p in ps if os.path.exists(lp(p))] for ps in groups) if g]
    n = sum(map(len, groups))
    log.append(("select", [p for g in groups for p in g]))
    if n and WIN:
        host.front()
        threading.Thread(target=_select, args=(groups,), daemon=True).start()
    return n


def _select(groups: list[list[str]]):
    sh, ole = ctypes.windll.shell32, ctypes.windll.ole32
    sh.ILCreateFromPathW.restype = sh.ILFindLastID.restype = ctypes.c_void_p
    sh.ILCreateFromPathW.argtypes, sh.ILFindLastID.argtypes, sh.ILFree.argtypes = [ctypes.c_wchar_p], [ctypes.c_void_p], [ctypes.c_void_p]
    sh.SHOpenFolderAndSelectItems.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_void_p, ctypes.c_ulong]
    ole.CoInitialize(None)
    made, calls = [], []
    try:
        for ps in groups:
            home = sh.ILCreateFromPathW(os.path.dirname(ps[0]))
            ids = [i for i in map(sh.ILCreateFromPathW, ps) if i]
            made += [i for i in (home, *ids) if i]
            if home and ids:
                calls.append((home, len(ids), (ctypes.c_void_p * len(ids))(*map(sh.ILFindLastID, ids))))
            else:
                os.startfile(os.path.dirname(ps[0]))  # noqa: S606
        for wait in (0, 0.5, 1.0):                           # 닫혀 있던 폴더는 처음에 창만 열리고, 열린 뒤에 다시 불러야 골라진다
            time.sleep(wait)
            for c in calls:
                sh.SHOpenFolderAndSelectItems(*c, 0)
    finally:
        for i in made:
            sh.ILFree(i)
        ole.CoUninitialize()


def open_with_default(path: str) -> bool:
    log.append(("open", path))
    if not os.path.exists(lp(path)):
        return False
    if WIN:
        host.front()
        os.startfile(path)  # noqa: S606
    return True


def cutbox() -> str | None:
    here = os.environ.get("SORTBOX_DIR") or os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))      # program\sortbox
    desk = os.path.join(os.path.expanduser("~"), "Desktop")
    for p in (os.environ.get("SORTBOX_CUTBOX", ""), os.path.join(here, "..", "cutbox", "CutBox.exe"), os.path.join(desk, "program", "cutbox", "CutBox.exe"),
              os.path.join(os.path.expanduser("~"), "OneDrive", "Desktop", "program", "cutbox", "CutBox.exe"), os.path.join(desk, "cutbox", "CutBox.exe")):
        if p and os.path.isfile(p):
            return os.path.abspath(p)
    return None


def send_to_cutbox(paths: list[str]) -> bool:
    exe = cutbox()
    log.append(("cutbox", paths))
    if not exe:
        return False
    host.front()
    subprocess.Popen([exe, *paths], cwd=os.path.dirname(exe), close_fds=True)
    return True


def desktop() -> str:
    if WIN:
        try:
            import winreg

            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders") as k:
                p = os.path.expandvars(winreg.QueryValueEx(k, "Desktop")[0])
                if os.path.isdir(p):
                    return p
        except OSError:
            pass
    p = os.environ.get("SORTBOX_DESKTOP") or os.path.join(os.path.expanduser("~"), "Desktop")
    return p if os.path.isdir(p) else os.path.expanduser("~")


# ---------------------------------------------------------------- 폴더 고르기 창 (창은 SortBox.exe 가 띄운다)
class Host:
    """SortBox.exe 와 표준 입출력으로 한 줄씩 주고받는다."""

    def __init__(self):
        self.lock, self.cv, self.answer = threading.Lock(), threading.Condition(), {}
        self.n = 0
        self.on = False

    def start(self, on_end):
        self.on = True

        def loop():
            for line in sys.stdin:
                try:
                    m = json.loads(line)
                except ValueError:
                    continue
                with self.cv:
                    self.answer[m.get("n")] = m.get("value")
                    self.cv.notify_all()
            on_end()                                         # 창이 닫혔다

        threading.Thread(target=loop, daemon=True).start()

    def tell(self, **m):
        if self.on:
            with self.lock:
                sys.stdout.write(json.dumps(m, ensure_ascii=False) + "\n")
                sys.stdout.flush()

    def ask(self, what: str, wait: float = 600, **more):
        if what == "folder" and os.environ.get("SORTBOX_PICK"):
            return os.environ["SORTBOX_PICK"]
        if not self.on:
            return None
        with self.cv:
            self.n += 1
            n = self.n
        self.tell(ask=what, n=n, **more)
        with self.cv:
            end = time.time() + wait
            while n not in self.answer and time.time() < end:
                self.cv.wait(min(5, wait))
            return self.answer.pop(n, None)

    def front(self):
        """다음에 여는 창(탐색기, 사진 보기)이 소트박스 뒤에 숨지 않게, 앞에 있는 SortBox.exe 가 자리를 내준다."""
        if self.on:
            self.ask("front", wait=1.0)


host = Host()


# ---------------------------------------------------------------- 디스크에서 다시 읽기
def read_back(path: str, size: int, sink) -> None:
    """방금 적은 파일을 Windows 의 임시 저장(캐시)이 아니라 디스크에서 직접 다시 읽는다."""
    if WIN:
        import mmap

        k = ctypes.windll.kernel32
        k.CreateFileW.restype = ctypes.c_void_p
        h = k.CreateFileW(ctypes.c_wchar_p(lp(path)), 0x80000000, 7, None, 3, 0x20000000 | 0x08000000, None)      # NO_BUFFERING | SEQUENTIAL_SCAN
        if h and h != ctypes.c_void_p(-1).value:
            n = 4 << 20
            m = mmap.mmap(-1, n)                             # 4KB 자리에 맞은 그릇
            buf = (ctypes.c_char * n).from_buffer(m)
            left, got = size, ctypes.c_uint32()
            try:
                while left > 0:
                    if not k.ReadFile(ctypes.c_void_p(h), buf, n, ctypes.byref(got), None) or not got.value:
                        raise OSError(f"다시 읽지 못함 ({k.GetLastError()})")
                    use = min(left, got.value)
                    sink(memoryview(m)[:use])
                    left -= use
                return
            finally:
                k.CloseHandle(ctypes.c_void_p(h))
                del buf
    with open(lp(path), "rb", buffering=0) as f:
        if hasattr(os, "posix_fadvise"):
            os.posix_fadvise(f.fileno(), 0, 0, os.POSIX_FADV_DONTNEED)
        while b := f.read(4 << 20):
            sink(b)


def copy_times(src: str, dst: str) -> None:
    """고친 날짜와 만든 날짜를 그대로 옮긴다."""
    s = os.stat(lp(src))
    os.utime(lp(dst), ns=(s.st_atime_ns, s.st_mtime_ns))
    if WIN:
        born = int(getattr(s, "st_birthtime", s.st_ctime) * 10_000_000) + 116444736000000000
        k = ctypes.windll.kernel32
        k.CreateFileW.restype = ctypes.c_void_p
        h = k.CreateFileW(ctypes.c_wchar_p(lp(dst)), 0x100, 7, None, 3, 0x02000000, None)
        if h and h != ctypes.c_void_p(-1).value:
            t = ctypes.c_uint64(born)
            k.SetFileTime(ctypes.c_void_p(h), ctypes.byref(t), None, None)
            k.CloseHandle(ctypes.c_void_p(h))
