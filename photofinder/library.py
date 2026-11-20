"""정리용 사진 정보 저장소 (PC 의 %LOCALAPPDATA%\\USBPhotoFinder\\library.sqlite).

사진 파일은 건드리지 않고, 분석 결과(날짜·위치·얼굴·AI 특징·작은 썸네일)만 저장.
USB 드라이브 문자가 바뀌어도 '볼륨 일련번호 + 드라이브 안 경로'로 알아봄.
"""
from __future__ import annotations

import json
import os
import sqlite3
import threading
import time

import numpy as np

from .cache import app_data_dir, volume_key

SCHEMA = """
CREATE TABLE IF NOT EXISTS photos (
  id INTEGER PRIMARY KEY, vol TEXT, rel TEXT, path TEXT, size INTEGER, mtime INTEGER, kind TEXT,
  ver INTEGER, faces_done INTEGER DEFAULT 0, taken REAL, taken_src TEXT, lat REAL, lon REAL, place TEXT,
  w INTEGER, h INTEGER, nfaces INTEGER DEFAULT 0, npeople INTEGER DEFAULT 0, main_face REAL DEFAULT 0,
  sharp REAL, shot INTEGER DEFAULT 0, emb BLOB, thumb BLOB, analyzed REAL,
  UNIQUE (vol, rel));
CREATE INDEX IF NOT EXISTS photos_rel ON photos(vol, rel);
CREATE TABLE IF NOT EXISTS faces (
  id INTEGER PRIMARY KEY, photo_id INTEGER, x REAL, y REAL, w REAL, h REAL, score REAL, size_px REAL,
  sharp REAL, emb BLOB, crop BLOB, person_id INTEGER, assigned INTEGER DEFAULT 0, cluster INTEGER);
CREATE INDEX IF NOT EXISTS faces_photo ON faces(photo_id);
CREATE INDEX IF NOT EXISTS faces_person ON faces(person_id);
CREATE TABLE IF NOT EXISTS persons (id INTEGER PRIMARY KEY, name TEXT, hidden INTEGER DEFAULT 0, created REAL);
CREATE TABLE IF NOT EXISTS face_reject (face_id INTEGER, person_id INTEGER, PRIMARY KEY (face_id, person_id));
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE IF NOT EXISTS skipped (vol TEXT, rel TEXT, size INTEGER, mtime INTEGER, reason TEXT, at REAL,
  PRIMARY KEY (vol, rel));
"""

ANALYSIS_VER = 1
# assigned: 0 = 미지정, 1 = 자동 추정, 2 = 사람이 확인, 3 = 기준 사진(등록)


def f16(a: np.ndarray | None) -> bytes | None:
    return None if a is None else np.asarray(a, np.float16).tobytes()


def unf16(b: bytes | None, dim: int) -> np.ndarray | None:
    return None if b is None else np.frombuffer(b, np.float16).astype(np.float32).reshape(-1, dim)


