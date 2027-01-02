"""알아낸 것을 적어 두는 곳(PC 의 %LOCALAPPDATA%\\sort). 사진 파일에는 아무것도 적지 않는다."""
from __future__ import annotations

import json
import os
import sqlite3
import threading
import time

import numpy as np

from .vols import app_data_dir

SCHEMA = """
CREATE TABLE IF NOT EXISTS files (
  id INTEGER PRIMARY KEY, vol TEXT, rel TEXT, name TEXT, kind TEXT, size INTEGER, mtime INTEGER, gone INTEGER DEFAULT 0, cloud INTEGER DEFAULT 0,
  main INTEGER, w INTEGER, h INTEGER, dur REAL, make TEXT, model TEXT, lat REAL, lon REAL, place TEXT,
  taken INTEGER, tsrc TEXT, doubt INTEGER DEFAULT 0, utaken INTEGER, src TEXT, shot INTEGER DEFAULT 0,
  head INTEGER DEFAULT 0, qsig BLOB, full BLOB,
  done INTEGER DEFAULT 0, err TEXT, ph INTEGER, dh INTEGER, cph INTEGER, cbox TEXT, focus REAL, light REAL, sharp REAL, flat INTEGER DEFAULT 0,
  emb BLOB, nface INTEGER DEFAULT 0, npeople INTEGER DEFAULT 0, UNIQUE (vol, rel));
CREATE INDEX IF NOT EXISTS files_main ON files(main);
CREATE INDEX IF NOT EXISTS files_size ON files(size);
CREATE TABLE IF NOT EXISTS sidecars (vol TEXT, rel TEXT, main INTEGER, PRIMARY KEY (vol, rel));
CREATE INDEX IF NOT EXISTS sidecars_main ON sidecars(main);
CREATE TABLE IF NOT EXISTS thumbs (id INTEGER PRIMARY KEY, jpg BLOB);
CREATE TABLE IF NOT EXISTS frames (file_id INTEGER, t REAL, ph INTEGER, dh INTEGER, emb BLOB);
CREATE INDEX IF NOT EXISTS frames_file ON frames(file_id);
CREATE TABLE IF NOT EXISTS faces (
  id INTEGER PRIMARY KEY, file_id INTEGER, x REAL, y REAL, w REAL, h REAL, score REAL, px REAL, sharp REAL, emb BLOB, crop BLOB,
  person INTEGER, sure INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS faces_file ON faces(file_id);
CREATE INDEX IF NOT EXISTS faces_person ON faces(person);
CREATE TABLE IF NOT EXISTS persons (id INTEGER PRIMARY KEY, name TEXT, hidden INTEGER DEFAULT 0, made REAL);
CREATE TABLE IF NOT EXISTS face_not (face INTEGER, person INTEGER, PRIMARY KEY (face, person));
CREATE TABLE IF NOT EXISTS cat_fix (file_id INTEGER, cat TEXT, yes INTEGER, PRIMARY KEY (file_id, cat));
CREATE TABLE IF NOT EXISTS marks (file_id INTEGER PRIMARY KEY, state TEXT, at REAL);
CREATE TABLE IF NOT EXISTS picks (kind TEXT, file_id INTEGER, yes INTEGER, at REAL, PRIMARY KEY (kind, file_id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS roots (id INTEGER PRIMARY KEY, vol TEXT, rel TEXT, title TEXT, at REAL, UNIQUE (vol, rel));
CREATE TABLE IF NOT EXISTS batches (id INTEGER PRIMARY KEY, kind TEXT, title TEXT, at REAL, undone INTEGER DEFAULT 0, csv TEXT);
CREATE TABLE IF NOT EXISTS moves (id INTEGER PRIMARY KEY, batch INTEGER, vol TEXT, src TEXT, dst TEXT, size INTEGER, state INTEGER DEFAULT 0, main INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS moves_batch ON moves(batch);
CREATE TABLE IF NOT EXISTS backup (vol TEXT, rel TEXT, name TEXT, size INTEGER, mtime INTEGER, qsig BLOB, gen INTEGER, PRIMARY KEY (vol, rel));
CREATE INDEX IF NOT EXISTS backup_size ON backup(size);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT);
"""
# faces.sure: 0 아직 모름, 1 자동으로 넣음, 2 사람이 확인, 3 기준 얼굴
# moves.state: 0 하려고 적어 둠, 1 옮김, 2 되돌림
# marks.state: del 지울 것, off 프로그램이 미리 한 표시를 사람이 푼 것
# picks: 제거의 묶음에서 남길 것으로 고른 것(yes 1), 미리 골라 둔 것을 사람이 푼 것(yes 0)


def f16(a) -> bytes | None:
    return None if a is None else np.asarray(a, np.float16).tobytes()


