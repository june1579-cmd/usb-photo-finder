"""얼굴·장면 분석을 일꾼(worker.py)에게 시키고 결과를 적는다. 꺼도 다음에 이어서 한다."""
from __future__ import annotations

import os
import queue
import struct
import subprocess
import sys
import threading
import time

from . import meta, vols
from .db import DB, i64
from .worker import receive, send

DONE_VER = 1
LIMIT = {"video": 180}                   # 한 파일에 쓰는 가장 긴 시간(초). 나머지는 90초


class Worker:
    def __init__(self, threads: int, faces: bool):
        cmd = [sys.executable, *(["-I"] if os.environ.get("SORTBOX_ISOLATED") else []), sys.argv[0], "--worker", str(threads), "1" if faces else "0"]
        flags = {"creationflags": 0x08000000 | 0x4000} if vols.WIN else {}        # 창 없이, 다른 일보다 조금 뒤로
        self.p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, **flags)
        self.q: queue.Queue = queue.Queue()
        self.lock = threading.Lock()
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        try:
            while (m := receive(self.p.stdout)) is not None:
                self.q.put(m)
        except (OSError, ValueError, struct.error, EOFError):
            pass
        self.q.put(("dead",))

    def give(self, job) -> bool:
        try:
            send(self.p.stdin, self.lock, job)
            return True
        except OSError:
            return False

    def kill(self):
        try:
            self.p.kill()
            self.p.wait(5)
        except (OSError, subprocess.TimeoutExpired):
            pass


