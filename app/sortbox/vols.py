"""드라이브 알아보기. 드라이브 문자(E:, F: …)가 바뀌어도 같은 드라이브로 안다.

파일의 자리는 언제나 (드라이브 번호, 드라이브 안 경로) 두 가지로 적는다.
"""
from __future__ import annotations

import ctypes
import json
import os
import sys
import threading
import time
from dataclasses import asdict, dataclass

WIN = sys.platform == "win32"
SKIP_BIN = ("stick", "net")          # 지우면 휴지통에 들어가지 않는 곳


@dataclass(frozen=True)
class Vol:
    id: str
    root: str          # 'D:\\'
    letter: str        # 'D:'
    label: str
    kind: str          # disk / stick / net
    external: bool
    system: bool
    total: int
    free: int

    @property
    def title(self) -> str:
        if self.label and self.external:
            return f"{self.label} {self.letter}"
        name = {"stick": "USB 메모리", "net": "네트워크 드라이브"}.get(self.kind) or ("외장하드" if self.external else "내 PC 드라이브")
        return f"{name} {self.letter}"

    def dict(self):
        return {**asdict(self), "title": self.title}


_lock = threading.Lock()
_seen: tuple[float, list[Vol]] = (0.0, [])


def app_data_dir() -> str:
    d = os.environ.get("SORTBOX_DATA")
    if not d:
        base = os.environ.get("LOCALAPPDATA") if WIN else os.environ.get("XDG_CACHE_HOME")
        d = os.path.join(base or os.path.expanduser("~/.cache"), "SortBox")
    os.makedirs(d, exist_ok=True)
    return d


def volumes(fresh: bool = False) -> list[Vol]:
    global _seen
    with _lock:
        if fresh or time.time() - _seen[0] > 3:
            _seen = (time.time(), _windows() if WIN and not os.environ.get("SORTBOX_DRIVES") else _pretend())
        return _seen[1]


def by_id(vid: str) -> Vol | None:
    return next((v for v in volumes() if v.id == vid), None)


def locate(path: str) -> tuple[Vol, str] | None:
    """진짜 경로 → (드라이브, 드라이브 안 경로 '아이폰 사진/2026-12')"""
    p = os.path.abspath(path)
    best = None
    for v in volumes():
        r = v.root.rstrip("\\/")
        a, b = (p.lower(), r.lower()) if WIN else (p, r)
        if a == b or a.startswith(b + os.sep):
            if best is None or len(v.root) > len(best[0].root):
                best = (v, p[len(r):].strip("\\/").replace("\\", "/"))
    return best


def full(vid: str, rel: str) -> str | None:
    """(드라이브 번호, 드라이브 안 경로) → 지금의 진짜 경로. 드라이브가 꽂혀 있지 않으면 None."""
    v = by_id(vid)
    if not v:
        return None
    return os.path.join(v.root, *rel.split("/")) if rel else v.root


def show(vid: str, rel: str) -> str:
    """화면에 적을 경로"""
    v = by_id(vid)
    return (v.letter if v else "?:") + "\\" + rel.replace("/", "\\")


def lp(path: str) -> str:
    r"""Windows 에서 260자가 넘는 경로도 다룰 수 있게 \\?\ 를 붙인다."""
    if WIN and len(path) > 235 and not path.startswith("\\\\?\\"):
        path = os.path.abspath(path)
        return "\\\\?\\UNC" + path[1:] if path.startswith("\\\\") else "\\\\?\\" + path
    return path


# ---------------------------------------------------------------- 시험용 드라이브
def _pretend() -> list[Vol]:
    raw = os.environ.get("SORTBOX_DRIVES")
    if not raw:
        st = os.statvfs("/") if hasattr(os, "statvfs") else None
        return [Vol("DEV-root", "/", "/:", "", "disk", False, True, st.f_blocks * st.f_frsize if st else 0, st.f_bavail * st.f_frsize if st else 0)]
    out = []
    for d in json.loads(raw):
        if os.path.isdir(d["root"]):
            out.append(Vol("VOL-" + d["letter"][0], os.path.abspath(d["root"]), d["letter"], d.get("label", ""), d.get("kind", "disk"),
                           d.get("external", False), d.get("system", False), int(d.get("total", 1e12)), int(d.get("free", 4e11))))
    return out