def unf16(b: bytes) -> np.ndarray:
    return np.frombuffer(b, np.float16).astype(np.float32)


def i64(u: int | None) -> int | None:
    """그림 지문은 부호 없는 64비트라, 부호 있는 수로 바꿔 넣는다."""
    return None if u is None else u - (1 << 64) if u >> 63 else u


class DB:
    def __init__(self, path: str | None = None):
        self.path = path or os.path.join(app_data_dir(), "sortbox.sqlite")
        self._tls = threading.local()
        self.lock = threading.RLock()
        c = self.c
        c.executescript(SCHEMA)
        c.execute("UPDATE marks SET state='off' WHERE state='keep'")      # 1.1 까지 쓰던 말
        c.commit()

    @property
    def c(self) -> sqlite3.Connection:
        c = getattr(self._tls, "c", None)
        if c is None:
            c = sqlite3.connect(self.path, timeout=60, check_same_thread=False)
            c.execute("PRAGMA journal_mode=WAL")
            c.execute("PRAGMA synchronous=NORMAL")
            c.execute("PRAGMA cache_size=-40000")
            self._tls.c = c
        return c

    def q(self, sql: str, args=()) -> list[tuple]:
        return self.c.execute(sql, args).fetchall()

    def one(self, sql: str, args=()):
        return self.c.execute(sql, args).fetchone()

    def run(self, sql: str, args=()) -> int:
        with self.lock:
            cur = self.c.execute(sql, args)
            self.c.commit()
            return cur.lastrowid

    def many(self, sql: str, rows) -> None:
        with self.lock:
            self.c.executemany(sql, rows)
            self.c.commit()

    def ids(self, sql: str, ids, args=()) -> list[tuple]:
        """sql 안의 {ids} 자리에 번호를 나눠 넣어 읽는다."""
        out, ids = [], list(ids)
        for i in range(0, len(ids), 800):
            part = ids[i:i + 800]
            out += self.q(sql.replace("{ids}", ",".join("?" * len(part))), (*args, *part))
        return out

    def ids_run(self, sql: str, ids, args=()) -> None:
        with self.lock:
            ids = list(ids)
            for i in range(0, len(ids), 800):
                part = ids[i:i + 800]
                self.c.execute(sql.replace("{ids}", ",".join("?" * len(part))), (*args, *part))
            self.c.commit()

    # ------------------------------------------------------------ 설정
    def get(self, key: str, default=None):
        r = self.one("SELECT value FROM settings WHERE key=?", (key,))
        return json.loads(r[0]) if r else default

    def set(self, key: str, value) -> None:
        self.run("INSERT OR REPLACE INTO settings VALUES (?,?)", (key, json.dumps(value, ensure_ascii=False)))

    # ------------------------------------------------------------ 인물
    def person(self, name: str) -> int:
        r = self.one("SELECT id FROM persons WHERE name=? AND hidden=0", (name,))
        return r[0] if r else self.run("INSERT INTO persons (name, made) VALUES (?,?)", (name, time.time()))

    def take_over(self) -> int:
        """예전 '사진 찾기'에서 이름 붙인 얼굴과 분류 목록을 한 번만 이어받는다. 그쪽 기록은 읽기만 한다."""
        if self.get("took_over") is not None or not os.environ.get("LOCALAPPDATA"):
            return 0
        old = os.path.join(os.environ["LOCALAPPDATA"], "USBPhotoFinder", "library.sqlite")
        n = 0
        if os.path.isfile(old):
            try:
                o = sqlite3.connect(f"file:{old.replace(os.sep, '/')}?mode=ro", uri=True, timeout=5)
                for pid, name in o.execute("SELECT id, name FROM persons WHERE hidden=0 AND name<>''").fetchall():
                    rows = o.execute("SELECT x, y, w, h, score, size_px, sharp, emb, crop FROM faces WHERE person_id=? AND assigned>=2 AND emb IS NOT NULL "
                                     "ORDER BY size_px DESC LIMIT 60", (pid,)).fetchall()
                    if rows:
                        new = self.person(name)
                        self.many("INSERT INTO faces (x, y, w, h, score, px, sharp, emb, crop, person, sure) VALUES (?,?,?,?,?,?,?,?,?,?,3)", [(*r, new) for r in rows])
                        n += 1
                r = o.execute("SELECT value FROM settings WHERE key='categories'").fetchone()
                if r and self.get("cats") is None:
                    own = [{"name": c["name"], "prompts": c.get("prompts", [])} for c in json.loads(r[0]) if c.get("prompts")]
                    if own:
                        self.set("old_cats", own)
                o.close()
            except (sqlite3.Error, ValueError, KeyError):
                pass
        self.set("took_over", n)
        return n