class Library:
    def __init__(self, path: str | None = None):
        self.path = path or os.path.join(app_data_dir(), "library.sqlite")
        self._tls = threading.local()
        self.write_lock = threading.RLock()
        c = self.conn()
        c.executescript(SCHEMA)
        c.commit()

    def conn(self) -> sqlite3.Connection:
        c = getattr(self._tls, "c", None)
        if c is None:
            c = sqlite3.connect(self.path, timeout=30, check_same_thread=False)
            c.execute("PRAGMA journal_mode=WAL")
            c.execute("PRAGMA synchronous=NORMAL")
            self._tls.c = c
        return c

    # ------------------------------------------------------------ 위치 키
    @staticmethod
    def key(path: str):
        vid, root = volume_key(path)
        rel = os.path.relpath(os.path.abspath(path), root).replace("\\", "/")
        return vid, rel, root

    def root_prefix(self, folder: str):
        vid, rel, root = self.key(folder)
        rel = "" if rel == "." else rel.rstrip("/") + "/"
        return vid, rel, root

    # ------------------------------------------------------------ 사진
    def status(self, path, size, mtime, need_faces: bool):
        vid, rel, _ = self.key(path)
        r = self.conn().execute("SELECT id, size, mtime, ver, faces_done FROM photos WHERE vol=? AND rel=?",
                                (vid, rel)).fetchone()
        if not r:
            sk = self.conn().execute("SELECT size, mtime FROM skipped WHERE vol=? AND rel=?", (vid, rel)).fetchone()
            if sk and sk[0] == size and sk[1] == mtime:
                return None, True       # 예전에 읽지 못한 파일 → 다시 시도하지 않음
            return None, False
        pid, s, m, v, fd = r
        ok = s == size and m == mtime and v == ANALYSIS_VER and (fd or not need_faces)
        return pid, ok

    def upsert_photo(self, path, size, mtime, kind, info: dict, faces: list | None):
        vid, rel, _ = self.key(path)
        c = self.conn()
        with self.write_lock:
            row = c.execute("SELECT id FROM photos WHERE vol=? AND rel=?", (vid, rel)).fetchone()
            vals = (path, size, mtime, kind, ANALYSIS_VER, 1 if faces is not None else 0, info.get("taken"),
                    info.get("taken_src"), info.get("lat"), info.get("lon"), info.get("place"), info.get("w"),
                    info.get("h"), info.get("nfaces", 0), info.get("npeople", 0), info.get("main_face", 0),
                    info.get("sharp"), info.get("shot", 0), f16(info.get("emb")), info.get("thumb"), time.time())
            if row:
                pid = row[0]
                c.execute("""UPDATE photos SET path=?, size=?, mtime=?, kind=?, ver=?, faces_done=?, taken=?, taken_src=?,
                             lat=?, lon=?, place=?, w=?, h=?, nfaces=?, npeople=?, main_face=?, sharp=?, shot=?, emb=?,
                             thumb=?, analyzed=? WHERE id=?""", vals + (pid,))
                if faces is not None:
                    c.execute("DELETE FROM faces WHERE photo_id=?", (pid,))
            else:
                cur = c.execute("""INSERT INTO photos (path, size, mtime, kind, ver, faces_done, taken, taken_src, lat, lon,
                             place, w, h, nfaces, npeople, main_face, sharp, shot, emb, thumb, analyzed, vol, rel)
                             VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)""", vals + (vid, rel))
                pid = cur.lastrowid
            for f in faces or []:
                c.execute("INSERT INTO faces (photo_id, x, y, w, h, score, size_px, sharp, emb, crop) VALUES (?,?,?,?,?,?,?,?,?,?)",
                          (pid, *f.box, f.score, f.size_px, f.sharp, f16(f.emb), f.crop))
        return pid

    def commit(self):
        with self.write_lock:
            self.conn().commit()

    def mark_skipped(self, path, size, mtime, reason):
        vid, rel, _ = self.key(path)
        with self.write_lock:
            self.conn().execute("INSERT OR REPLACE INTO skipped VALUES (?,?,?,?,?,?)",
                                (vid, rel, size, mtime, reason[:300], time.time()))
            self.conn().commit()

    def skipped_under(self, folder):
        vid, prefix, root = self.root_prefix(folder)
        rows = self.conn().execute("SELECT rel, reason FROM skipped WHERE vol=? AND rel LIKE ? ESCAPE '\\'",
                                   (vid, prefix.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%")).fetchall()
        return [(os.path.join(root, r), why) for r, why in rows]

    def clear_skipped(self, folder):
        vid, prefix, _ = self.root_prefix(folder)
        with self.write_lock:
            self.conn().execute("DELETE FROM skipped WHERE vol=? AND substr(rel, 1, ?)=?", (vid, len(prefix), prefix))
            self.conn().commit()

    def photos_under(self, folder: str):
        vid, prefix, root = self.root_prefix(folder)
        rows = self.conn().execute(
            """SELECT id, rel, path, size, mtime, kind, taken, taken_src, lat, lon, place, w, h, nfaces, npeople,
                      main_face, sharp, shot, emb FROM photos WHERE vol=? AND rel LIKE ? ESCAPE '\\'""",
            (vid, prefix.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%")).fetchall()
        return rows, root

    def thumb(self, pid: int) -> bytes | None:
        r = self.conn().execute("SELECT thumb FROM photos WHERE id=?", (pid,)).fetchone()
        return r[0] if r else None

    def face_crop(self, fid: int) -> bytes | None:
        r = self.conn().execute("SELECT crop FROM faces WHERE id=?", (fid,)).fetchone()
        return r[0] if r else None

    def delete_photo(self, pid: int):
        with self.write_lock:
            c = self.conn()
            c.execute("DELETE FROM faces WHERE photo_id=?", (pid,))
            c.execute("DELETE FROM photos WHERE id=?", (pid,))
            c.commit()

    def moved_photo(self, pid: int, new_path: str):
        vid, rel, _ = self.key(new_path)
        with self.write_lock:
            c = self.conn()
            c.execute("DELETE FROM photos WHERE vol=? AND rel=? AND id<>?", (vid, rel, pid))
            c.execute("UPDATE photos SET vol=?, rel=?, path=? WHERE id=?", (vid, rel, new_path, pid))
            c.commit()

    # ------------------------------------------------------------ 얼굴·인물
    def faces_for_photos(self, pids: list[int]):
        """(face_id, photo_id, box, score, size_px, sharp, emb, person_id, assigned)"""
        c = self.conn()
        c.execute("CREATE TEMP TABLE IF NOT EXISTS _p (id INTEGER PRIMARY KEY)")
        c.execute("DELETE FROM _p")
        c.executemany("INSERT INTO _p VALUES (?)", [(p,) for p in pids])
        return c.execute("""SELECT f.id, f.photo_id, f.x, f.y, f.w, f.h, f.score, f.size_px, f.sharp, f.emb,
                                   f.person_id, f.assigned FROM faces f JOIN _p ON f.photo_id=_p.id""").fetchall()

    def person_faces(self, confirmed_only=True):
        """모든 인물의 확인된(또는 기준) 얼굴 지문"""
        q = "SELECT id, person_id, emb FROM faces WHERE person_id IS NOT NULL AND emb IS NOT NULL"
        if confirmed_only:
            q += " AND assigned>=2"
        return self.conn().execute(q).fetchall()

    def persons(self):
        return self.conn().execute("SELECT id, name, hidden FROM persons ORDER BY name").fetchall()

    def add_person(self, name: str) -> int:
        with self.write_lock:
            c = self.conn()
            r = c.execute("SELECT id FROM persons WHERE name=?", (name,)).fetchone()
            if r:
                return r[0]
            pid = c.execute("INSERT INTO persons (name, created) VALUES (?,?)", (name, time.time())).lastrowid
            c.commit()
            return pid

    def rename_person(self, person_id: int, name: str):
        with self.write_lock:
            self.conn().execute("UPDATE persons SET name=? WHERE id=?", (name, person_id))
            self.conn().commit()

    def assign_faces(self, face_ids: list[int], person_id: int, level: int = 2):
        with self.write_lock:
            c = self.conn()
            c.executemany("UPDATE faces SET person_id=?, assigned=? WHERE id=?", [(person_id, level, f) for f in face_ids])
            c.executemany("DELETE FROM face_reject WHERE face_id=? AND person_id=?", [(f, person_id) for f in face_ids])
            c.commit()

    def reject_faces(self, face_ids: list[int], person_id: int):
        with self.write_lock:
            c = self.conn()
            c.executemany("UPDATE faces SET person_id=NULL, assigned=0 WHERE id=? AND person_id=?",
                          [(f, person_id) for f in face_ids])
            c.executemany("INSERT OR IGNORE INTO face_reject VALUES (?,?)", [(f, person_id) for f in face_ids])
            c.commit()

    def rejects(self) -> set[tuple[int, int]]:
        return set(self.conn().execute("SELECT face_id, person_id FROM face_reject").fetchall())

    def merge_persons(self, src: int, dst: int):
        with self.write_lock:
            c = self.conn()
            c.execute("UPDATE faces SET person_id=? WHERE person_id=?", (dst, src))
            c.execute("UPDATE face_reject SET person_id=? WHERE person_id=?", (dst, src))
            c.execute("DELETE FROM persons WHERE id=?", (src,))
            c.commit()

    def delete_person(self, person_id: int):
        with self.write_lock:
            c = self.conn()
            c.execute("UPDATE faces SET person_id=NULL, assigned=0 WHERE person_id=?", (person_id,))
            c.execute("DELETE FROM faces WHERE person_id IS NULL AND photo_id IS NULL")
            c.execute("DELETE FROM persons WHERE id=?", (person_id,))
            c.commit()

    def add_reference_face(self, person_id: int, face) -> int:
        with self.write_lock:
            c = self.conn()
            fid = c.execute("""INSERT INTO faces (photo_id, x, y, w, h, score, size_px, sharp, emb, crop, person_id, assigned)
                               VALUES (NULL,?,?,?,?,?,?,?,?,?,?,3)""",
                            (*face.box, face.score, face.size_px, face.sharp, f16(face.emb), face.crop, person_id)).lastrowid
            c.commit()
            return fid

    def save_auto_assignments(self, rows: list[tuple[int, int | None, int]]):
        """(face_id, person_id or None, cluster) — 자동 추정 결과 저장 (확인된 얼굴은 건드리지 않음)"""
        with self.write_lock:
            c = self.conn()
            c.executemany("UPDATE faces SET person_id=?, assigned=CASE WHEN ? IS NULL THEN 0 ELSE 1 END, cluster=? "
                          "WHERE id=? AND assigned<2", [(p, p, k, f) for f, p, k in rows])
            c.commit()

    # ------------------------------------------------------------ 설정
    def get_setting(self, key, default=None):
        r = self.conn().execute("SELECT value FROM settings WHERE key=?", (key,)).fetchone()
        return json.loads(r[0]) if r else default

    def set_setting(self, key, value):
        with self.write_lock:
            self.conn().execute("INSERT OR REPLACE INTO settings VALUES (?,?)", (key, json.dumps(value, ensure_ascii=False)))
            self.conn().commit()

    def embeddings(self, pids: list[int]) -> dict[int, np.ndarray]:
        c = self.conn()
        c.execute("CREATE TEMP TABLE IF NOT EXISTS _q (id INTEGER PRIMARY KEY)")
        c.execute("DELETE FROM _q")
        c.executemany("INSERT INTO _q VALUES (?)", [(p,) for p in pids])
        return {i: unf16(e, 512)[0] for i, e in c.execute("SELECT p.id, p.emb FROM photos p JOIN _q ON p.id=_q.id") if e}