# ---------------------------------------------------------------- Windows
def _windows() -> list[Vol]:
    k = ctypes.windll.kernel32
    old = k.SetErrorMode(1)              # 빈 카드 리더에 '디스크를 넣으세요' 창이 뜨지 않게
    try:
        mask, out, used = k.GetLogicalDrives(), [], set()
        for i in range(26):
            if not mask >> i & 1:
                continue
            letter = chr(65 + i) + ":"
            v = _look(k, letter)
            if v:
                if v.id in used:         # 통째로 복제한 드라이브는 번호까지 같다
                    v = Vol(v.id + "#" + letter[0], *list(asdict(v).values())[1:])
                used.add(v.id)
                out.append(v)
        return out
    finally:
        k.SetErrorMode(old)


_usb: dict[str, bool] = {}


def _look(k, letter: str) -> Vol | None:
    root = letter + "\\"
    t = k.GetDriveTypeW(ctypes.c_wchar_p(root))
    if t not in (2, 3, 4, 6):
        return None
    label, fs = ctypes.create_unicode_buffer(261), ctypes.create_unicode_buffer(261)
    serial = ctypes.c_uint32()
    if not k.GetVolumeInformationW(ctypes.c_wchar_p(root), label, 261, ctypes.byref(serial), None, None, fs, 261):
        return None
    free, total = ctypes.c_uint64(), ctypes.c_uint64()
    if not k.GetDiskFreeSpaceExW(ctypes.c_wchar_p(root), ctypes.byref(free), ctypes.byref(total), None):
        return None
    system = letter.upper() == os.environ.get("SystemDrive", "C:").upper()
    vid = f"VOL-{serial.value:08X}"
    if letter + vid not in _usb:
        _usb[letter + vid] = t != 4 and _over_usb(k, letter)
    kind = "net" if t == 4 else "stick" if t == 2 else "disk"
    return Vol(vid, root, letter, label.value, kind, not system and (t == 2 or _usb[letter + vid]), system, total.value, free.value)


def _over_usb(k, letter: str) -> bool:
    k.CreateFileW.restype = ctypes.c_void_p
    h = k.CreateFileW(ctypes.c_wchar_p("\\\\.\\" + letter), 0, 3, None, 3, 0, None)
    if not h or h == ctypes.c_void_p(-1).value:
        return False
    try:
        query, out, got = (ctypes.c_uint32 * 3)(), (ctypes.c_uint8 * 1024)(), ctypes.c_uint32()
        ok = k.DeviceIoControl(ctypes.c_void_p(h), 0x2D1400, query, 12, out, 1024, ctypes.byref(got), None)
        return bool(ok) and got.value >= 32 and int.from_bytes(bytes(out[28:32]), "little") in (7, 4)
    finally:
        k.CloseHandle(ctypes.c_void_p(h))


def pictures_dirs() -> list[tuple[str, str]]:
    """처음 화면에서 권할 PC 안 폴더: (이름, 경로)"""
    home = os.path.expanduser("~")
    out = []
    if WIN:
        import winreg

        try:
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders") as key:
                for value, name in (("My Pictures", "사진"), ("My Video", "동영상"), ("{374DE290-123F-4565-9164-39C4925E467B}", "다운로드"), ("Desktop", "바탕 화면")):
                    try:
                        out.append((name, os.path.expandvars(winreg.QueryValueEx(key, value)[0])))
                    except OSError:
                        pass
        except OSError:
            pass
    for name, sub in (("사진", "Pictures"), ("동영상", "Videos"), ("다운로드", "Downloads"), ("바탕 화면", "Desktop")):
        if name not in [n for n, _ in out]:
            out.append((name, os.path.join(home, sub)))
    return [(n, p) for n, p in out if os.path.isdir(p)]
