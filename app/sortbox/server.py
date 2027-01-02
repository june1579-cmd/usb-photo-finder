"""화면(web/)과 이야기하는 서버. 이 PC 안에서만 열리고, 열쇠(token)를 아는 화면만 쓸 수 있다."""
from __future__ import annotations

import io
import json
import mimetypes
import os
import re
import secrets
import socket
import sys
import threading
import time
import traceback
from collections import Counter
from datetime import datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, unquote, urlsplit

from . import VERSION, brain as B, cats as C, meta, shell, vols
from .brain import Brain, F, camera, ymd
from .db import DB
from .engine import Engine
from .ops import Ops, size_text, write_csv
from .search import Search

WEB = os.path.join(os.path.dirname(os.path.abspath(__file__)), "web")
KINDS = [("exact", "똑같은 파일"), ("near", "크기만 다른 같은 사진"), ("burst", "연속 촬영"), ("dark", "흐리거나 어두운 사진"), ("big", "큰 동영상"), ("old", "오래된 캡처·문서")]
HOW = {"exif": "촬영 기록", "video": "촬영 기록", "sei": "영상 안의 기록", "name": "파일 이름", "mtime": "수정한 날짜", "user": "직접 정함"}
PLAYS = (".mp4", ".mov", ".m4v", ".webm")
SHOWS = (".jpg", ".jpeg", ".jpe", ".jfif", ".png", ".gif", ".webp", ".bmp", ".avif")


class Bad(Exception):
    pass


def ko_day(t: int) -> str:
    d = ymd(t)
    return f"{d.year}년 {d.month}월 {d.day}일"


def ko_time(t: int, sec=False) -> str:
    d = ymd(t)
    h = d.hour % 12 or 12
    return f"{'오전' if d.hour < 12 else '오후'} {h}시 {d.minute:02d}분" + (f" {d.second:02d}초" if sec else "")


def ko_len(s: float | None) -> str:
    if not s:
        return ""
    s = int(round(s))
    return f"{s // 3600}시간 {s % 3600 // 60}분" if s >= 3600 else f"{s // 60}분 {s % 60:02d}초" if s >= 60 else f"{s}초"


def nice_event(t: str) -> str:
    """'2026-08-14~08-16 송정동' 을 '8월 14일~16일 송정동' 으로"""
    m = re.match(r"(\d{4})-(\d\d)-(\d\d)(?:~(\d{4}-)?(\d\d)-(\d\d))?", t)
    a = f"{int(m[2])}월 {int(m[3])}일"
    if m[5]:
        a += f"~{int(m[6])}일" if m[5] == m[2] else f"~{int(m[5])}월 {int(m[6])}일"
    return a + t[m.end():]


def short_place(p: str | None) -> str:
    return p.split()[-1] if p else ""


