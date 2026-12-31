"""뒤에서 도는 일의 순서를 정한다: 훑기 → 똑같은 파일 → 얼굴·장면 → 큰 파일 대조. 파일을 옮기는 동안에는 모두 쉰다."""
from __future__ import annotations

import threading
import time
import traceback
from contextlib import contextmanager

from . import vols
from .analyze import Analyze
from .brain import Brain
from .db import DB
from .scan import Scan


class Engine:
    def __init__(self, db: DB, brain: Brain, note=lambda s: None):
        self.db, self.brain, self.note = db, brain, note
        self.cv = threading.Condition()
        self.hold = 0
        self.resting = True
        self.end = False
        self.paused = bool(db.get("paused", False))
        self.todo = {"scan", "small", "look", "big"}
        self.state = {"phase": "", "done": 0, "total": 0}
        self.look = {"done": 0, "total": 0, "eta": None}
        self.trouble = ""
        self.analyze = Analyze(db, self._looked, lambda: self._stop("look"))
        self.seen_vols: set[str] = set()
        self.last = 0.0

    def start(self):
        for t in (self._loop, self._think, self._watch):
            threading.Thread(target=t, daemon=True, name=t.__name__).start()

    # ------------------------------------------------------------ 다른 곳에서 부르는 것
    def want(self, *what: str):
        with self.cv:
            self.todo |= set(what or ("scan", "small", "look", "big"))
            self.cv.notify_all()

    def pause(self, on: bool):
        self.paused = on
        self.db.set("paused", on)
        with self.cv:
            self.cv.notify_all()

    @contextmanager
    def rest(self):
        """모두 쉬게 하고 파일을 다룬다."""
        with self.cv:
            self.hold += 1
            self.cv.notify_all()
            while not self.resting:
                self.cv.wait(0.5)
        try:
            yield
        finally:
            with self.cv:
                self.hold -= 1
                self.cv.notify_all()

    def close(self):
        self.end = True
        with self.cv:
            self.cv.notify_all()
        self.analyze.close()

    # ------------------------------------------------------------ 안쪽
    def _stop(self, what: str) -> bool:
        return self.end or self.hold > 0 or (what != "scan" and "scan" in self.todo) or (what == "look" and (self.paused or "small" in self.todo))

    def _say(self, phase: str, done: int, total: int):
        self.state = {"phase": phase, "done": done, "total": total}

    def _looked(self, _phase, done, total, eta):
        self.look = {"done": done, "total": total, "eta": eta}
        if time.time() - self.last > 8:
            self.last = time.time()
            self.brain.touch()

    def _watch(self):
        """드라이브를 꽂고 빼는 것을 본다."""
        while not self.end:
            now = {v.id for v in vols.volumes()}
            if self.seen_vols and now != self.seen_vols:
                self.brain.touch()
                if now - self.seen_vols:
                    self.want()
            self.seen_vols = now
            time.sleep(4)

    def _think(self):
        while not self.end:
            self.brain.wake.wait(1.0)
            self.brain.wake.clear()
            try:
                while not self.end and self.brain.step():
                    pass
            except Exception:
                self.note(traceback.format_exc())

    def _loop(self):
        fails = 0
        while not self.end:
            with self.cv:
                while not self.end and (self.hold or not (self.todo - ({"look"} if self.paused else set()))):
                    self.resting = True
                    self.brain.busy = False
                    self.state = {"phase": "", "done": 0, "total": 0}
                    self.cv.notify_all()
                    self.cv.wait(2)
                self.resting = False
            if self.end:
                return
            what = next(w for w in ("scan", "small", "look", "big") if w in self.todo and not (w == "look" and self.paused))
            with self.cv:
                self.todo.discard(what)
            self.brain.busy = what == "look"
            try:
                ok = getattr(self, "_do_" + what)()
                fails = 0
                self.trouble = ""
            except Exception as e:
                self.note(traceback.format_exc())
                fails += 1
                self.trouble = str(e) or type(e).__name__
                ok = fails > 3                               # 거듭 안 되면 다음에 켤 때 다시 한다
                time.sleep(min(20, 2 * fails))
            if not ok:
                self.todo.add(what)
                if not self.hold and "scan" not in self.todo:
                    time.sleep(0.5)
            self.brain.touch()

    def _do_scan(self) -> bool:
        s = Scan(self.db, self._say, lambda: self._stop("scan"))
        for vid, rel in self.db.q("SELECT vol, rel FROM roots ORDER BY at"):
            if vols.by_id(vid):
                s.root(vid, rel)
                self.brain.touch()
            if self._stop("scan"):
                return False
        self._drop_strays()
        self.want("small", "look", "big")
        return True

    def _drop_strays(self):
        """목록에서 뺀 폴더의 파일은 없는 것으로 친다. 다시 넣으면 분석한 것까지 되살아난다."""
        roots = self.db.q("SELECT vol, rel FROM roots")
        rows = self.db.q("SELECT id, vol, rel FROM files WHERE gone=0")
        out = [(i,) for i, vid, rel in rows if not any(vid == v and (not r or rel.startswith(r + "/")) for v, r in roots)]
        if out:
            self.db.many("UPDATE files SET gone=1 WHERE id=?", out)

    def _do_small(self) -> bool:
        return Scan(self.db, self._say, lambda: self._stop("small")).same(False)

    def _do_big(self) -> bool:
        return Scan(self.db, self._say, lambda: self._stop("big")).same(True)

    def _do_look(self) -> bool:
        done, total = self.analyze.left()
        self.look = {"done": done, "total": total, "eta": None}
        ok = self.analyze.run()
        done, total = self.analyze.left()
        self.look = {"done": done, "total": total, "eta": None}
        if ok:
            self.analyze.close()
        return ok