class Analyze:
    def __init__(self, db: DB, say, stop):
        self.db, self.say, self.stop = db, say, stop
        self.w: Worker | None = None
        self.speed: list[tuple[float, float]] = []
        self.threads = max(2, min(6, (os.cpu_count() or 4) - 1))

    def left(self) -> tuple[int, int]:
        """(한 것, 모두)"""
        r = self.db.one("SELECT SUM(done>=? OR err IS NOT NULL), COUNT(*) FROM files WHERE gone=0 AND cloud=0 AND main IS NULL", (DONE_VER,))
        return r[0] or 0, r[1] or 0

    def close(self):
        if self.w:
            self.w.kill()
            self.w = None

    def run(self) -> bool:
        """남은 것을 모두 분석하면 True, 도중에 멈추면 False"""
        db = self.db
        there = {v.id for v in vols.volumes()}
        rows = [r for r in db.q("SELECT id, vol, rel, kind, shot, taken, size FROM files WHERE gone=0 AND cloud=0 AND main IS NULL AND done<? AND err IS NULL", (DONE_VER,)) if r[1] in there]
        if not rows:
            return True
        # 최근에 찍은 폴더부터, 폴더 안에서는 차례대로(외장하드의 바늘이 덜 움직인다)
        last: dict = {}
        for r in rows:
            d = (r[1], r[2].rpartition("/")[0])
            last[d] = max(last.get(d, 0), r[5] or 0)
        rows.sort(key=lambda r: (-last[r[1], r[2].rpartition("/")[0]], r[2]))
        kinds = {r[0]: r[3] for r in rows}
        cost = {r[0]: 6.0 if r[3] == "video" else 1.0 for r in rows}
        left = sum(cost.values())
        done, total = self.left()
        faces = db.get("faces", True)
        it, flying, alone = iter(rows), {}, []               # flying: 맡긴 것 → 시작한 때(0 이면 기다리는 중)
        jobs = {r[0]: r for r in rows}
        self.speed = []
        ready = False
        born, asked = time.time(), 0.0
        while True:
            if self.w is None:
                self.w, ready, born = Worker(self.threads, faces), False, time.time()
            stopping = self.stop()
            asked = (asked or time.time()) if stopping else 0.0
            if stopping and flying and time.time() - asked > 8:      # 오래 걸리는 파일을 기다리지 않는다. 다음에 다시 한다
                self.close()
                return False
            cap = 1 if alone else self.threads * 2 + 6
            while ready and not stopping and len(flying) < cap:
                r = jobs.get(alone.pop(0)) if alone else next(it, None)
                if r is None:
                    break
                p = vols.full(r[1], r[2])
                if not p:
                    return False
                if not self.w.give((r[0], vols.lp(p), r[3], bool(r[4]))):
                    alone.insert(0, r[0])
                    break
                flying[r[0]] = 0.0
            if ready and not flying:
                return not stopping
            try:
                m = self.w.q.get(timeout=0.4)
            except queue.Empty:
                m = None
            now = time.time()
            if m is None:
                if not ready and now - born > 180:
                    raise RuntimeError("분석 부품이 준비되지 않습니다")
                stuck = [i for i, t in flying.items() if t and now - t > LIMIT.get(kinds[i], 90)]
                if stuck:                                    # 멈춘 파일은 건너뛰고 일꾼을 새로 부른다
                    self.w.kill()
                    self.w = None
                    self._bad(stuck, "읽다가 멈춤")
                    alone += [i for i in flying if i not in stuck]
                    done += len(stuck)
                    flying.clear()
                continue
            if m[0] == "ready":
                ready = True
            elif m[0] == "start":
                flying[m[1]] = now
            elif m[0] in ("done", "fail"):
                i = m[1]
                flying.pop(i, None)
                done += 1
                left -= cost.get(i, 1)
                self.speed.append((now, cost.get(i, 1)))
                self.speed = self.speed[-400:]
                if m[0] == "fail":
                    p = vols.full(jobs[i][1], jobs[i][2])
                    if p and not os.path.exists(vols.lp(p)):  # 드라이브가 빠졌거나 그새 지운 것. 읽지 못하는 파일로 적지 않는다
                        if not os.path.exists(vols.full(jobs[i][1], "") or ""):
                            return False
                        db.run("UPDATE files SET gone=1 WHERE id=?", (i,))
                    else:
                        self._bad([i], m[2])
                else:
                    self._save(jobs[i], m[2])
                self.say("look", done, total, self._eta(left))
            elif m[0] == "dead":                             # 일꾼이 꺼졌다. 그때 풀던 것을 하나씩 다시 해 보며 범인을 찾는다
                self.w.kill()
                self.w = None
                if not ready and now - born < 20:
                    raise RuntimeError("분석 부품이 열리지 않습니다")
                busy = [i for i, t in flying.items() if t]
                if len(flying) == 1 and busy:
                    self._bad(busy, "읽다가 꺼짐")
                    done += 1
                else:
                    alone += busy + [i for i in flying if i not in busy]
                flying.clear()

    def _eta(self, left: float) -> int | None:
        s = self.speed
        if len(s) < 12 or s[-1][0] - s[0][0] < 3:
            return None
        return int(left / (sum(c for _, c in s[1:]) / (s[-1][0] - s[0][0])))

    def _bad(self, ids, why: str):
        self.db.many("UPDATE files SET err=? WHERE id=?", [(why, i) for i in ids])

    def _save(self, job, r: dict):
        i, _, rel, kind = job[:4]
        ph, dh = r["hash"][r["best"]]
        db = self.db
        with db.lock:
            c = db.c
            c.execute("UPDATE files SET done=?, ph=?, dh=?, cph=?, cbox=?, focus=?, light=?, sharp=?, flat=?, emb=?, nface=?, npeople=?, "
                      "w=COALESCE(?,w), h=COALESCE(?,h), dur=COALESCE(?,dur) WHERE id=?",
                      (DONE_VER, i64(ph), i64(dh), i64(r.get("cph")), r.get("cbox"), r["focus"], r["light"], r["sharp"], r["flat"], r["emb"][r["best"]],
                       r["nface"], r["npeople"], r.get("w"), r.get("h"), r.get("dur"), i))
            if r.get("made") and kind == "video":            # avi, wmv 처럼 앞부분만 읽어서는 날짜를 몰랐던 영상
                t = meta._iso_time(str(r["made"]))
                old = c.execute("SELECT tsrc FROM files WHERE id=?", (i,)).fetchone()
                if t and meta.sane(t) and old and old[0] == "mtime":
                    if str(r["made"]).endswith("Z"):
                        t = meta.wall_from_epoch(t)
                    c.execute("UPDATE files SET taken=?, tsrc='video', doubt=0 WHERE id=?", (t, i))
            c.execute("INSERT OR REPLACE INTO thumbs VALUES (?,?)", (i, r["thumb"]))
            c.execute("DELETE FROM frames WHERE file_id=?", (i,))
            if kind == "video":
                c.executemany("INSERT INTO frames VALUES (?,?,?,?,?)", [(i, t, i64(a), i64(b), e) for t, (a, b), e in zip(r["times"], r["hash"], r["emb"])])
            c.execute("DELETE FROM faces WHERE file_id=? AND sure<2", (i,))
            keep = c.execute("SELECT x, y, w, h FROM faces WHERE file_id=?", (i,)).fetchall()
            for f in r["faces"]:
                if not any(abs(f[0] - k[0]) < f[2] / 2 and abs(f[1] - k[1]) < f[3] / 2 for k in keep):
                    c.execute("INSERT INTO faces (file_id, x, y, w, h, score, px, sharp, emb, crop) VALUES (?,?,?,?,?,?,?,?,?,?)", (i, *f))
            c.commit()
