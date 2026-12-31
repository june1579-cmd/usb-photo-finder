"""파일을 옮기고 복사하는 일. 지키는 것 세 가지:

1. 지우지 않는다. 다른 드라이브로는 복사만 하고 원본은 그대로 둔다.
2. 덮어쓰지 않는다. 같은 이름이 있으면 내용이 같은지 보고, 다르면 ' (2)' 를 붙인다.
3. 되돌릴 수 있게 옮기기 전에 먼저 적어 둔다.
"""
from __future__ import annotations

import csv
import errno
import hashlib
import os
import threading
import time
import traceback
from collections import defaultdict
from datetime import datetime

from . import shell, vols
from .brain import Brain, F, safe_name
from .db import DB
from .engine import Engine
from .scan import GATHER_DIR, full_sig, quick_sig, walk

PART = ".sortbox-part"


class Stop(Exception):
    """더 할 수 없어 멈춘다(드라이브가 빠짐, 자리가 없음)"""


class Job:
    def __init__(self, kind: str, title: str):
        self.kind, self.title = kind, title
        self.done = self.total = self.bytes = self.all_bytes = 0
        self.at, self.end = time.time(), 0.0
        self.state, self.note, self.now = "run", "", ""
        self.skipped: list[tuple[str, str]] = []              # (파일, 까닭)
        self.result: dict = {}
        self.stop = False

    def skip(self, what: str, why: str):
        self.skipped.append((what, why))

    def dict(self) -> dict:
        why = defaultdict(int)
        for _, w in self.skipped:
            why[w] += 1
        t = (self.end or time.time()) - self.at
        speed = self.bytes / t if t > 1 and self.all_bytes else 0
        return {"kind": self.kind, "title": self.title, "done": self.done, "total": self.total, "bytes": self.bytes, "allBytes": self.all_bytes, "state": self.state,
                "note": self.note, "now": self.now, "skipped": sorted(why.items(), key=lambda x: -x[1]), "names": [n for n, _ in self.skipped[:200]],
                "result": self.result, "seconds": round(t, 1), "speed": speed, "eta": int((self.all_bytes - self.bytes) / speed) if speed and self.state == "run" else None}