class App:
    def __init__(self):
        self.db = DB()
        self.db.take_over()
        self.brain = Brain(self.db)
        self.log_path = os.path.join(vols.app_data_dir(), "log.txt")
        self.engine = Engine(self.db, self.brain, self.note)
        self.ops = Ops(self.db, self.brain, self.engine)
        self.search = Search(self.db, self.brain)
        self.token = os.environ.get("SORTBOX_TOKEN") or secrets.token_urlsafe(24)
        self.pics = threading.Semaphore(2)
        self._sum: tuple = ()
        self.ping = time.time()
        self.engine.start()

    def note(self, text: str):
        try:
            if os.path.exists(self.log_path) and os.path.getsize(self.log_path) > 2_000_000:
                os.replace(self.log_path, self.log_path + ".old")
            with open(self.log_path, "a", encoding="utf-8") as f:
                f.write(f"[{datetime.now():%Y-%m-%d %H:%M:%S}] {text.rstrip()}\n")
        except OSError:
            pass

    # ------------------------------------------------------------ 늘 보이는 것
    def cut_sum(self) -> dict:
        """지울 후보의 수와 크기. 여러 종류에 걸친 파일은 한 번만 센다."""
        b = self.brain
        key = tuple(b.rev[p] for p in ("base", "exact", "near", "cats"))
        if not self._sum or self._sum[0] != key:
            c = b.candidates()
            kinds, every = {}, {}
            for k, v in c.items():
                fs = [f for g in v for f in g[1:]] if k in ("exact", "near", "burst") else v
                kinds[k] = (len(fs), sum(f.bytes for f in fs))
                every.update((f.id, f) for f in fs)
            self._sum = (key, kinds, every, sum(f.bytes for f in every.values()))
        _, kinds, every, size = self._sum
        return {"kinds": kinds, "every": every, "n": len(every), "size": size}

    def marked(self) -> dict:
        b = self.brain
        fs = [b.by[i] for i in {*b._auto, *b.marks} if i in b.by and b.state(i) == "del"]
        skip = {v.id for v in vols.volumes() if v.kind in vols.SKIP_BIN}
        return {"n": len(fs), "size": sum(f.bytes for f in fs), "nobin": sum(f.vol in skip for f in fs)}

    def get_state(self, q):
        self.ping = time.time()
        b, e = self.brain, self.engine
        s = self.cut_sum()
        miss = b.missing
        job = self.ops.job.dict() if self.ops.job else None
        return {"version": VERSION, "roots": b.roots if b.rev["base"] else [{"id": r[0]} for r in self.db.q("SELECT id FROM roots")], "ready": b.rev["base"] > 0,
                "scan": {**e.state, "phase": e.state["phase"] or ("walk" if "scan" in e.todo else "")}, "look": {**e.look, "paused": e.paused}, "trouble": e.trouble, "rev": b.rev, "job": job, "marks": self.marked(),
                "tabs": {"all": len(b.files), "sort": b.sort.get("out", 0), "keep": {"n": len(miss), "size": sum(f.bytes for f in miss), "ready": bool(b.kept.get("ready")), "on": bool(b.backup_spot())},
                         "cut": {"n": s["n"], "size": s["size"]}},
                "theme": self.db.get("theme", "sea"), "search": {k: self.search.state[k] for k in ("n", "run", "done", "total")}, "cutbox": bool(shell.cutbox())}

    def get_chart(self, q):
        """달마다 [모두, 주황] — 탭에 따라 주황의 뜻이 다르다"""
        b, tab = self.brain, q.get("tab", "all")
        some = {"sort": lambda: {f.id for f, _, _ in b.sort["items"]} | {f.id for f in b.sort["doubt"]}, "keep": lambda: {f.id for f in b.missing},
                "cut": lambda: set(self.cut_sum()["every"])}.get(tab, set)()
        n: Counter = Counter()
        m: Counter = Counter()
        for f in b.files:
            d = ymd(f.taken)
            k = d.year * 12 + d.month - 1
            n[k] += 1
            m[k] += f.id in some
        if not n:
            return {"from": 0, "bars": []}
        a, z = min(n), max(n)
        a = max(a, z - 12 * 25)
        return {"from": a, "bars": [[n[k], m[k]] for k in range(a, z + 1)]}

    # ------------------------------------------------------------ 분류
    def get_home(self, q):
        b, kind = self.brain, q.get("kind", "all")
        fs = [f for f in b.files if kind == "all" or (f.k == 1) == (kind == "video")]
        ok = {f.id for f in fs}
        people = [(p, len(p["files"] & ok)) for p in b.people]
        people = [x for x in people if x[1] or x[0]["id"]]
        cats = []
        for name in b.cat_names:
            ids = b.cat_of.get(name, set()) & ok
            if ids:
                best = max(ids, key=lambda i: (min(b.by[i].light or 0, 60) + min(b.by[i].focus or 0, 60), b.by[i].src != "shot" or name == C.SHOT, not b.by[i].k, b.by[i].taken))
                cats.append({"name": name, "n": len(ids), "cover": best})
        cats.sort(key=lambda c: -c["n"])
        pl = Counter(f.place for f in fs if f.place)
        dev = Counter(camera(f) for f in fs if f.src == "camera" and (f.make or f.model))
        cnt = Counter(2 if f.npeople >= 2 else f.npeople for f in fs if f.done and not f.k)
        src = Counter(f.src for f in fs)
        return {"people": [{"key": p["key"], "name": p["name"], "face": p["face"], "n": n} for p, n in people[:400]], "peopleN": len(people), "cats": cats, "counts": [cnt[0], cnt[1], cnt[2]],
                "places": [{"name": n, "n": c} for n, c in pl.most_common(300)], "noplace": sum(1 for f in fs if not f.place), "src": [[k, src[k]] for k in ("camera", "got", "shot", "saved")],
                "cams": dev.most_common(12), "err": sum(1 for f in fs if f.err), "cloud": self.db.one("SELECT COUNT(*) FROM files WHERE gone=0 AND cloud=1")[0]}

    def get_list(self, q):
        b, view = self.brain, q.get("view", "all")
        title, sub, fs = b.pick(view, q.get("q", ""))
        kind = q.get("kind", "all")
        fs = [f for f in fs if kind == "all" or (f.k == 1) == (kind == "video")]
        heads = []
        if view == "all":
            pos = {f.id: i for i, f in enumerate(reversed(fs))}
            for t, ids in reversed(b.events()):
                at = [pos[i] for i in ids if i in pos]
                if at:
                    heads.append([min(at), nice_event(t), len(at), t[:4]])
            heads.sort()
        else:
            last = None
            for i, f in enumerate(reversed(fs)):
                m = B.month_of(f.taken)
                if m != last:
                    heads.append([i, f"{m[:4]}년 {int(m[5:])}월", 0])
                    last = m
            for i, h in enumerate(heads):
                h[2] = (heads[i + 1][0] if i + 1 < len(heads) else len(fs)) - h[0]
        fs = fs[::-1]
        return {"title": title, "sub": sub, "n": len(fs), "size": sum(f.bytes for f in fs), "ids": [f.id for f in fs], "d": [int(f.dur or 1) if f.k else 0 for f in fs],
                "m": [1 if b.state(f.id) == "del" else 0 for f in fs], "t": [f.taken for f in fs], "heads": heads}

    def get_info(self, q):
        b = self.brain
        f = b.by.get(int(q["id"]))
        if not f:
            raise Bad("사진이 보이지 않습니다")
        names = {p["key"]: p["name"] for p in b.people}
        faces = [{"id": i, "key": b.face_who.get(i, ""), "name": names.get(b.face_who.get(i, ""), "")} for (i,) in self.db.q("SELECT id FROM faces WHERE file_id=? ORDER BY px DESC LIMIT 12", (f.id,))]
        ext = os.path.splitext(f.name)[1].lower()
        kind = q.get("kind")
        g = next((g for g in b.groups(kind) if any(x.id == f.id for x in g)), None) if kind in B.PAIRED else None
        return {**self.card(f), "paired": bool(g), "keep": bool(g) and f.id in b.chosen(kind, g), "date": f"{ko_day(f.taken)} {ko_time(f.taken)}", "how": HOW.get(f.tsrc, ""), "doubt": f.doubt, "t": f.taken, "camera": camera(f), "place": f.place or "",
                "path": vols.show(f.vol, f.rel), "faces": faces, "cats": [c for c in b.cat_names if f.id in b.cat_of.get(c, ())], "video": bool(f.k), "play": ext in PLAYS, "len": ko_len(f.dur),
                "with": [s.name for s in f.subs], "err": f.err or "", "w": f.w, "h": f.h, "done": f.done}

    def card(self, f: F) -> dict:
        return {"id": f.id, "name": f.name, "dim": f"{f.w}×{f.h}" if f.w and f.h else "", "size": size_text(f.bytes), "bytes": f.bytes, "dir": f.dir.replace("/", "\\") or vols.show(f.vol, ""),
                "drive": vols.show(f.vol, "")[:2], "video": bool(f.k), "del": self.brain.state(f.id) == "del", "note": self.bundle(f), "bin": bool((v := vols.by_id(f.vol)) and v.kind not in vols.SKIP_BIN)}

    @staticmethod
    def bundle(f: F) -> str:
        if any(s.k for s in f.subs) and not f.k:
            return "라이브 포토 · 짝 영상도 함께"
        if any(s.kind == "raw" for s in f.subs):
            return "RAW 파일도 함께"
        if f.subs:
            return "고친 사진도 함께"
        return f"영상 {ko_len(f.dur)}" if f.k and f.dur else ""

    # ------------------------------------------------------------ 정렬
    def get_sort(self, q):
        b = self.brain
        s = b.sort
        o = s.get("opts") or b.sort_opts()
        on = [(f, g) for f, g, d in s["items"] if d["on"]]
        base = o.get("base")
        v = vols.by_id(base[0]) if base else None
        pick = q.get("dir")
        rows = [(f, g, d) for f, g, d in s["items"] if (d["on"] if pick is None else f"{d['vol']}:{d['dir']}" == pick)]
        far = [f for f, _ in on if o["copy"] or (base and f.vol != base[0])]
        a = int(q.get("from", 0))
        last = self.ops.last_batch("sort")
        return {"by": o["by"], "copy": o["copy"], "base": vols.show(*base) if base else "", "baseOn": bool(v), "out": s["out"], "move": len(on), "goals": len({g for _, g in on}), "far": len(far),
                "farLetters": sorted({vols.show(f.vol, "")[:2] for f in far}), "doubt": len(s["doubt"]), "months": s["months"], "last": last,
                "dirs": [{"key": f"{d['vol']}:{d['dir']}", "path": vols.show(d["vol"], d["dir"]), "n": d["n"], "named": d["named"], "on": d["on"]} for d in s["dirs"]],
                "total": len(rows), "rows": [{"id": f.id, "name": f.name, "note": self.bundle(f), "from": vols.show(f.vol, f.dir), "goal": g, "how": HOW.get(f.tsrc, "")} for f, g, _ in rows[a:a + 100]]}

    def get_doubt(self, q):
        b = self.brain
        fs = b.sort["doubt"]
        a = int(q.get("from", 0))
        g = b.guesses(fs[a:a + 100])
        why = {1: "촬영 기록이 없습니다", 2: "카메라 시계가 처음 상태였던 것 같습니다"}
        return {"total": len(fs), "rows": [{"id": f.id, "name": f.name, "from": vols.show(f.vol, f.dir), "why": why.get(f.doubt, ""), "t": g[f.id][0], "guess": ko_day(g[f.id][0]), "by": g[f.id][1]} for f in fs[a:a + 100]]}

    def post_when(self, a):
        """찍은 날짜를 정한다. 파일은 바꾸지 않고 이 프로그램의 기록에만 적는다."""
        b = self.brain
        if a.get("accept"):
            fs = b.sort["doubt"] if a["accept"] == "all" else [b.by[i] for i in a["ids"] if i in b.by]
            rows = [(t, i) for i, (t, _) in b.guesses(fs).items()]
        else:
            t = a.get("t")
            if t is not None and not meta.sane(int(t)):
                raise Bad("날짜를 다시 확인해 주세요")
            rows = [(t, i) for i in a["ids"]]
        self.db.many("UPDATE files SET utaken=? WHERE id=?", rows)
        b.now("base", "sort")
        b.touch()
        return {"n": len(rows)}

    def post_sort(self, a):
        o = {k: v for k, v in self.db.get("sort", {}).items()}
        if "by" in a:
            o["by"] = a["by"] if a["by"] in ("month", "event", "person") else "month"
        if "copy" in a:
            o["copy"] = bool(a["copy"])
        if a.get("base"):
            p = shell.host.ask("folder", title="사진을 정리해 넣을 폴더를 골라 주세요") if a["base"] == "pick" else a["base"]
            if p:
                at = vols.locate(p)
                if not at:
                    raise Bad("그 폴더는 쓸 수 없습니다")
                o["base"] = [at[0].id, at[1]]
        for key, on in (a.get("dirs") or {}).items():
            vid, _, d = key.partition(":")
            for name, want in (("on", on), ("off", not on)):
                s = [x for x in o.get(name, []) if x != [vid, d]]
                o[name] = s + [[vid, d]] if want else s
        self.db.set("sort", o)
        self.brain.now("sort")
        return self.get_sort({})

    def post_sort_run(self, a):
        return self._go("sort", "사진을 정리하고 있습니다", self.ops.sort_run)

    def post_undo(self, a):
        last = self.ops.last_batch(a.get("kind", "sort"))
        if not last:
            raise Bad("되돌릴 것이 없습니다")
        return self._go("undo", "원래 자리로 되돌리고 있습니다", self.ops.undo_run, last["id"])

    def _go(self, kind, title, fn, *args):
        if not self.ops.start(kind, title, fn, *args):
            raise Bad("하고 있는 일이 끝난 뒤에 다시 눌러 주세요")
        return {"ok": True}

    def post_job(self, a):
        j = self.ops.job
        if j and a.get("stop"):
            j.stop = True
        elif j and j.state != "run":
            self.ops.job = None
        return {"ok": True}

    # ------------------------------------------------------------ 보관
    def get_keep(self, q):
        b = self.brain
        spot, src = b.backup_spot(), self.db.get("backup_from")
        v = vols.by_id(spot[0]) if spot else None
        g: dict = {}
        for f in b.missing:
            r = next((r for r in b.roots if r["id"] == f.root), None)
            name = f.dir[len(r["rel"]):].strip("/") if r and r["rel"] else f.dir
            x = g.setdefault((f.root, name), [0, 0, 0, vols.show(f.vol, "")[:2], r["title"] if r else ""])
            x[0] += 1
            x[1] += f.bytes
            x[2] |= 2 if f.k else 1
        rows = [{"name": (n or t).replace("/", "\\"), "drive": d, "n": c, "size": s, "kind": ("", "사진", "영상", "사진·영상")[k]} for (_, n), (c, s, k, d, t) in g.items()]
        use = q.get("use", "kind")
        there = [x for x in vols.volumes()]
        return {"from": src, "to": {"path": vols.show(*spot), "on": bool(v), "free": v.free if v else 0, "title": v.title if v else "", "stick": bool(v and v.kind == "stick")} if spot else None, "at": self.db.get("backup_at"),
                "ready": bool(b.kept.get("ready")), "all": b.kept.get("all", 0), "n": len(b.missing), "size": sum(f.bytes for f in b.missing), "rows": sorted(rows, key=lambda r: -r["size"]),
                "usage": b.usage(use, src), "big": self.cut_sum()["kinds"]["big"][0], "drives": [x.dict() for x in there if not any(r["vol"] == x.id and not r["rel"] for r in b.roots) and not x.system]}

    def post_keep(self, a):
        if "from" in a:
            self.db.set("backup_from", a["from"])
        if a.get("to"):
            p = shell.host.ask("folder", title="백업이 있는 폴더나 드라이브를 골라 주세요") if a["to"] == "pick" else a["to"]
            if p:
                at = vols.locate(p)
                if not at:
                    raise Bad("그 폴더는 쓸 수 없습니다")
                spot = [at[0].id, at[1]]
                for r in self.brain.roots:
                    if r["vol"] == spot[0] and (r["rel"] == spot[1] or r["rel"].startswith(spot[1] + "/") or not spot[1]):
                        raise Bad("정리하는 폴더와 같은 곳은 백업으로 쓸 수 없습니다")
                if spot != self.db.get("backup"):
                    self.db.set("backup", spot)
                    self.db.set("backup_at", None)
                    self.db.run("DELETE FROM backup")
        self.brain.now("keep", "exact")
        self.brain.touch("near", "sort")
        return self.get_keep({})

    def post_compare(self, a):
        if not self.brain.backup_spot():
            raise Bad("먼저 백업한 곳을 골라 주세요")
        return self._go("compare", "백업과 비교하고 있습니다", self.ops.compare_run)

    def post_keep_run(self, a):
        return self._go("keep", "백업 드라이브로 복사하고 있습니다", self.ops.keep_run)

    # ------------------------------------------------------------ 제거
    def get_cut(self, q):
        b, kind = self.brain, q.get("kind", "exact")
        s = self.cut_sum()
        a, n = int(q.get("from", 0)), int(q.get("n", 30))
        order = q.get("order", "size")
        full = b.groups(kind) if kind in B.PAIRED else b.singles(kind)
        out = {"kinds": [{"key": k, "name": t, "n": s["kinds"][k][0], "size": s["kinds"][k][1], "pre": k == "exact"} for k, t in KINDS], "kind": kind, "total": len(full), "from": a,
               "wait": "near" in b.dirty and not b.rev["near"], "years": self.db.get("old_years", 1), "last": self.ops.last_batch("gather")}
        if kind in B.PAIRED:
            out["groups"] = [self.group(kind, g) for g in full[a:a + n]]
        else:
            if kind == "big" and order != "size":
                full = sorted(full, key=(lambda f: -(f.dur or 0)) if order == "long" else (lambda f: f.taken))
            top = max((f.size for f in full), default=1)
            out["rows"] = [{**self.card(f), "date": ko_day(f.taken), "place": short_place(f.place), "len": ko_len(f.dur), "part": round(f.size / top * 100, 1), "tag": self.flaw(f) if kind == "dark" else "",
                            "score": round(min(f.focus or 0, f.light or 0)) if kind == "dark" else None} for f in full[a:a + n]]
        return out

    @staticmethod
    def flaw(f: F) -> str:
        return ("너무 밝음" if f.flat & 4 else "어두움") if (f.light or 0) < B.DARK else "내용이 거의 없음" if f.flat & 1 else "흐림"

    def group(self, kind: str, g: list[F]) -> dict:
        b = self.brain
        keep = b.chosen(kind, g)
        top = max((f.sharp or 0 for f in g), default=0) or 1
        items = []
        for f in g:
            c = self.card(f)
            c.update(keep=f.id in keep, best=f is g[0], pre=kind == "exact" and f.id in b._auto)
            if kind == "burst":
                p = round((f.sharp or 0) / top * 100)
                c.update(title=ko_time(f.taken, True), sharp=p, line="가장 선명합니다" if f is g[0] else "흔들렸습니다" if p < 35 else "")
            else:
                info = "화면 캡처" if f.src == "shot" else "촬영 정보 있음" if f.tsrc in ("exif", "video", "sei") and (f.make or f.model) else "촬영 정보 없음"
                if kind == "near" and f is not g[0] and f.src != "shot" and (f.w, f.h) == (g[0].w, g[0].h):
                    info = "다시 저장한 것"
                c["size"] = size_text(f.size)                 # 짝 영상까지 더한 크기를 보이면 같은 파일이 달라 보인다
                c["line"] = " · ".join(x for x in (c["dim"], c["size"], info) if x)
            items.append(c)
        f = g[0]
        far = len({x.vol for x in g}) > 1
        note = " · ".join(x for x in (short_place(f.place), f"{len(g)}장" if kind == "burst" else f"똑같은 파일 {len(g)}개" if kind == "exact" else f"같은 사진 {len(g)}개",
                                      "다른 드라이브에 있는 것은 백업일 수 있어 체크하지 않았습니다" if far and kind == "exact" else "") if x)
        return {"key": f.id, "title": ko_day(f.taken), "note": note, "items": items}

    def post_mark(self, a):
        """표시하기. 무엇을 보내는지에 따라 다르다.

        ids, on              고른 파일을 지울 것으로 표시하거나 푼다
        kind, every, on      묶음이 없는 종류를 모두 표시하거나 푼다
        kind, set            묶음에서 한 장씩 정한다: [[번호, 'keep' 남길 것 | 'del' 지울 것 | '' 아직 안 정함], …]
        kind, rest[, group]  남길 것 이외 모두 지울 것으로 표시한다. 남길 것이 없는 묶음은 그대로 둔다
              [, mine, dry]  mine 이면 사람이 남길 것을 직접 고른 묶음만, dry 면 세어 보기만 한다
        kind, clear[, group] 'del' 이면 지울 것 표시만 풀고, 'all' 이면 처음 상태로 되돌린다
        """
        b, kind = self.brain, a.get("kind", "")
        gs = b.groups(kind) if kind in B.PAIRED else []
        if a.get("group"):
            gs = [g for g in gs if g[0].id == a["group"]]
        todo: dict[int, str] = {}
        out: dict = {}
        if a.get("rest"):
            left = far = 0
            count = {"mine": [0, 0], "auto": [0, 0]}         # 직접 고른 묶음, 추천한 것만 골라져 있는 묶음: [묶음, 파일]
            for g in gs:
                keep = b.chosen(kind, g)
                more = [f for f in g if f.id not in keep and b.state(f.id) != "del"]
                if not keep:
                    left += 1
                    continue
                who = "mine" if any(f.id in b.picks[kind] for f in g) else "auto"
                if not more or (who == "auto" and a.get("mine")):
                    continue
                count[who][0] += 1
                count[who][1] += len(more)
                todo.update((f.id, "del") for f in more)
                if kind == "exact":                          # 남길 것과 다른 드라이브에 있는 것은 백업일 수 있어 알려 준다
                    at = {f.vol for f in g if f.id in keep}
                    far += sum(f.vol not in at for f in more)
            out = {"n": len(todo), "used": count["mine"][0] + count["auto"][0], "left": left, "far": far, **count}
            if a.get("dry"):
                return out
        elif a.get("clear"):
            todo = {f.id: "" for g in gs for f in g if a["clear"] == "all" or b.state(f.id) == "del"}
            out = {"n": len(todo)}
        elif "set" in a and kind in B.PAIRED:
            todo = {int(i): s for i, s in a["set"] if int(i) in b.by and s in ("keep", "del", "")}
        else:
            ids = [f.id for f in b.singles(kind)] if a.get("every") else [i for i in a.get("ids", []) if i in b.by]
            todo = dict.fromkeys(ids, "del" if a.get("on") else "")
        swapped = 0
        if kind in ("exact", "near") and "del" in todo.values():       # 같은 사진은 적어도 하나가 남아야 한다
            for g in gs:
                if any(todo.get(f.id) == "del" for f in g) and all(todo.get(f.id, b.state(f.id)) == "del" for f in g):
                    other = next((f for f in g if f.id not in todo), None)
                    if not other:
                        raise Bad("적어도 하나는 남겨야 합니다")
                    todo[other.id], swapped = "keep", other.id
        self._write(kind, todo, {g[0].id for g in gs}, a.get("clear") == "all")
        seen = [g for g in gs if any(f.id in todo for f in g)]
        if len(seen) <= 40:
            out["states"] = [x for g in seen for x in self.states(kind, g)] if seen else [[i, b.state(i)] for i in todo]
        return {"marks": self.marked(), "swapped": swapped, **out}

    def states(self, kind: str, g: list[F]) -> list:
        keep = self.brain.chosen(kind, g)
        return [[f.id, "keep" if f.id in keep else self.brain.state(f.id)] for f in g]

    def _write(self, kind: str, todo: dict[int, str], first: set[int], fresh: bool):
        """정한 것을 적는다. first 는 프로그램이 미리 남길 것으로 골라 둔 것, fresh 는 사람이 정한 것을 모두 잊는다는 뜻"""
        b, now = self.brain, time.time()
        marks, picks, none, dele = [], [], [], []
        for i, s in todo.items():
            was, auto = b.state(i), i in b._auto
            m = None if fresh and kind == "exact" else "del" if s == "del" and not auto else "off" if s != "del" and auto else None      # 미리 한 표시를 되살리는 것은 똑같은 파일에서만
            b.marks.pop(i, None) if m is None else b.marks.__setitem__(i, m)
            if m:
                marks.append((i, m, now))
            if s == "del":                                   # 지울 것이 되면 어느 종류에서든 남길 것이 아니다
                dele.append(i)
                for p in b.picks.values():
                    p.pop(i, None)
            if fresh or (s == "" and was != "del" and i not in first):
                none.append(i)
                b.picks[kind].pop(i, None) if kind in b.picks else None
            elif s == "keep" or (i in first and (s == "del" or was != "del")):        # 미리 골라 둔 것을 사람이 풀면 풀린 채로 있어야 한다
                b.picks[kind][i] = int(s == "keep")
                picks.append((kind, i, int(s == "keep"), now))
        self.db.ids_run("DELETE FROM marks WHERE file_id IN ({ids})", todo)
        self.db.many("INSERT OR REPLACE INTO marks VALUES (?,?,?)", marks)
        self.db.ids_run("DELETE FROM picks WHERE file_id IN ({ids})", dele)
        self.db.ids_run("DELETE FROM picks WHERE kind=? AND file_id IN ({ids})", none, (kind,))
        self.db.many("INSERT OR REPLACE INTO picks VALUES (?,?,?,?)", picks)

    def get_folders(self, q):
        r = self.ops.open_folders()
        for f in r["folders"]:
            f["size"] = size_text(f["size"])
            f["bin"] = bool((v := vols.by_id(f["vol"])) and v.kind not in vols.SKIP_BIN)
        return r

    def post_reveal(self, a):
        return {"n": self.ops.reveal(a["ids"], bool(a.get("whole")))}

    def post_spot(self, a):
        """모아 둔 폴더를 열고 안의 파일을 모두 고른 상태로"""
        p = vols.full(a["vol"], a["rel"])
        fs = [os.path.join(p, n) for n in sorted(os.listdir(vols.lp(p)))] if p and os.path.isdir(vols.lp(p)) else []
        return {"n": shell.select(fs)}

    def post_gather(self, a):
        return self._go("gather", "지울 것을 한 폴더로 모으고 있습니다", self.ops.gather_run)

    def post_csv(self, a):
        """목록을 바탕 화면에 엑셀에서 열리는 파일로"""
        b = self.brain
        day = f"{datetime.now():%Y-%m-%d}"
        if a["what"] == "keep":
            name, head = f"백업에 없는 파일 {day}", ["파일", "폴더", "종류", "크기(MB)", "찍은 날"]
            rows = [(f.name, vols.show(f.vol, f.dir), "영상" if f.k else "사진", round(f.bytes / 1048576, 2), ymd(f.taken).strftime("%Y-%m-%d %H:%M")) for f in b.missing]
        else:
            name, head = f"지울 것 {day}", ["파일", "폴더", "까닭", "크기(MB)", "찍은 날", "남기는 파일"]
            why, keep, all_ = {}, {}, b.candidates()
            for k, t in KINDS:
                for g in all_[k]:
                    for f in (g if isinstance(g, list) else [g]):
                        why.setdefault(f.id, t)
                    if isinstance(g, list):
                        on = b.chosen(k, g)
                        left = [x for x in g if x.id in on] or [x for x in g if b.state(x.id) != "del"][:1]
                        for f in g:
                            keep.setdefault(f.id, " | ".join(vols.show(x.vol, x.rel) for x in left))
            rows = [(f.name, vols.show(f.vol, f.dir), why.get(f.id, "직접 표시"), round(f.bytes / 1048576, 2), ymd(f.taken).strftime("%Y-%m-%d %H:%M"), keep.get(f.id, "")) for f in b.files if b.state(f.id) == "del"]
        base = os.path.join(shell.desktop(), name)
        path = base + ".csv"
        n = 2
        while os.path.exists(path):
            path, n = f"{base} ({n}).csv", n + 1
        write_csv(path, head, rows)
        shell.select([path])
        return {"path": path, "n": len(rows)}

    # ------------------------------------------------------------ 인물과 분류 고치기
    def _faces_of(self, key: str) -> list[int]:
        p = next((p for p in self.brain.people if p["key"] == key), None)
        if not p:
            raise Bad("묶음이 바뀌었습니다. 다시 골라 주세요")
        return p["faces"]

    def post_person(self, a):
        db, b, do = self.db, self.brain, a["do"]
        if do == "name":
            name = a["name"].strip()[:40]
            if not name:
                raise Bad("이름을 적어 주세요")
            key = a.get("key", "")
            old = int(key[1:]) if key.startswith("p") else 0
            to = db.person(name)
            if a.get("face"):                                # 사진 한 장의 얼굴에 이름 붙이기
                db.run("UPDATE faces SET person=?, sure=3 WHERE id=?", (to, a["face"]))
            elif old and old != to:                          # 이미 있는 이름이면 두 묶음을 합친다
                db.run("UPDATE faces SET person=? WHERE person=?", (to, old))
                db.run("DELETE FROM persons WHERE id=?", (old,))
            elif not old:
                db.ids_run("UPDATE faces SET person=?, sure=2 WHERE id IN ({ids})", self._faces_of(key), (to,))
        elif do == "not":                                    # 이 사람이 아닌 사진을 뺀다
            want = set(a["ids"])
            mine = set(self._faces_of(a["key"]))
            faces = [i for i, f in db.ids("SELECT id, file_id FROM faces WHERE file_id IN ({ids})", want) if i in mine]
            db.ids_run("UPDATE faces SET person=NULL, sure=0 WHERE id IN ({ids})", faces)
            if a["key"].startswith("p"):
                db.many("INSERT OR IGNORE INTO face_not VALUES (?,?)", [(i, int(a["key"][1:])) for i in faces])
        elif do == "hide":
            p = db.run("INSERT INTO persons (name, hidden, made) VALUES ('',1,?)", (time.time(),))
            db.ids_run("UPDATE faces SET person=?, sure=2 WHERE id IN ({ids})", self._faces_of(a["key"]), (p,))
        elif do == "forget":
            i = int(a["key"][1:])
            db.run("UPDATE faces SET person=NULL, sure=0 WHERE person=?", (i,))
            db.run("DELETE FROM persons WHERE id=?", (i,))
        b.now("people")
        b.touch("sort")
        key = next((p["key"] for p in b.people if do == "name" and p["name"] == a["name"].strip()[:40]), "")
        return {"key": key}

    def get_cats(self, q):
        return {"cats": [{"name": c["name"], "prompts": c.get("prompts", []), "examples": len(c.get("examples", [])), "n": len(self.brain.cat_of.get(c["name"], ()))} for c in self.brain.cats()], "loose": self.db.get("cat_loose", 0)}

    def post_cats(self, a):
        b, db = self.brain, self.db
        cats = [dict(c) for c in b.cats()]
        if a.get("fix"):                                     # 고른 사진을 이 분류에 넣거나 뺀다
            db.many("INSERT OR REPLACE INTO cat_fix VALUES (?,?,?)", [(i, a["fix"], 1 if a["yes"] else 0) for i in a["ids"]])
        elif a.get("make"):
            name = a["make"].strip()[:30]
            old = next((c for c in cats if c["name"] == name), None)
            if old:
                old["examples"] = (old.get("examples", []) + a.get("ids", []))[-60:]
                if a.get("prompt"):
                    old["prompts"] = old.get("prompts", []) + [a["prompt"].strip()]
            elif name:
                cats.append({"name": name, "prompts": [a["prompt"].strip()] if a.get("prompt") else [], "examples": a.get("ids", [])[:60]})
            db.set("cats", cats)
            if a.get("ids"):
                db.many("INSERT OR REPLACE INTO cat_fix VALUES (?,?,1)", [(i, name) for i in a["ids"]])
        elif a.get("drop"):
            db.set("cats", [c for c in cats if c["name"] != a["drop"]])
        elif a.get("rename"):
            for c in cats:
                if c["name"] == a["rename"] and a["to"].strip():
                    c["name"] = a["to"].strip()[:30]
                    db.run("UPDATE OR REPLACE cat_fix SET cat=? WHERE cat=?", (c["name"], a["rename"]))
            db.set("cats", cats)
        elif "loose" in a:
            db.set("cat_loose", max(-20, min(20, int(a["loose"]))))
        elif a.get("reset"):
            db.run("DELETE FROM settings WHERE key IN ('cats','cat_loose')")
        b.now("cats")
        return self.get_cats({})

    # ------------------------------------------------------------ 정리할 곳
    def get_places(self, q):
        have = {(r[0], r[1]) for r in self.db.q("SELECT vol, rel FROM roots")}
        spot = self.brain.backup_spot()
        out = []
        for v in sorted(vols.volumes(True), key=lambda v: (not v.external, v.letter)):
            if not v.system:
                out.append({"path": v.root, "title": v.title, "note": f"{size_text(v.total - v.free)} 사용 · {size_text(v.free)} 남음", "used": round((v.total - v.free) / max(1, v.total) * 100), "on": (v.id, "") in have,
                            "drive": True, "external": v.external, "backup": bool(spot and spot[0] == v.id)})
        for name, p in vols.pictures_dirs():
            at = vols.locate(p)
            if at:
                out.append({"path": p, "title": name, "note": p, "on": (at[0].id, at[1]) in have, "drive": False, "backup": False})
        return {"places": out}

    def post_roots(self, a):
        db = self.db
        if a.get("drop"):
            db.run("DELETE FROM roots WHERE id=?", (a["drop"],))
            self.engine._drop_strays()
            self.brain.now("base")
            self.brain.touch()
            return {"ok": True}
        if a.get("again"):
            self.engine.want()
            return {"ok": True}
        paths = a.get("add") or []
        if a.get("pick"):
            p = shell.host.ask("folder", title="정리할 폴더를 골라 주세요")
            paths = [p] if p else []
        n = 0
        for p in paths:
            at = vols.locate(p)
            if not at or not os.path.isdir(vols.lp(p)):
                raise Bad("그 폴더는 열 수 없습니다")
            v, rel = at
            if v.system and not rel:
                raise Bad("Windows가 깔린 드라이브 전체는 넣을 수 없습니다. 사진이 든 폴더를 골라 주세요")
            rows = db.q("SELECT id, vol, rel, title FROM roots")
            if any(r[1] == v.id and (r[2] == rel or not r[2] or rel.startswith(r[2] + "/")) for r in rows):
                continue                                     # 이미 들어 있는 폴더의 안쪽
            for r in rows:
                if r[1] == v.id and (not rel or r[2].startswith(rel + "/")):
                    db.run("DELETE FROM roots WHERE id=?", (r[0],))
            db.run("INSERT INTO roots (vol, rel, title, at) VALUES (?,?,?,?)", (v.id, rel, next((n for n, x in vols.pictures_dirs() if os.path.abspath(x) == os.path.abspath(p)), "") if rel else "", time.time()))
            n += 1
        if n:
            self.brain.now("base")
            self.brain.touch()
            self.engine.want()
        return {"n": n}

    def post_rootOpen(self, a):
        r = next((r for r in self.brain.roots if r["id"] == a["id"]), None)
        p = r and vols.full(r["vol"], r["rel"])
        if not p or not shell.open_with_default(p):
            raise Bad("드라이브가 연결되어 있지 않습니다")
        return {"ok": True}

    def post_set(self, a):
        for k in ("theme", "faces", "old_years"):
            if k in a:
                self.db.set(k, a[k])
        if "theme" in a:                                     # 다음에 열 때 sort.exe 가 첫 화면부터 이 색으로 칠한다
            with open(os.path.join(vols.app_data_dir(), "theme.txt"), "w") as f:
                f.write(str(a["theme"]))
        if "pause" in a:
            self.engine.pause(bool(a["pause"]))
        if "old_years" in a:
            self._sum = ()
        if a.get("retry"):
            self.db.run("UPDATE files SET err=NULL WHERE err IS NOT NULL")
            self.engine.want("look")
        return {"faces": self.db.get("faces", True)}

    def post_fresh(self, a):
        """탐색기에서 지우고 돌아왔을 때, 표시해 둔 파일이 아직 있는지 다시 본다."""
        if time.time() - getattr(self, "_fresh", 0) < 4 or self.ops.busy():
            return {"n": 0}
        self._fresh = time.time()
        b = self.brain
        by: dict = {}
        near = {f.id for g in (*b.exact, *b.near) for f in g}
        for f in b.files:
            if b.state(f.id) == "del" or f.id in near:
                by.setdefault((f.vol, f.dir), []).append(f)
        gone = []
        for (vid, d), fs in list(by.items())[:3000]:
            top = vols.full(vid, "")
            p = vols.full(vid, d)
            if not top or not os.path.isdir(top):
                continue
            try:
                names = set(os.listdir(vols.lp(p)))
            except FileNotFoundError:
                names = set()
            except OSError:
                continue
            gone += [x.id for f in fs if f.name not in names for x in (f, *(s for s in f.subs if s.name not in names))]
        if gone:
            self.db.ids_run("UPDATE files SET gone=1 WHERE id IN ({ids})", gone)
            b.now("base", "exact")
            b.touch()
        return {"n": len(gone)}

    def post_copyout(self, a):
        """고른 사진을 다른 폴더로 복사한다."""
        fs = [self.brain.by[i] for i in a.get("ids", []) if i in self.brain.by]
        if not fs:
            raise Bad("먼저 사진을 골라 주세요")
        p = shell.host.ask("folder", title="사진을 복사해 넣을 폴더를 골라 주세요")
        if not p:
            return {"ok": False}
        at = vols.locate(p)
        if not at:
            raise Bad("그 폴더는 쓸 수 없습니다")
        return self._go("copyout", "고른 사진을 복사하고 있습니다", self.ops.copyout_run, fs, at[0].id, at[1])

    # ------------------------------------------------------------ 열기, 찾기
    def post_open(self, a):
        f = self.brain.by.get(a["id"])
        p = f and vols.full(f.vol, f.rel)
        if not p or not shell.open_with_default(p):
            raise Bad("파일이 보이지 않습니다")
        return {"ok": True}

    def post_cutbox(self, a):
        ps = [vols.full(f.vol, f.rel) for i in a["ids"] if (f := self.brain.by.get(i))]
        if not shell.send_to_cutbox([p for p in ps if p]):
            raise Bad("컷박스를 찾지 못했습니다. 바탕 화면의 program 폴더에 cutbox 폴더가 있어야 합니다")
        return {"ok": True}

    def post_search(self, a):
        from PIL import Image, ImageOps

        from . import media

        if a.get("stop"):
            self.search.n += 1
            self.search.state.update(run=False)
            return {"ok": True}
        try:
            if a.get("id"):
                f = self.brain.by[a["id"]]
                img = media.load_for_verify(vols.lp(vols.full(f.vol, f.rel)), f.kind, None if not f.k else (f.dur or 0) / 2)
                skip = f.id
            else:
                raw = a["_bytes"]
                img, skip = ImageOps.exif_transpose(Image.open(io.BytesIO(raw))).convert("RGB"), 0
        except Exception:
            raise Bad("이 그림은 열 수 없습니다. JPG, PNG, HEIC 사진으로 다시 해 주세요") from None
        self.search.start(img, skip)
        return {"n": self.search.n}

    def get_search(self, q):
        s = self.search.state
        by = self.brain.by
        more = lambda r: {**r, **self.card(by[r["id"]]), "date": ko_day(by[r["id"]].taken), "at": ko_len(r["t"]) if r["t"] is not None else ""}  # noqa: E731
        return {**s, "same": [more(r) for r in s["same"] if r["id"] in by], "like": [more(r) for r in s["like"] if r["id"] in by], "left": sum(1 for f in self.brain.files if not f.done and not f.err)}

    # ------------------------------------------------------------ 그림
    def thumb(self, i: int) -> tuple[bytes, bool] | None:
        r = self.db.one("SELECT jpg FROM thumbs WHERE id=?", (i,))
        if r:
            return r[0], True
        f = self.brain.by.get(i)
        if not f or f.k or f.err or f.cloud:
            return None
        from PIL import Image

        from . import media

        p = vols.full(f.vol, f.rel)
        with self.pics:
            try:
                L = media.load_jpeg_fast(vols.lp(p)) if f.name.lower().endswith((".jpg", ".jpeg")) else None
                im = L.previews[0].image if L else media.load_raw(vols.lp(p), 320).previews[0].image if f.kind == "raw" else media.load_image_full(vols.lp(p), 320).previews[0].image
            except Exception:
                return None
        im.thumbnail((320, 320), Image.BILINEAR)
        out = io.BytesIO()
        im.convert("RGB").save(out, "JPEG", quality=78)
        return out.getvalue(), False

    def preview(self, i: int) -> bytes | None:
        from . import media

        f = self.brain.by.get(i)
        p = f and vols.full(f.vol, f.rel)
        if not p:
            return None
        with self.pics:
            try:
                im = media.load_raw(vols.lp(p), 2048).previews[0].image if f.kind == "raw" else media.load_image_full(vols.lp(p), 2048).previews[0].image
            except Exception:                                # 깨진 파일
                return None
            out = io.BytesIO()
            im.save(out, "JPEG", quality=88)
        return out.getvalue()


