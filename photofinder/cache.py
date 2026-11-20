"""검색하면서 계산한 '사진 지문'을 PC 에 기억해 두는 곳 (다음 검색을 빠르게).

USB 드라이브 문자(E:, F: ...)가 바뀌어도 알아보도록 '볼륨 일련번호 + 드라이브 안 경로' 로 저장.
파일 크기나 수정 시각이 바뀌면 자동으로 다시 계산.
"""
from __future__ import annotations

import os
import sqlite3
import sys
import threading

import numpy as np


def app_data_dir() -> str:
    if sys.platform == "win32":
        base = os.environ.get("LOCALAPPDATA") or os.path.expanduser("~")
    else:
        base = os.environ.get("XDG_CACHE_HOME") or os.path.expanduser("~/.cache")
    d = os.path.join(base, "USBPhotoFinder")
    os.makedirs(d, exist_ok=True)
    return d


_vol_cache: dict[str, tuple[str, str]] = {}


def volume_key(path: str) -> tuple[str, str]:
    """(볼륨 ID, 볼륨 루트)"""
    path = os.path.abspath(path)
    if sys.platform == "win32":
        drive = os.path.splitdrive(path)[0]
        root = drive + "\\"
        if root in _vol_cache:
            return _vol_cache[root]
        vid = root
        try:
            import ctypes

            serial = ctypes.c_uint32()
            name = ctypes.create_unicode_buffer(261)
            fs = ctypes.create_unicode_buffer(261)
            if ctypes.windll.kernel32.GetVolumeInformationW(
                ctypes.c_wchar_p(root), name, 261, ctypes.byref(serial), None, None, fs, 261
            ):
                vid = f"VOL-{serial.value:08X}"
        except Exception:
            pass
        _vol_cache[root] = (vid, root)
        return _vol_cache[root]
    # 리눅스/맥: 마운트 지점 기준
    p = path
    while not os.path.ismount(p):
        parent = os.path.dirname(p)
        if parent == p:
            break
        p = parent
    if p not in _vol_cache:
        _vol_cache[p] = (f"DEV-{os.stat(p).st_dev}", p)
    return _vol_cache[p]


class FeatureCache:
    VERSION = 2

    def __init__(self, path: str | None = None, enabled: bool = True):
        self.enabled = enabled
        self.path = path or os.path.join(app_data_dir(), "cache.sqlite")
        self.lock = threading.Lock()
        self.db = None
        if enabled:
            self._open()

    def _open(self):
        self.db = sqlite3.connect(self.path, check_same_thread=False)
        self.db.execute("PRAGMA journal_mode=WAL")
        self.db.execute("PRAGMA synchronous=NORMAL")
        self.db.execute(
            """CREATE TABLE IF NOT EXISTS feat (
                vol TEXT, rel TEXT, size INTEGER, mtime INTEGER, ver INTEGER,
                kind TEXT, src TEXT, w INTEGER, h INTEGER,
                times BLOB, hashes BLOB, emb BLOB,
                PRIMARY KEY (vol, rel))"""
        )
        self.pending = 0

    @staticmethod
    def key(path: str):
        vid, root = volume_key(path)
        rel = os.path.relpath(os.path.abspath(path), root).replace("\\", "/")
        return vid, rel

    def get(self, path: str, size: int, mtime: int):
        if not self.enabled:
            return None
        vid, rel = self.key(path)
        with self.lock:
            row = self.db.execute(
                "SELECT size, mtime, ver, kind, src, w, h, times, hashes, emb FROM feat WHERE vol=? AND rel=?",
                (vid, rel),
            ).fetchone()
        if not row or row[0] != size or row[1] != mtime or row[2] != self.VERSION:
            return None
        _, _, _, kind, src, w, h, times, hashes, emb = row
        n = len(hashes) // 16
        hs = np.frombuffer(hashes, dtype=np.uint64).reshape(n, 2)
        ts = np.frombuffer(times, dtype=np.float32) if times else None
        e = np.frombuffer(emb, dtype=np.float16).reshape(n, -1).astype(np.float32) if emb else None
        return dict(kind=kind, src=src, w=w, h=h, times=ts, hashes=[(int(a), int(b)) for a, b in hs], emb=e)

    def put(self, path, size, mtime, kind, src, w, h, times, hashes, emb):
        if not self.enabled:
            return
        vid, rel = self.key(path)
        hb = np.array(hashes, dtype=np.uint64).tobytes()
        tb = np.array(times, dtype=np.float32).tobytes() if times is not None else None
        eb = emb.astype(np.float16).tobytes() if emb is not None else None
        with self.lock:
            self.db.execute(
                "INSERT OR REPLACE INTO feat VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
                (vid, rel, size, mtime, self.VERSION, kind, src, w, h, tb, hb, eb),
            )
            self.pending += 1
            if self.pending >= 500:
                self.db.commit()
                self.pending = 0

    def commit(self):
        if self.db:
            with self.lock:
                self.db.commit()
                self.pending = 0

    def count(self) -> int:
        if not self.db:
            return 0
        with self.lock:
            return self.db.execute("SELECT COUNT(*) FROM feat").fetchone()[0]

    def clear(self):
        if self.db:
            with self.lock:
                self.db.execute("DELETE FROM feat")
                self.db.commit()
                self.db.execute("VACUUM")

    def close(self):
        if self.db:
            self.commit()
            self.db.close()
            self.db = None