class Ops:
    def __init__(self, db: DB, brain: Brain, engine: Engine):
        self.db, self.brain, self.engine = db, brain, engine
        self.job: Job | None = None
        self.lock = threading.Lock()
        with db.lock:                                        # 옮기다가 꺼졌으면, 실제로 옮겨졌는지 보고 기록을 맞춘다
            for i, vid, src, dst in db.q("SELECT id, vol, src, dst FROM moves WHERE state=0"):
                a, b = vols.full(vid, src), vols.full(vid, dst)
                if a and b:
                    moved = os.path.lexists(vols.lp(b)) and not os.path.lexists(vols.lp(a))
                    db.run("UPDATE moves SET state=1 WHERE id=?" if moved else "DELETE FROM moves WHERE id=?", (i,))

    def busy(self) -> bool:
        return bool(self.job and self.job.state == "run")

    def start(self, kind: str, title: str, fn, *args) -> bool:
        with self.lock:
            if self.busy():
                return False
            job = self.job = Job(kind, title)

        def run():
            shell.host.tell(busy=True)                       # 이동안 창을 닫으려 하면 SortBox.exe 가 한 번 묻는다
            try:
                with self.engine.rest():
                    fn(job, *args)
                job.state = "stopped" if job.stop else "done"
            except Stop as e:
                job.state, job.note = "fail", str(e)
            except OSError as e:
                job.state, job.note = "fail", reason(e)
            except Exception as e:
                self.engine.note(traceback.format_exc())
                job.state, job.note = "fail", f"뜻밖의 문제로 멈췄습니다 ({type(e).__name__})"
            job.end = time.time()
            shell.host.tell(busy=False)

        threading.Thread(target=run, daemon=True, name=kind).start()
        return True

    # ------------------------------------------------------------ 한 묶음 옮기기
    def _set(self, f: F) -> list[tuple[int, str, int]]:
        """함께 다녀야 하는 파일들: (번호 또는 0, 드라이브 안 경로, 크기)"""
        out = [(f.id, f.rel, f.size)] + [(s.id, s.rel, s.size) for s in f.subs]
        if f.nside:
            for (rel,) in self.db.q("SELECT rel FROM sidecars WHERE main=?", (f.id,)):
                p = vols.full(f.vol, rel)
                if p and os.path.exists(vols.lp(p)):
                    out.append((0, rel, os.path.getsize(vols.lp(p))))
        return out

    def _fresh(self, f: F) -> str:
        """기록과 지금 파일이 같은지. 다르면 까닭을 돌려준다."""
        for x in (f, *f.subs):
            p = vols.full(x.vol, x.rel)
            if not p:
                raise Stop("드라이브가 연결되어 있지 않습니다")
            try:
                s = os.stat(vols.lp(p))
            except OSError:
                if not os.path.exists(vols.full(x.vol, "") or ""):
                    raise Stop("드라이브가 빠졌습니다") from None
                return "파일이 보이지 않음"
            if s.st_size != x.size or abs(int(s.st_mtime) - x.mtime) > 2:
                return "그새 바뀐 파일"
        return ""

    def _names(self, folder: str, names: list[str], twin=None) -> list[str] | None:
        """겹치지 않는 이름들. twin(이미 있는 파일의 경로) 가 참이면 같은 파일이 있는 것이라 None"""
        if not any(os.path.lexists(vols.lp(os.path.join(folder, n))) for n in names):
            return names
        if twin and twin(os.path.join(folder, names[0])):
            return None
        for k in range(2, 10000):
            new = [f"{os.path.splitext(n)[0]} ({k}){os.path.splitext(n)[1]}" for n in names]
            if not any(os.path.lexists(vols.lp(os.path.join(folder, n))) for n in new):
                return new
        raise Stop("같은 이름의 파일이 너무 많습니다")

    def _same(self, f: F, other: str) -> bool:
        try:
            s = os.stat(vols.lp(other))
            if s.st_size != f.size:
                return False
            mine = vols.full(f.vol, f.rel)
            return quick_sig(mine, f.size) == quick_sig(other, f.size) and full_sig(mine, f.size) == full_sig(other, f.size)
        except OSError:
            return False

    def _mkdir(self, path: str, made: list[str]):
        todo = []
        while path and not os.path.isdir(vols.lp(path)):
            todo.append(path)
            path = os.path.dirname(path)
        for p in reversed(todo):
            os.mkdir(vols.lp(p))
            made.append(p)

    def _move(self, f: F, vid: str, goal: str, batch: int, made: list[str], skip_twin=True) -> str:
        """같은 드라이브 안에서 묶음째 옮긴다. 하나라도 안 되면 모두 제자리로 돌려놓고 까닭을 돌려준다."""
        why = self._fresh(f)
        if why:
            return why
        parts = self._set(f)
        folder = vols.full(vid, goal)
        self._mkdir(folder, made)
        names = self._names(folder, [r.rsplit("/", 1)[-1] for _, r, _ in parts], (lambda p: self._same(f, p)) if skip_twin else None)
        if names is None:
            return "똑같은 파일이 이미 있음"
        db = self.db
        with db.lock:
            ids = [db.c.execute("INSERT INTO moves (batch, vol, src, dst, size, main) VALUES (?,?,?,?,?,?)", (batch, vid, rel, f"{goal}/{n}", size, int(k == 0))).lastrowid
                   for k, ((_, rel, size), n) in enumerate(zip(parts, names))]
            db.c.commit()
        went = []
        try:
            for (_, rel, _), n in zip(parts, names):
                a, b = vols.full(vid, rel), os.path.join(folder, n)
                if os.path.lexists(vols.lp(b)):
                    raise FileExistsError(errno.EEXIST, "이미 있음", b)
                os.rename(vols.lp(a), vols.lp(b))
                went.append((a, b))
        except OSError as e:
            for a, b in reversed(went):
                os.rename(vols.lp(b), vols.lp(a))
            db.ids_run("DELETE FROM moves WHERE id IN ({ids})", ids)
            if not os.path.exists(vols.full(vid, "") or ""):
                raise Stop("드라이브가 빠졌습니다") from None
            return reason(e)
        db.ids_run("UPDATE moves SET state=1 WHERE id IN ({ids})", ids)
        self._where([(i, f"{goal}/{n}") for (i, _, _), n in zip(parts, names) if i], [(vid, rel, f"{goal}/{n}") for (i, rel, _), n in zip(parts, names) if not i])
        return ""

    def _where(self, files: list[tuple[int, str]], sides: list[tuple[str, str, str]]):
        """옮긴 뒤 기록의 자리를 고친다."""
        with self.db.lock:
            c = self.db.c
            for i, rel in files:
                c.execute("DELETE FROM files WHERE gone=1 AND id<>? AND rel=? AND vol=(SELECT vol FROM files WHERE id=?)", (i, rel, i))
                c.execute("UPDATE files SET rel=?, name=? WHERE id=?", (rel, rel.rsplit("/", 1)[-1], i))
            for vid, old, new in sides:
                c.execute("UPDATE OR REPLACE sidecars SET rel=? WHERE vol=? AND rel=?", (new, vid, old))
            c.commit()

    # ------------------------------------------------------------ 정렬
    def sort_run(self, job: Job):
        self.brain.now("base", "sort")
        s = self.brain.sort
        o = s["opts"]
        vid, base = o["base"]
        if not vols.by_id(vid):
            raise Stop("정리할 곳의 드라이브가 연결되어 있지 않습니다")
        items = [(f, goal) for f, goal, d in s["items"] if d["on"]]
        job.total = len(items)
        far = [(f, g) for f, g in items if o["copy"] or f.vol != vid]
        job.all_bytes = sum(f.bytes for f, _ in far)
        v = vols.volumes(True)
        room = next((x.free for x in v if x.id == vid), 0)
        if job.all_bytes > room - (200 << 20):
            raise Stop(f"정리할 곳에 자리가 모자랍니다. {size_text(job.all_bytes)}가 필요한데 {size_text(room)} 남아 있습니다")
        batch = self._batch("sort", f"{job.total:,}개 → {vols.show(vid, base)}")
        made: list[str] = []
        moved = copied = 0
        for f, goal in items:
            if job.stop:
                break
            job.now = f.name
            to = f"{base}/{safe_name(goal)}" if base else safe_name(goal)
            if o["copy"] or f.vol != vid:
                why = self._copy(job, f, vid, to, made)
                copied += not why
            else:
                why = self._move(f, vid, to, batch, made)
                moved += not why
            if why:
                job.skip(vols.show(f.vol, f.rel), why)
            job.done += 1
        self._close(batch, made)
        job.result = {"moved": moved, "copied": copied, "batch": batch if moved else 0, "base": vols.show(vid, base)}
        self.engine.want("scan") if copied else self.brain.touch()
        self.brain.now("base", "sort")

    def _batch(self, kind: str, title: str) -> int:
        return self.db.run("INSERT INTO batches (kind, title, at) VALUES (?,?,?)", (kind, title, time.time()))

    def _close(self, batch: int, made: list[str]):
        rows = self.db.q("SELECT vol, src, dst FROM moves WHERE batch=? AND state=1", (batch,))
        if not rows:
            self.db.run("DELETE FROM batches WHERE id=?", (batch,))
            return
        d = os.path.join(vols.app_data_dir(), "기록")
        os.makedirs(d, exist_ok=True)
        path = os.path.join(d, f"{datetime.now():%Y%m%d_%H%M%S}_{batch}.csv")
        write_csv(path, ["원래 자리", "옮긴 자리"], [(vols.show(v, a), vols.show(v, b)) for v, a, b in rows])
        self.db.run("UPDATE batches SET csv=?, title=title WHERE id=?", ("\n".join([path, *made]), batch))

    def last_batch(self, kind: str) -> dict | None:
        r = self.db.one("SELECT b.id, b.title, b.at, SUM(m.main) FROM batches b JOIN moves m ON m.batch=b.id AND m.state=1 WHERE b.kind=? AND b.undone=0 GROUP BY b.id ORDER BY b.id DESC", (kind,))
        return {"id": r[0], "title": r[1], "at": r[2], "n": r[3]} if r else None

    def undo_run(self, job: Job, batch: int):
        """옮긴 것을 원래 자리로. 원래 자리에 다른 파일이 생겼으면 그대로 둔다."""
        db = self.db
        rows = db.q("SELECT id, vol, src, dst, main FROM moves WHERE batch=? AND state=1 ORDER BY id DESC", (batch,))
        job.total = sum(r[4] for r in rows)
        kind = (db.one("SELECT kind FROM batches WHERE id=?", (batch,)) or [""])[0]
        made: list[str] = []
        back = 0
        for i, vid, src, dst, one in rows:
            if job.stop:
                break
            job.done += one
            a, b = vols.full(vid, src), vols.full(vid, dst)
            if not a:
                raise Stop("드라이브가 연결되어 있지 않습니다")
            name = vols.show(vid, dst)
            if not os.path.lexists(vols.lp(b)):
                job.skip(name, "옮긴 자리에 파일이 없음")
                continue
            if os.path.lexists(vols.lp(a)):
                job.skip(name, "원래 자리에 다른 파일이 있음")
                continue
            try:
                self._mkdir(os.path.dirname(a), made)
                os.rename(vols.lp(b), vols.lp(a))
            except OSError as e:
                job.skip(name, reason(e))
                continue
            back += one
            db.run("UPDATE moves SET state=2 WHERE id=?", (i,))
            r = db.one("SELECT id FROM files WHERE vol=? AND rel=?", (vid, src if kind == "gather" else dst))
            if r and kind == "gather":
                db.run("UPDATE files SET gone=0 WHERE id=?", (r[0],))
            else:
                self._where([(r[0], src)] if r else [], [(vid, dst, src)])
        if not db.one("SELECT 1 FROM moves WHERE batch=? AND state=1", (batch,)):
            db.run("UPDATE batches SET undone=1 WHERE id=?", (batch,))
            for p in reversed(((db.one("SELECT csv FROM batches WHERE id=?", (batch,)) or [""])[0] or "").split("\n")[1:]):
                try:
                    os.rmdir(vols.lp(p))                     # 우리가 만든 폴더가 비었을 때만 없어진다
                except OSError:
                    pass
        job.result = {"back": back}
        self.brain.touch()
        self.brain.now("base", "sort", "exact")

    # ------------------------------------------------------------ 확인하며 복사
    def _copy(self, job: Job, f: F, vid: str, goal: str, made: list[str]) -> str:
        """묶음째 복사하고, 디스크에서 다시 읽어 원본과 견준다. 원본은 그대로 둔다."""
        why = self._fresh(f)
        start = job.bytes
        if why:
            job.bytes = start + f.bytes
            return why
        parts = self._set(f)
        folder = vols.full(vid, goal)
        if not folder:
            raise Stop("드라이브가 연결되어 있지 않습니다")
        self._mkdir(folder, made)
        names = self._names(folder, [r.rsplit("/", 1)[-1] for _, r, _ in parts], lambda p: self._same(f, p))
        if names is None:
            left = [(p, n) for p, n in zip(parts[1:], [r.rsplit("/", 1)[-1] for _, r, _ in parts[1:]]) if not os.path.lexists(vols.lp(os.path.join(folder, n)))]
            if not left:
                job.bytes = start + f.bytes
                return "똑같은 파일이 이미 있음"
            parts, names = [p for p, _ in left], [n for _, n in left]
        out = []
        for (i, rel, size), n in zip(parts, names):
            sig = copy_checked(vols.full(f.vol, rel), os.path.join(folder, n), size, lambda b: self._tick(job, b), lambda: job.stop)
            if sig is None:
                return "그만둠"
            out.append((i, rel, f"{goal}/{n}", size, sig))
        self.copied = out
        job.bytes = start + f.bytes
        return ""

    @staticmethod
    def _tick(job: Job, n: int):
        job.bytes += n

    # ------------------------------------------------------------ 보관: 비교와 복사
    def compare_run(self, job: Job):
        db = self.db
        spot = self.brain.backup_spot()
        v = vols.by_id(spot[0]) if spot else None
        if not v:
            raise Stop("백업 드라이브가 연결되어 있지 않습니다")
        job.note = "백업한 곳을 훑고 있습니다"
        found, side, failed = walk(v.id, v.root, spot[1], lambda: job.stop, lambda n: setattr(job, "done", n))
        if job.stop:
            return
        if spot[1] in failed:
            raise Stop("백업한 곳을 열 수 없습니다")
        known = {r[0]: r for r in db.q("SELECT rel, size, mtime, qsig FROM backup WHERE vol=?", (v.id,))}
        rows = []
        for rel, _, size, mtime, _ in found:
            k = known.get(rel)
            rows.append((v.id, rel, rel.rsplit("/", 1)[-1], size, mtime, k[3] if k and k[1] == size and abs(k[2] - mtime) <= 2 else None, 0))
        with db.lock:
            db.c.execute("DELETE FROM backup")
            db.c.executemany("INSERT OR REPLACE INTO backup VALUES (?,?,?,?,?,?,?)", rows)
            db.c.commit()
        # 이름과 고친 때가 다른데 크기가 같은 것만 내용을 읽어 본다
        by = defaultdict(list)
        for r in rows:
            by[r[3]].append(r)
        src = db.get("backup_from")
        need_f, need_b = [], {}
        for f in self.brain.files:
            if (src and f.root != src) or self.brain.under(f, spot):
                continue
            for x in (f, *f.subs):
                c = by.get(x.size)
                if c and not any(r[2].lower() == x.name.lower() and (abs(r[4] - x.mtime) <= 2 or abs(r[4] - x.mtime) % 3600 <= 2 and abs(r[4] - x.mtime) <= 14 * 3600) for r in c):
                    need_f.append(x)
                    need_b.update((r[1], r) for r in c if r[5] is None)
        have = dict(db.q("SELECT id, qsig FROM files WHERE qsig IS NOT NULL"))
        need_f = [x for x in need_f if x.id not in have and not x.cloud]
        job.note, job.done, job.total = "크기가 같은 파일의 내용을 비교하고 있습니다", 0, len(need_f) + len(need_b)
        a, b = [], []
        for x in need_f:
            if job.stop:
                break
            a.append((quiet_sig(vols.full(x.vol, x.rel), x.size), x.id))
            job.done += 1
        for rel, r in need_b.items():
            if job.stop:
                break
            b.append((quiet_sig(vols.full(v.id, rel), r[3]), v.id, rel))
            job.done += 1
        db.many("UPDATE files SET qsig=? WHERE id=?", [x for x in a if x[0]])
        db.many("UPDATE backup SET qsig=? WHERE vol=? AND rel=?", [x for x in b if x[0]])
        if job.stop:
            return
        db.set("backup_at", time.time())
        self.brain.now("base", "keep")
        self.brain.touch("exact")
        job.result = {"missing": len(self.brain.missing)}

    def goal_of(self, f: F) -> str:
        """백업 드라이브의 어느 폴더에 넣을지: 본래 폴더 모양 그대로"""
        spot = self.brain.backup_spot()
        r = next((r for r in self.brain.roots if r["id"] == f.root), None)
        d = f.dir
        if r and r["rel"]:
            d = r["rel"].rsplit("/", 1)[-1] + f.dir[len(r["rel"]):]
        return "/".join(x for x in (spot[1], d) if x) or "백업"

    def keep_run(self, job: Job):
        spot = self.brain.backup_spot()
        todo = list(self.brain.missing)
        job.total, job.all_bytes = len(todo), sum(f.bytes for f in todo)
        v = next((x for x in vols.volumes(True) if x.id == spot[0]), None)
        if not v:
            raise Stop("백업 드라이브가 연결되어 있지 않습니다")
        if job.all_bytes > v.free - (200 << 20):
            raise Stop(f"백업 드라이브에 자리가 모자랍니다. {size_text(job.all_bytes)}가 필요한데 {size_text(v.free)} 남아 있습니다")
        made: list[str] = []
        n = 0
        for f in todo:
            if job.stop:
                break
            job.now = f.name
            why = self._copy(job, f, spot[0], self.goal_of(f), made)
            if why and why != "똑같은 파일이 이미 있음":
                if why != "그만둠":
                    job.skip(vols.show(f.vol, f.rel), why)
            else:
                n += not why
                for i, _, rel, size, _ in ([] if why else self.copied):
                    if i:
                        p = vols.full(spot[0], rel)
                        self.db.run("INSERT OR REPLACE INTO backup VALUES (?,?,?,?,?,?,0)", (spot[0], rel, rel.rsplit("/", 1)[-1], size, int(os.stat(vols.lp(p)).st_mtime), quick_sig(p, size)))
                        self.db.run("UPDATE files SET qsig=COALESCE(qsig,(SELECT qsig FROM backup WHERE vol=? AND rel=?)) WHERE id=?", (spot[0], rel, i))
            job.done += 1
        self.brain.now("keep")
        job.result = {"copied": n, "left": len(self.brain.missing)}

    def copyout_run(self, job: Job, fs: list[F], vid: str, goal: str):
        job.total, job.all_bytes = len(fs), sum(f.bytes for f in fs)
        v = next((x for x in vols.volumes(True) if x.id == vid), None)
        if not v or job.all_bytes > v.free - (100 << 20):
            raise Stop("고른 드라이브에 자리가 모자랍니다" if v else "드라이브가 연결되어 있지 않습니다")
        n = 0
        for f in fs:
            if job.stop:
                break
            job.now = f.name
            why = self._copy(job, f, vid, goal, [])
            if why:
                job.skip(vols.show(f.vol, f.rel), why)
            n += not why
            job.done += 1
        job.result = {"copied": n, "path": vols.show(vid, goal), "vol": vid, "rel": goal}
        self.engine.want("scan")

    # ------------------------------------------------------------ 제거: 모으기와 탐색기
    def marked(self) -> tuple[list[F], list[F]]:
        """(지울 것으로 표시했고 지금도 있는 것, 남길 쪽이 보이지 않아 뺀 것)"""
        b = self.brain
        fs = [f for f in b.files if b.state(f.id) == "del"]
        ids = {f.id for f in fs}
        risky = set()
        for g in (*b.exact, *b.near):                        # 남길 파일이 정말 있는지 디스크에서 확인한다
            keep = [f for f in g if f.id not in ids]
            if keep and any(f.id in ids for f in g) and not any(self._seen(f) for f in keep):
                risky |= {f.id for f in g if f.id in ids}
        return [f for f in fs if f.id not in risky and self._seen(f)], [f for f in fs if f.id in risky]

    @staticmethod
    def _seen(f: F) -> bool:
        p = vols.full(f.vol, f.rel)
        try:
            return bool(p) and os.stat(vols.lp(p)).st_size == f.size
        except OSError:
            return False

    def gather_run(self, job: Job):
        """지울 것을 드라이브마다 한 폴더로 모은다. 옮기기만 하고, 되돌릴 수 있다."""
        todo, risky = self.marked()
        for f in risky:
            job.skip(vols.show(f.vol, f.rel), "남길 파일이 보이지 않아 그대로 둠")
        job.total = len(todo)
        if not todo:
            return
        batch = self._batch("gather", f"지울 것 {job.total:,}개 모으기")
        made: list[str] = []
        spots: dict = {}
        n = 0
        for f in todo:
            if job.stop:
                break
            job.now = f.name
            v = vols.by_id(f.vol)
            if not v:
                raise Stop("드라이브가 연결되어 있지 않습니다")
            r = next((r for r in self.brain.roots if r["id"] == f.root), None)
            goal = f"{r['rel']}/{GATHER_DIR}" if v.system and r and r["rel"] else GATHER_DIR
            why = self._move(f, f.vol, goal, batch, made, skip_twin=False)
            if why:
                job.skip(vols.show(f.vol, f.rel), why)
            else:
                n += 1
                spots[f.vol, goal] = spots.get((f.vol, goal), 0) + 1
                self.db.ids_run("UPDATE files SET gone=1 WHERE id IN ({ids})", [f.id, *[s.id for s in f.subs]])
                for (i, src) in [(f.id, f.rel), *[(s.id, s.rel) for s in f.subs]]:      # 되돌릴 때 알아보도록 기록은 원래 자리로 둔다
                    self.db.run("UPDATE files SET rel=?, name=? WHERE id=?", (src, src.rsplit("/", 1)[-1], i))
            job.done += 1
        self._close(batch, made)
        job.result = {"n": n, "batch": batch if n else 0, "spots": [{"vol": v, "rel": g, "path": vols.show(v, g), "n": c, "bin": vols.by_id(v).kind not in vols.SKIP_BIN} for (v, g), c in spots.items()]}
        self.brain.touch()
        self.brain.now("base", "exact", "near")

    def open_folders(self) -> dict:
        """탐색기에서 열 폴더 목록"""
        todo, risky = self.marked()
        g: dict = {}
        for f in todo:
            x = g.setdefault((f.vol, f.dir), {"vol": f.vol, "rel": f.dir, "path": vols.show(f.vol, f.dir), "n": 0, "size": 0, "ids": []})
            x["n"] += 1
            x["size"] += f.bytes
            x["ids"].append(f.id)
        return {"folders": sorted(g.values(), key=lambda d: -d["n"]), "risky": len(risky), "n": len(todo)}

    def reveal(self, ids: list[int], whole: bool = False) -> int:
        """파일을 탐색기에서 고른 상태로. whole 이면 딸린 파일(짝 영상 등)까지"""
        paths = []
        for i in ids:
            f = self.brain.by.get(i)
            if f:
                rels = [r for _, r, _ in self._set(f)] if whole else [f.rel]
                paths += [p for p in (vols.full(f.vol, r) for r in rels) if p]
        n = 0
        by = defaultdict(list)
        for p in paths:
            by[os.path.dirname(p)].append(p)
        for v in list(by.values())[:12]:
            n += shell.select(v)
        return n