class Web(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    app: App
    port = 0

    def log_message(self, *a):
        pass

    def reply(self, code: int, body: bytes, kind="application/json; charset=utf-8", **head):
        self.send_response(code)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("X-Content-Type-Options", "nosniff")
        for k, v in head.items():
            self.send_header(k.replace("_", "-"), v)
        if "Cache_Control" not in head:
            self.send_header("Cache-Control", "no-store")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def allowed(self, q) -> bool:
        if self.headers.get("Host") not in (f"127.0.0.1:{self.port}", f"localhost:{self.port}"):
            return False                                     # 다른 사이트가 이 서버인 척 부르는 것을 막는다
        if q.get("k") == self.app.token:
            return True
        c = re.search(r"(?:^|;\s*)sortbox=([\w-]+)", self.headers.get("Cookie") or "")
        return bool(c and secrets.compare_digest(c[1], self.app.token))

    def handle_one_request(self):
        try:
            super().handle_one_request()
        except (ConnectionError, TimeoutError, socket.timeout):
            self.close_connection = True

    def do_GET(self):
        u = urlsplit(self.path)
        q = {k: v[0] for k, v in parse_qs(u.query).items()}
        path = unquote(u.path)
        if not self.allowed(q):
            return self.reply(403, b"{}")
        app = self.app
        try:
            if path == "/":
                with open(os.path.join(WEB, "index.html"), "rb") as f:
                    return self.reply(200, f.read(), "text/html; charset=utf-8", Set_Cookie=f"sortbox={app.token}; HttpOnly; SameSite=Strict; Path=/",
                                      Content_Security_Policy="default-src 'self'; img-src 'self' blob: data:; style-src 'self' 'unsafe-inline'; media-src 'self'")
            if path.startswith("/web/"):
                p = os.path.normpath(os.path.join(WEB, path[5:]))
                if not p.startswith(WEB + os.sep) or not os.path.isfile(p):
                    return self.reply(404, b"")
                kind = {".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2", ".svg": "image/svg+xml"}.get(os.path.splitext(p)[1], "application/octet-stream")
                with open(p, "rb") as f:
                    return self.reply(200, f.read(), kind, Cache_Control="max-age=3600" if p.endswith(".woff2") else "no-cache")
            if path.startswith("/t/"):
                r = app.thumb(int(path[3:]))
                return self.reply(200, r[0], "image/jpeg", Cache_Control="private, max-age=86400" if r[1] else "no-store") if r else self.reply(404, b"")
            if path.startswith("/f/"):
                r = app.db.one("SELECT crop FROM faces WHERE id=?", (int(path[3:]),))
                return self.reply(200, r[0], "image/jpeg", Cache_Control="private, max-age=86400") if r and r[0] else self.reply(404, b"")
            if path.startswith(("/p/", "/v/")):
                f = app.brain.by.get(int(path[3:]))
                p = f and vols.full(f.vol, f.rel)
                if not p or not os.path.exists(vols.lp(p)):
                    return self.reply(404, b"")
                if path[1] == "v" or (f.name.lower().endswith(SHOWS) and f.size < 60 << 20):
                    return self.file(vols.lp(p), f)
                b = None if f.k else app.preview(f.id)
                return self.reply(200, b, "image/jpeg", Cache_Control="private, max-age=600") if b else self.reply(404, b"")
            if path.startswith("/api/"):
                fn = getattr(app, "get_" + path[5:].replace("/", "_"), None)
                if fn:
                    return self.json(fn, q)
            return self.reply(404, b"{}")
        except (ValueError, KeyError):
            return self.reply(400, b"{}")
        except ConnectionError:
            raise
        except Exception:
            app.note(traceback.format_exc())
            return self.reply(500, b"{}")

    def do_POST(self):
        u = urlsplit(self.path)
        n = int(self.headers.get("Content-Length") or 0)
        if n > 80 << 20:
            self.close_connection = True
            return self.reply(413, b"{}")
        body = self.rfile.read(n)
        if not self.allowed({}) or self.headers.get("X-SortBox") != "1":
            return self.reply(403, b"{}")
        fn = getattr(self.app, "post_" + u.path[5:].replace("/", "_"), None) if u.path.startswith("/api/") else None
        if not fn:
            return self.reply(404, b"{}")
        try:
            a = json.loads(body or b"{}") if (self.headers.get("Content-Type") or "").startswith("application/json") else {"_bytes": body}
        except ValueError:
            return self.reply(400, b"{}")
        self.json(fn, a)

    def json(self, fn, a):
        try:
            r, code = fn(a), 200
        except Bad as e:
            r, code = {"error": str(e)}, 409
        except Exception as e:
            self.app.note(traceback.format_exc())
            r, code = {"error": f"뜻밖의 문제가 생겼습니다 ({type(e).__name__})"}, 500
        b = json.dumps(r, ensure_ascii=False, separators=(",", ":")).encode()
        self.reply(code, b)

    def file(self, p: str, f: F):
        """그림과 영상을 조각으로 보낸다(영상은 앞뒤로 찾아갈 수 있어야 한다)."""
        kind = {".mov": "video/mp4", ".m4v": "video/mp4", ".avif": "image/avif", ".webp": "image/webp"}.get(os.path.splitext(f.name)[1].lower()) or mimetypes.guess_type(f.name)[0] or "application/octet-stream"
        size = os.path.getsize(p)
        a, z = 0, size - 1
        m = re.match(r"bytes=(\d*)-(\d*)$", self.headers.get("Range") or "")
        if m and (m[1] or m[2]):
            a, z = (int(m[1]), min(int(m[2]) if m[2] else z, z)) if m[1] else (max(0, size - int(m[2])), z)
            if a > z:
                return self.reply(416, b"", Content_Range=f"bytes */{size}")
        self.send_response(206 if m else 200)
        self.send_header("Content-Type", kind)
        self.send_header("Accept-Ranges", "bytes")
        self.send_header("Content-Length", str(z - a + 1))
        self.send_header("Cache-Control", "private, max-age=600")
        if m:
            self.send_header("Content-Range", f"bytes {a}-{z}/{size}")
        self.end_headers()
        if self.command == "HEAD":
            return
        with open(p, "rb") as h:
            h.seek(a)
            left = z - a + 1
            while left > 0 and (b := h.read(min(1 << 20, left))):
                self.wfile.write(b)
                left -= len(b)


def main(argv: list[str]) -> int:
    app = App()
    Web.app = app

    class Server(ThreadingHTTPServer):
        daemon_threads = True
        allow_reuse_address = False

    srv = Server(("127.0.0.1", int(os.environ.get("SORTBOX_PORT", 0))), Web)
    Web.port = srv.server_address[1]
    url = f"http://127.0.0.1:{Web.port}/?k={app.token}"

    def end():
        if app.ops.busy():                                   # 하던 파일까지만 마치거나, 복사하다 만 조각을 치우고 끝낸다
            app.ops.job.stop = True
            t = time.time()
            while app.ops.busy() and time.time() - t < 90:
                time.sleep(0.05)
        app.engine.close()
        time.sleep(0.2)
        os._exit(0)

    app.note(f"시작 {VERSION} · Python {sys.version.split()[0]}")
    if "--host" in argv:                                     # sort.exe 가 열었다
        shell.host.start(end)
        shell.host.tell(ready=url)
    else:
        print(url, flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        end()
    return 0