# ---------------------------------------------------------------- 도구
def copy_checked(src: str, dst: str, size: int, tick=lambda n: None, stop=lambda: False) -> bytes | None:
    """복사하면서 원본의 값을 재고, 디스크에서 다시 읽은 값과 견준다. 다르면 넣지 않는다. 그만두면 None."""
    tmp = dst + PART
    if os.path.lexists(vols.lp(tmp)):
        os.remove(vols.lp(tmp))                              # 지난번에 복사하다 만 우리 조각
    a, b = hashlib.blake2b(digest_size=20), hashlib.blake2b(digest_size=20)
    ok = False
    try:
        n = 0
        with open(vols.lp(src), "rb", buffering=0) as f, open(vols.lp(tmp), "xb", buffering=0) as g:
            while buf := f.read(4 << 20):
                if stop():
                    return None
                a.update(buf)
                view = memoryview(buf)
                while view:
                    view = view[g.write(view):]
                n += len(buf)
                tick(len(buf) // 2)
            os.fsync(g.fileno())
        if n != size:
            raise Stop("읽는 동안 파일이 바뀌었습니다: " + os.path.basename(src))

        def sink(m):
            b.update(m)
            tick(len(m) - len(m) // 2)

        shell.read_back(tmp, size, sink)
        if a.digest() != b.digest():
            raise Stop("복사한 내용이 원본과 다릅니다. 드라이브나 케이블을 확인해 주세요: " + os.path.basename(src))
        shell.copy_times(src, tmp)
        if os.path.lexists(vols.lp(dst)):
            raise FileExistsError(errno.EEXIST, "이미 있음", dst)
        os.rename(vols.lp(tmp), vols.lp(dst))
        ok = True
        return a.digest()
    finally:
        if not ok:
            try:
                os.remove(vols.lp(tmp))
            except OSError:
                pass


def quiet_sig(path: str | None, size: int) -> bytes | None:
    try:
        return quick_sig(path, size) if path else None
    except OSError:
        return None


def reason(e: OSError) -> str:
    code = getattr(e, "winerror", None)
    if e.errno == errno.ENOSPC or code in (39, 112):
        return "드라이브에 자리가 없습니다"
    if code in (32, 33):
        return "다른 프로그램이 쓰고 있음"
    if e.errno in (errno.EACCES, errno.EPERM) or code == 5:
        return "바꿀 수 없게 잠긴 파일"
    if e.errno == errno.EROFS or code == 19:
        return "쓰기 금지된 드라이브"
    if e.errno == errno.ENAMETOOLONG or code in (123, 206):
        return "이름이나 경로가 너무 김"
    if code in (21, 55, 1167) or e.errno == errno.ENODEV:
        return "드라이브가 빠졌습니다"
    return f"옮기지 못함 ({code or e.errno})"


def size_text(n: float) -> str:
    for u in ("B", "KB", "MB", "GB", "TB"):
        if n < 1000 or u == "TB":
            return f"{n:.0f}{u}" if u in ("B", "KB", "MB") or n >= 100 else f"{n:.1f}{u}"
        n /= 1024
    return ""


def write_csv(path: str, head: list[str], rows) -> str:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(vols.lp(path), "w", newline="", encoding="utf-8-sig") as f:      # 엑셀에서 한글이 깨지지 않게
        w = csv.writer(f)
        w.writerow(head)
        w.writerows(rows)
    return path


