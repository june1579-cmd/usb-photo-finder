"""적어 둔 기록에서 화면에 보일 것을 만든다: 묶음, 옮길 곳, 백업에 빠진 것, 지울 후보.

파일은 건드리지 않는다. 무거운 셈은 뒤에서 하고, 끝나면 번호(rev)를 올려 화면이 새로 읽게 한다.
"""
from __future__ import annotations

import io
import os
import re
import threading
import time
from collections import Counter, defaultdict
from datetime import datetime, timezone

import numpy as np

from . import cats as C
from . import meta, vols
from .db import DB, unf16

UTC = timezone.utc
GB = 1 << 30
BLUR, DARK = 40, 30                      # 이 점수보다 낮으면 후보로 보여 준다
COPY = re.compile(r"\(\d+\)$|복사본|사본|[ _-]copy", re.I)
FACE_IN, FACE_JOIN = 0.45, 0.55
COLS = ("id vol rel name kind size mtime cloud main w h dur make model lat lon place taken tsrc doubt utaken src shot full done err ph dh cph cbox "
        "focus light sharp flat nface npeople").split()


class F:
    """파일 하나. taken 은 사람이 정한 날짜가 있으면 그것이다."""
    __slots__ = (*COLS, "dir", "subs", "nside", "placed", "k", "root")

    @property
    def bytes(self):
        return self.size + sum(s.size for s in self.subs)

    @property
    def video(self):
        return self.kind == "video"


def ymd(t: int) -> datetime:
    return datetime.fromtimestamp(t, UTC)


def month_of(t: int) -> str:
    return ymd(t).strftime("%Y-%m")


def in_month_dir(rel_dir: str, t: int) -> bool:
    """이미 그 달의 폴더에 있는가. 자정이나 시차로 하루 어긋난 것은 봐준다."""
    m = meta.dir_month(rel_dir)
    return bool(m) and any((d.year, d.month) == m[:2] for d in (ymd(t), ymd(t - 86400), ymd(t + 86400)))


PAIRED = ("exact", "near", "burst")      # 묶음으로 보여 주는 지울 후보


class Brain:
    PARTS = ("base", "sort", "exact", "keep", "cats", "people", "near")          # 첫 화면에 보이는 것부터, 오래 걸리는 것은 뒤로

    def __init__(self, db: DB):
        self.db = db
        self.lock = threading.RLock()
        self.files: list[F] = []
        self.by: dict[int, F] = {}
        self.roots: list[dict] = []
        self.rev = dict.fromkeys(self.PARTS, 0)
        self.at = dict.fromkeys(self.PARTS, 0.0)
        self.cost = dict.fromkeys(self.PARTS, 0.0)
        self.dirty = set(self.PARTS)
        self.wake = threading.Event()
        self.busy = False                 # 분석이 도는 동안에는 무거운 셈을 드물게 한다
        self.marks: dict[int, str] = dict(db.q("SELECT file_id, state FROM marks"))
        self.picks: dict[str, dict[int, int]] = {k: {} for k in PAIRED}
        for k, i, yes in db.q("SELECT kind, file_id, yes FROM picks"):
            self.picks.setdefault(k, {})[i] = yes
        self.sort: dict = {"items": [], "doubt": [], "dirs": [], "months": []}
        self.exact: list[list[F]] = []
        self.near: list[list[F]] = []
        self.bursts: list[list[F]] = []
        self.missing: list[F] = []
        self.kept: dict = {}
        self.cat_names: list[str] = []
        self.cat_of: dict[str, set[int]] = {}
        self.people: list[dict] = []
        self.face_who: dict[int, str] = {}
        self._pairs: dict[tuple[int, int], bool] = {}
        self._emb: tuple[int, np.ndarray, dict[int, int]] = (-1, np.zeros((0, 512), np.float32), {})

    # ------------------------------------------------------------ 다시 셈하기
    def touch(self, *parts: str):
        with self.lock:
            self.dirty |= set(parts or self.PARTS)
            if "base" in self.dirty:
                self.dirty |= set(self.PARTS)
        self.wake.set()

    def now(self, *parts: str):
        """화면이 바로 새 결과를 보아야 할 때"""
        for p in parts:
            with self.lock:
                self.dirty.discard(p)
                self._make(p)

    def _make(self, p: str):
        t = time.time()
        getattr(self, "_" + p)()
        self.cost[p], self.at[p] = time.time() - t, time.time()
        self.rev[p] += 1

    def step(self) -> bool:
        """더러워진 것 하나를 다시 셈한다. 할 것이 없으면 False."""
        for p in self.PARTS:
            if p not in self.dirty:
                continue
            wait = max({"near": 25, "people": 25, "cats": 12}.get(p, 6), self.cost[p] * 10) if self.busy and self.rev[p] else 0
            if time.time() - self.at[p] < wait:
                continue
            with self.lock:
                self.dirty.discard(p)
                try:
                    self._make(p)
                except Exception:
                    self.at[p] = time.time()
                    raise
            return True
        return False

    # ------------------------------------------------------------ 바탕
    def _base(self):
        there = {v.id: v for v in vols.volumes()}
        roots = []
        for i, vid, rel, title, _ in self.db.q("SELECT id, vol, rel, title, at FROM roots ORDER BY at"):
            v = there.get(vid)
            roots.append({"id": i, "vol": vid, "rel": rel, "on": bool(v), "title": title or (v.title if v else "연결되지 않은 드라이브") if not rel else rel.rsplit("/", 1)[-1],
                          "path": vols.show(vid, rel) if v else rel, "photos": 0, "videos": 0, "placed": 0, "out": 0, "used": v.total - v.free if v else 0,
                          "total": v.total if v else 0, "free": v.free if v else 0, "letter": v.letter if v else "", "drive": v.title if v else ""})
        rows = self.db.q(f"SELECT {','.join(COLS)} FROM files WHERE gone=0")
        spots = [(r["vol"], r["rel"] + "/" if r["rel"] else "", r) for r in roots if r["on"]]
        spots.sort(key=lambda s: -len(s[1]))
        every: dict[int, F] = {}
        for row in rows:
            f = F()
            for c, v in zip(COLS, row):
                setattr(f, c, v)
            f.root = next((r["id"] for vid, pre, r in spots if f.vol == vid and f.rel.startswith(pre)), 0)
            if not f.root:
                continue
            f.dir = f.rel.rpartition("/")[0]
            f.subs, f.nside, f.k = [], 0, 1 if f.kind == "video" else 0
            if f.utaken is not None:
                f.taken, f.tsrc, f.doubt = f.utaken, "user", 0
            if f.taken is None:
                f.taken, f.tsrc, f.doubt = meta.wall_from_epoch(f.mtime), "mtime", 1
            every[f.id] = f
        files = []
        for f in every.values():
            m = every.get(f.main) if f.main else None
            if m:
                m.subs.append(f)
            else:
                files.append(f)
        for m, n in self.db.q("SELECT main, COUNT(*) FROM sidecars GROUP BY main"):
            if m in every:
                every[m].nside = n
        files.sort(key=lambda f: (f.taken, f.id))
        in_dir: dict[tuple[str, str], tuple | None] = {}
        rr = {r["id"]: r for r in roots}
        for f in files:
            d = in_dir.get(f.dir, 0)
            if d == 0:
                d = in_dir[f.dir] = meta.dir_month(f.dir)
            f.placed = bool(d) and in_month_dir(f.dir, f.taken)
            r = rr[f.root]
            r["videos" if f.k else "photos"] += 1
            r["placed" if f.placed else "out"] += f.bytes
        self.files, self.by, self.roots = files, {f.id: f for f in files}, roots

    def emb(self) -> tuple[np.ndarray, dict[int, int]]:
        """분석을 마친 사진들의 특징표와 번호 → 행"""
        key = self.rev["base"]
        if self._emb[0] != key:
            want = {f.id for f in self.files if f.done}
            rows = [r for r in self.db.q("SELECT id, emb FROM files WHERE gone=0 AND main IS NULL AND emb IS NOT NULL") if r[0] in want]
            E = np.frombuffer(b"".join(r[1] for r in rows), np.float16).astype(np.float32).reshape(-1, 512) if rows else np.zeros((0, 512), np.float32)
            self._emb = (key, E, {r[0]: k for k, r in enumerate(rows)})
        return self._emb[1], self._emb[2]

    # ------------------------------------------------------------ 정렬
    GENERIC = re.compile(r"새 ?폴더|new ?folder|dcim|private|avchd|bdmv|stream|m4root|clip|sub|general|camera|카메라|내 ?사진|사진|pictures?|photos?|images?|이미지|그림|"
                         r"downloads?|다운로드|내려받기|바탕 ?화면|desktop|screenshots?|스크린 ?샷|캡처|kakaotalk|카카오톡|카톡|받은|파일|아이폰|iphone|갤럭시|galaxy|안드로이드|android|"
                         r"휴대폰|핸드폰|폰|phone|백업|backup|캠코더|드론|dji|gopro|고프로|액션캠|영상|동영상|비디오|videos?|movies?|media|정리|전|후|안|함|한|된|것|옛날|예전|임시|temp|기타|모음|원본|"
                         r"복사본|사본|copy|sd ?카드|usb|외장|하드|documents?|문서|내 ?pc|msdcf|canon|nikon|sony|apple|panasonic|olymp|eos|msdcf|mnt|users?|public|\d+|[\W_]+", re.I)

    def named(self, d: str) -> bool:
        """사람이 뜻을 담아 이름 지은 폴더인가('제주 여행'). 그런 폴더는 권하지 않고 그대로 둔다."""
        last = d.rsplit("/", 1)[-1]
        return bool(last) and not re.fullmatch(r"\d{3}\w{5}", last) and len(self.GENERIC.sub("", last)) >= 2

    def sort_opts(self) -> dict:
        o = {"by": "month", "copy": False, "base": None, "on": [], "off": []}
        o.update(self.db.get("sort", {}))
        if not o["base"] and self.files:
            o["base"] = self._guess_base()
        return o

    def _guess_base(self) -> list | None:
        """날짜 폴더가 이미 여럿 있는 곳이 있으면 그곳, 없으면 사진이 가장 많은 자리에 '사진 정리'"""
        n = Counter()
        for vid, d in {(f.vol, f.dir) for f in self.files if f.placed}:
            up, _, last = d.rpartition("/")
            if re.fullmatch(r"(19|20)\d\d-(0[1-9]|1[0-2])", last):
                n[vid, up] += 1
        big = max((r for r in self.roots if r["on"]), key=lambda r: r["photos"] + r["videos"], default=None)
        for (vid, up), c in n.most_common(3):
            if c >= 3 and big and vid == big["vol"] and not re.search(r"(아이폰|갤럭시) 사진$|(iPhone|Galaxy) Photos$", up):      # 무브박스의 폴더에는 섞지 않는다
                return [vid, up]
        return [big["vol"], (big["rel"] + "/" if big["rel"] else "") + "사진 정리"] if big else None

    def _sort(self):
        o = self.sort_opts()
        by, base = o["by"], o["base"]
        back = self.backup_spot()
        items, doubt, dirs = [], [], {}
        have, add = Counter(), Counter()
        placed_full = {f.full for f in self.files if f.placed and f.full}
        names: dict[int, str] = {}
        if by == "event":
            for title, ids in self.events():
                for i in ids:
                    names[i] = title
        elif by == "person":
            who = defaultdict(list)
            for p in self.people:
                if p["id"]:
                    for i in p["files"]:
                        who[i].append((-len(p["files"]), p["name"]))
            names = {i: min(v)[1] for i, v in who.items()}
        on, off = {tuple(x) for x in o["on"]}, {tuple(x) for x in o["off"]}
        for f in self.files:
            if back and self.under(f, back):
                continue
            if by == "month":
                goal, ok = month_of(f.taken), f.placed
                if ok:
                    have[goal] += 1
            else:
                goal = names.get(f.id)
                parts = f.dir.split("/")
                ok = goal is None or safe_name(goal) in parts or (by == "event" and f.placed and any(re.match(r"\d{4}-\d\d-\d\d", p) for p in parts))
                if ok and goal:
                    have[goal] += 1
            if ok:
                continue
            if f.doubt and by != "person":
                doubt.append(f)
                continue
            if f.full and f.full in placed_full:             # 똑같은 파일이 이미 날짜 폴더에 있다. 제거에서 다룬다
                continue
            key = (f.vol, f.dir)
            d = dirs.get(key)
            if d is None:
                named = self.named(f.dir) and not (base and key == tuple(base))
                d = dirs[key] = {"vol": f.vol, "dir": f.dir, "n": 0, "size": 0, "named": named, "on": key in on or (key not in off and not named)}
            d["n"] += 1
            d["size"] += f.bytes
            items.append((f, goal, d))
            if d["on"]:
                add[goal] += 1
        keys = sorted(set(have) | set(add), reverse=True) if by != "person" else [k for k, _ in (have + add).most_common()]
        self.sort = {"items": items, "doubt": doubt, "dirs": sorted(dirs.values(), key=lambda d: -d["n"]), "opts": o,
                     "months": [(k, have[k], add[k]) for k in keys if add[k]], "out": len(items) + len(doubt)}

    def guesses(self, fs: list[F]) -> dict[int, tuple[int, str]]:
        """날짜를 모르는 파일에 권할 날짜: 이름의 번호가 이어지는 앞뒤 사진, 폴더 이름, 고친 날짜 순서로 본다."""
        want = {(f.vol, f.dir) for f in fs}
        near = defaultdict(list)
        for f in self.files:
            if (f.vol, f.dir) in want and not f.doubt:
                m = re.search(r"(\d{3,6})(?=\D*$)", f.name)
                if m:
                    near[f.vol, f.dir, f.name[:m.start()].lower()].append((int(m[1]), f.taken))
        for v in near.values():
            v.sort()
        out = {}
        for f in fs:
            m = re.search(r"(\d{3,6})(?=\D*$)", f.name)
            v = near.get((f.vol, f.dir, f.name[:m.start()].lower())) if m else None
            if v:
                n = int(m[1])
                a = max((x for x in v if x[0] <= n), default=None)
                b = min((x for x in v if x[0] >= n), default=None)
                c = [x for x in (a, b) if x and abs(x[0] - n) <= 20]
                if c and (len(c) == 1 or abs(c[0][1] - c[1][1]) < 4 * 86400):
                    out[f.id] = (min(c, key=lambda x: abs(x[0] - n))[1], "앞뒤 사진")
                    continue
            d = meta.dir_month(f.dir)
            if d:
                out[f.id] = (meta.wall(datetime(d[0], d[1], d[2] or 1, 12)), "폴더 이름")
                continue
            t = meta.wall_from_epoch(f.mtime)
            out[f.id] = (t, "수정한 날짜") if f.doubt == 1 or meta.sane(t) else (f.taken, "촬영 기록")
        return out

    def events(self, gap: float = 3.0) -> list[tuple[str, list[int]]]:
        """촬영이 끊긴 곳마다 나눈 이벤트: ('2026-08-14 송정동', 번호들), 오래된 것부터"""
        out, cur = [], []

        def close():
            if cur:
                d, e = ymd(cur[0].taken), ymd(cur[-1].taken)
                title = d.strftime("%Y-%m-%d") + ("" if d.date() == e.date() else e.strftime("~%m-%d") if d.year == e.year else e.strftime("~%Y-%m-%d"))
                p = Counter(f.place for f in cur if f.place).most_common(1)
                out.append((title + (" " + p[0][0].split()[-1] if p else ""), [f.id for f in cur]))

        for f in self.files:
            if cur and f.taken - cur[-1].taken > gap * 3600:
                close()
                cur = []
            cur.append(f)
        close()
        seen: Counter = Counter()                            # 같은 날 같은 곳에서 두 번이면 한 폴더로 모은다
        return [(t, i) for t, i in out if not seen.update([t])]

    # ------------------------------------------------------------ 보관
    def backup_spot(self) -> tuple[str, str] | None:
        b = self.db.get("backup")
        return tuple(b) if b else None

    @staticmethod
    def under(f, spot) -> bool:
        return f.vol == spot[0] and (not spot[1] or f.rel.startswith(spot[1] + "/"))

    def _keep(self):
        spot, src = self.backup_spot(), self.db.get("backup_from")
        self.missing, self.kept = [], {"ready": False}
        if not spot or not self.db.get("backup_at"):
            return
        sizes = defaultdict(list)
        for name, size, mtime, q in self.db.q("SELECT name, size, mtime, qsig FROM backup"):
            sizes[size].append((name.lower(), mtime, q))
        sig = dict(self.db.q("SELECT id, qsig FROM files WHERE gone=0 AND qsig IS NOT NULL"))

        def there(f) -> bool:
            q = sig.get(f.id)
            for name, mtime, bq in sizes.get(f.size, ()):
                if q and bq:
                    if q == bq:
                        return True
                elif name == f.name.lower() and (abs(mtime - f.mtime) <= 2 or (abs(mtime - f.mtime) % 3600 <= 2 and abs(mtime - f.mtime) <= 14 * 3600)):
                    return True
            return False

        n = 0
        for f in self.files:
            if (src and f.root != src) or self.under(f, spot):
                continue
            n += 1
            if not (there(f) and all(there(s) for s in f.subs)):
                self.missing.append(f)
        self.kept = {"ready": True, "all": n}

    def usage(self, by: str, root: int | None) -> list[dict]:
        g: dict = {}
        for f in self.files:
            if root and f.root != root:
                continue
            k = self.use_of(f, by)
            x = g.setdefault(k, [0, 0, 0])
            x[0] += 1
            x[1] += f.bytes
            x[2] += f.k
        return sorted(({"name": k, "n": v[0], "size": v[1], "video": v[2] * 2 > v[0]} for k, v in g.items()), key=lambda d: -d["size"])

    def use_of(self, f, by: str) -> str:
        return self.sort_of(f) if by == "kind" else str(ymd(f.taken).year) + "년" if by == "year" else vols.show(f.vol, "/".join(f.dir.split("/")[:2]))

    @staticmethod
    def sort_of(f) -> str:
        m = f"{f.make or ''} {f.model or ''}".lower()
        if not f.k:
            return "RAW 사진" if f.kind == "raw" else {"camera": "찍은 사진", "got": "받은 사진"}.get(f.src, "캡처와 저장한 그림")
        if f.src == "shot":
            return "화면 녹화"
        if "apple" in m or "iphone" in m:
            return "아이폰 영상"
        if "dji" in m or f.name.lower().startswith("dji_") or "/dji" in f.dir.lower() or "드론" in f.dir:
            return "드론 영상"
        if "gopro" in m or "insta360" in m or re.match(r"g[hxop]\w*\d", f.name, re.I) or f.name.lower().endswith(".insv"):
            return "액션캠 영상"
        if f.name.lower().endswith((".mts", ".m2ts", ".mxf")) or re.match(r"c\d{4}\.", f.name, re.I) or any(x in m for x in ("sony", "canon", "panasonic", "jvc", "fdr", "hdr-")):
            return "캠코더 영상"
        if "android" in m or "samsung" in m:
            return "갤럭시 영상"
        return "받은 영상" if f.src == "got" else "그 밖의 영상"

    # ------------------------------------------------------------ 제거: 똑같은 파일
    def _pool(self) -> list[F]:
        spot = self.backup_spot()                            # 백업해 둔 곳의 파일은 지울 후보로 삼지 않는다
        return [f for f in self.files if not f.cloud and not (spot and self.under(f, spot))]

    @staticmethod
    def rank(f: F):
        """똑같은 파일 가운데 무엇을 남길까(클수록 남김)"""
        stem = os.path.splitext(f.name)[0]
        return (len(f.subs) + f.nside, f.placed, not COPY.search(stem), Brain._homey(f), -len(f.rel), -f.id)

    @staticmethod
    def _homey(f: F) -> int:
        d = f.dir.lower()
        return 0 if re.search(r"다운로드|download|내려받기|바탕 ?화면|desktop|새 ?폴더|temp|임시", d) else 1

    def _exact(self):
        g = defaultdict(list)
        for f in self._pool():
            if f.full:
                g[f.full, f.size].append(f)
        self.exact = [sorted(v, key=self.rank, reverse=True) for v in g.values() if len(v) > 1]
        self.exact.sort(key=lambda v: -sum(f.bytes for f in v[1:]))
        self._light()

    def auto(self, keep: F, f: F) -> bool:
        """미리 체크해도 되는가: 같은 드라이브에 있고(다른 드라이브의 것은 백업일 수 있다), 딸린 파일도 남길 쪽에 다 있을 때만"""
        kind = lambda s: (os.path.splitext(s.name)[1].lower(), s.size)  # noqa: E731
        return f.vol == keep.vol and not Counter(map(kind, f.subs)) - Counter(map(kind, keep.subs)) and f.nside <= keep.nside

    def state(self, f_id: int) -> str:
        """'del' 이면 지울 것으로 표시됨"""
        s = self.marks.get(f_id)
        return "" if s == "off" else s or ("del" if f_id in self._auto else "")

    def chosen(self, kind: str, g: list[F]) -> set[int]:
        """묶음에서 남길 것들. 같은 사진이면 첫 번째를 미리 골라 두고, 연속 촬영은 서로 다른 사진이라 사람이 고른 것만 친다."""
        p = self.picks[kind]
        return {f.id for k, f in enumerate(g) if p.get(f.id, k == 0 and kind != "burst") and self.state(f.id) != "del"}

    def _light(self):
        """빨리 끝나는 후보들: 연속 촬영을 뺀 나머지"""
        self._auto = set()
        self.dupe: set[int] = set()
        for v in self.exact:
            self.dupe |= {f.id for f in v[1:]}
            self._auto |= {f.id for f in v[1:] if self.auto(v[0], f)}

    _auto: set[int] = set()
    dupe: set[int] = set()

    def singles(self, kind: str) -> list[F]:
        pool = [f for f in self._pool() if f.id not in self.dupe]
        doc = self.cat_of.get(C.DOC, set())
        if kind == "big":
            return sorted((f for f in pool if f.k and f.size >= GB), key=lambda f: -f.size)
        if kind == "old":
            edge = time.time() - self.db.get("old_years", 1) * 365.25 * 86400
            return [f for f in pool if not f.k and f.taken < edge and (f.src == "shot" or f.id in doc)]
        out = [f for f in pool if f.done and not f.k and f.src != "shot" and f.id not in doc and (f.focus < BLUR or f.light < DARK or f.flat & 1) and (f.w or 999) * (f.h or 999) > 160000]
        return sorted(out, key=lambda f: 0 if f.flat & 1 else min(f.focus, f.light))

    # ------------------------------------------------------------ 제거: 비슷한 것
    def _near(self):
        E, row = self.emb()
        pool = [f for f in self._pool() if f.done and not f.k and f.ph is not None and not f.flat & 1 and f.id in row and f.id not in self.dupe]
        by = {f.id: f for f in pool}
        up = {f.id: f.id for f in pool}

        def top(i):
            while up[i] != i:
                up[i] = up[up[i]]
                i = up[i]
            return i

        pairs = []
        if len(pool) > 1:
            u = lambda a: np.array([x & (1 << 64) - 1 for x in a], np.uint64)  # noqa: E731
            ph, dh, em = u([f.ph for f in pool]), u([f.dh for f in pool]), E[[row[f.id] for f in pool]]
            n = len(pool)
            for a in range(0, n, 256):
                d = np.bitwise_count(ph[a:a + 256, None] ^ ph[None, a:])
                i, j = np.nonzero(d <= 8)
                j, i = j + a, i + a
                ok = j > i
                i, j = i[ok], j[ok]
                if len(i):
                    ok = (np.bitwise_count(dh[i] ^ dh[j]) <= 16) & ((em[i] * em[j]).sum(1) > 0.86)
                    pairs += zip(i[ok].tolist(), j[ok].tolist())
            shots = [k for k, f in enumerate(pool) if f.cph is not None and f.cbox]
            if shots:                                        # 화면 캡처 안에 든 사진
                cp = u([pool[k].cph for k in shots])
                plain = np.array([f.src != "shot" for f in pool])
                for a in range(0, len(shots), 256):
                    i, j = np.nonzero((np.bitwise_count(cp[a:a + 256, None] ^ ph[None, :]) <= 10) & plain[None, :])
                    pairs += [(shots[a + x], y) for x, y in zip(i.tolist(), j.tolist())]
        look: dict[int, np.ndarray] = {}
        for i, j in pairs:
            a, b = pool[i], pool[j]
            if a.tsrc == b.tsrc == "exif":                   # 찍은 때가 다르면 다른 사진이다. 같은 초에 이어 찍은 것도 이름이 다르면 그렇다
                if abs(a.taken - b.taken) >= 1:
                    continue
                if (a.w, a.h) == (b.w, b.h) and bare(a.name) != bare(b.name) and 0.7 < a.size / b.size < 1.4:
                    continue
            if top(a.id) == top(b.id):
                continue
            key = (min(a.id, b.id), max(a.id, b.id))
            if key not in self._pairs:
                self._pairs[key] = same_shot(self._gray(a, look), self._gray(b, look), a.cbox if a.cph is not None else None, b.cbox if b.cph is not None else None)
                if len(look) > 600:
                    look.clear()
            if self._pairs[key]:
                up[top(a.id)] = top(b.id)
        g = defaultdict(list)
        for i in up:
            g[top(i)].append(by[i])
        rank = lambda f: (f.src != "shot", (f.w or 0) * (f.h or 0) // 50000, bool(f.make or f.model), f.lat is not None, f.size, -f.id)  # noqa: E731
        self.near = [sorted(v, key=rank, reverse=True) for v in g.values() if len(v) > 1]
        self.near.sort(key=lambda v: -v[0].taken)
        self._bursts()

    def _gray(self, f: F, look: dict) -> np.ndarray | None:
        if f.id not in look:
            from PIL import Image

            r = self.db.one("SELECT jpg FROM thumbs WHERE id=?", (f.id,))
            look[f.id] = np.asarray(Image.open(io.BytesIO(r[0])).convert("L"), np.float32) if r else None
        return look[f.id]

    def _bursts(self, seconds: float = 30, sim: float = 0.92):
        E, row = self.emb()
        out, cur = [], []
        extra = {f.id for g in self.near for f in g[1:]}
        for f in self._pool():
            if f.k or f.src == "shot" or not f.done or f.id not in row or f.id in self.dupe or f.id in extra or f.tsrc in ("mtime", "user"):
                continue
            if cur and f.taken - cur[-1].taken <= seconds:
                like = max(float(E[row[f.id]] @ E[row[c.id]]) for c in cur[-3:])
                if like >= sim or (f.taken - cur[-1].taken <= 3 and like >= 0.80):      # 바로 이어 찍은 것은 흔들려도 한 묶음
                    cur.append(f)
                    continue
            if len(cur) > 1:
                out.append(cur)
            cur = [f]
        if len(cur) > 1:
            out.append(cur)
        self.bursts = [sorted(v, key=lambda f: (-(f.sharp or 0), f.taken)) for v in reversed(out)]

    def groups(self, kind: str) -> list[list[F]]:
        """묶음들. 묶음마다 첫 번째가 추천하는 것이다."""
        if kind == "exact":
            return self.exact
        out = self.near if kind == "near" else self.bursts
        # 똑같은 파일 가운데 하나만 여기에 나온다. 그것을 지울 것으로 정하고 다른 것을 남겼으면, 남긴 것이 대신 나온다
        swap = {g[0].id: f for g in self.exact if self.state(g[0].id) == "del" and (f := next((f for f in g if self.state(f.id) != "del"), None))}
        return [[swap.get(f.id, f) for f in g] for g in out] if swap else out

    def candidates(self) -> dict[str, list]:
        """종류 → 후보. 묶음이 있는 종류는 묶음들, 아니면 파일들"""
        return {k: self.groups(k) if k in PAIRED else self.singles(k) for k in (*PAIRED, "dark", "big", "old")}

    # ------------------------------------------------------------ 상황
    def _cats(self):
        cats = self.cats()
        E, row = self.emb()
        ids = list(row)
        fix = defaultdict(dict)
        for i, c, yes in self.db.q("SELECT file_id, cat, yes FROM cat_fix"):
            fix[c][i] = yes
        shots = {f.id for f in self.files if f.src == "shot" and not f.k}
        cam = {f.id for f in self.files if f.src == "camera"}
        M = C.sort_in(E, cats, lambda t: C.vectors(self.db, t), lambda c: E[[row[i] for i in c.get("examples", []) if i in row]] if c.get("examples") else None,
                      self.db.get("cat_loose", 0) / 1000)
        out = {}
        for j, c in enumerate(cats):
            s = {ids[k] for k in np.nonzero(M[:, j])[0]}
            if c["name"] == C.SHOT:                          # 화면 캡처는 파일 쪽 기록이 더 확실하다
                s = (s - cam) | shots
            for i, yes in fix[c["name"]].items():
                (s.add if yes else s.discard)(i)
            out[c["name"]] = s & self.by.keys()
        self.cat_names, self.cat_of = [c["name"] for c in cats], out

    def cats(self) -> list[dict]:
        c = self.db.get("cats")
        if c is None:
            have = {x["name"] for x in C.DEFAULT}
            return C.DEFAULT + [x for x in self.db.get("old_cats", []) if x["name"] not in have | {"스크린샷"}]
        return c

    # ------------------------------------------------------------ 인물
    def _people(self):
        db = self.db
        names = {i: (n, h) for i, n, h in db.q("SELECT id, name, hidden FROM persons")}
        rows = [r for r in db.q("SELECT id, file_id, score, px, sharp, emb, person, sure FROM faces WHERE emb IS NOT NULL")]
        ref, mine = defaultdict(list), defaultdict(list)
        loose = []
        for r in rows:
            if r[7] >= 2 and r[6] in names:
                ref[r[6]].append(r)
                if r[1] in self.by:
                    mine[r[6]].append((r[0], r[1]))
            elif r[1] in self.by and r[2] >= 0.85:
                loose.append(r)
        loose.sort(key=lambda r: -(r[3] * (1 + min(r[4] or 0, 400) / 400)))
        E = np.frombuffer(b"".join(r[5] for r in loose), np.float16).astype(np.float32).reshape(-1, 128) if loose else np.zeros((0, 128), np.float32)
        taken = np.zeros(len(loose), bool)
        if ref and len(loose):
            who = list(ref)
            S = np.full((len(who), len(loose)), -1.0, np.float32)
            for k, p in enumerate(who):
                R = np.stack([unf16(r[5]) for r in sorted(ref[p], key=lambda r: -(r[3] or 0))[:60]])
                s = R @ E.T
                S[k] = np.sort(s, axis=0)[-3:].mean(0)
            no = set(db.q("SELECT face, person FROM face_not"))
            at = {r[0]: j for j, r in enumerate(loose)}
            for face, person in no:
                if face in at and person in ref:
                    S[who.index(person), at[face]] = -1
            best = S.argmax(0)
            for j in np.nonzero(S.max(0) >= FACE_IN)[0]:
                mine[who[best[j]]].append((loose[j][0], loose[j][1]))
                taken[j] = True
        rest = np.nonzero(~taken)[0]
        cen, tot, mem = np.zeros((256, 128), np.float32), np.zeros((256, 128), np.float32), []
        for j in rest:
            e, n = E[j], len(mem)
            if n:
                s = cen[:n] @ e
                k = int(s.argmax())
                if s[k] >= FACE_IN:
                    tot[k] += e
                    cen[k] = tot[k] / np.linalg.norm(tot[k])
                    mem[k].append(j)
                    continue
            if n == len(cen):
                cen, tot = np.vstack([cen, np.zeros_like(cen)]), np.vstack([tot, np.zeros_like(tot)])
            cen[n] = tot[n] = e
            mem.append([j])
        order = sorted((k for k in range(len(mem)) if len(mem[k]) > 1), key=lambda k: -len(mem[k]))[:3000]
        for _ in range(4):                                   # 같은 사람인데 둘로 나뉜 묶음을 합친다
            if len(order) < 2:
                break
            X = cen[order]
            S = np.triu(X @ X.T, 1)
            i, j = np.nonzero(S >= FACE_JOIN)
            gone: set[int] = set()
            for a, b in sorted(zip(i.tolist(), j.tolist()), key=lambda p: -S[p]):
                if a in gone or b in gone:
                    continue
                p, q = order[a], order[b]
                tot[p] += tot[q]
                cen[p] = tot[p] / np.linalg.norm(tot[p])
                mem[p] += mem[q]
                gone |= {a, b} - {a}
            if not gone:
                break
            order = [k for x, k in enumerate(order) if x not in gone]
        out = []
        for p, v in mine.items():
            if not names[p][1]:
                face = next((r[0] for r in sorted(ref[p], key=lambda r: -(r[3] or 0))), v[0][0])
                out.append({"key": f"p{p}", "id": p, "name": names[p][0], "face": face, "faces": [x[0] for x in v], "files": {x[1] for x in v}})
        for p in names:
            if p not in mine and not names[p][1] and p in ref:
                out.append({"key": f"p{p}", "id": p, "name": names[p][0], "face": ref[p][0][0], "faces": [], "files": set()})
        out.sort(key=lambda d: -len(d["files"]))
        nameless = []
        for k in order:
            v = [(loose[j][0], loose[j][1]) for j in mem[k]]
            files = {x[1] for x in v}
            if len(files) > 1:
                nameless.append({"key": f"c{min(x[0] for x in v)}", "id": 0, "name": "", "face": v[0][0], "faces": [x[0] for x in v], "files": files})
        nameless.sort(key=lambda d: -len(d["files"]))
        self.people = out + nameless
        self.face_who = {f: d["key"] for d in self.people for f in d["faces"]}

    # ------------------------------------------------------------ 목록
    def pick(self, view: str, q: str = "") -> tuple[str, str, list[F]]:
        """화면에 펼칠 목록: (제목, 덧붙임, 파일들 오래된 것부터)"""
        what, _, arg = view.partition(":")
        fs = self.files
        if what == "all":
            return "모든 사진과 영상", "", fs
        if what == "who":
            d = next((p for p in self.people if p["key"] == arg), None)
            return (d["name"] or "이름 없는 사람", "", [f for f in fs if f.id in d["files"]]) if d else ("사라진 묶음", "", [])
        if what == "cat":
            s = self.cat_of.get(arg, set())
            return arg, "", [f for f in fs if f.id in s]
        if what == "count":
            n = int(arg)
            return ["사람 없는 사진", "한 사람 사진", "단체 사진"][n], ["", "", "두 사람 이상"][n], [f for f in fs if f.done and not f.k and (f.npeople >= 2 if n == 2 else f.npeople == n)]
        if what == "place":
            return (arg, "", [f for f in fs if f.place == arg or (f.place or "").startswith(arg + " ")]) if arg != "-" else ("위치 정보 없음", "", [f for f in fs if not f.place])
        if what == "src":
            t = {"camera": "내가 찍은 것", "got": "받은 사진", "shot": "화면 캡처", "saved": "저장한 그림"}
            return t.get(arg, arg), "", [f for f in fs if f.src == arg]
        if what == "cam":
            return arg, "", [f for f in fs if camera(f) == arg]
        if what == "use":
            by, _, name = arg.partition(":")
            return name, "", [f for f in fs if self.use_of(f, by) == name]
        if what == "err":
            return "읽지 못한 파일", "깨졌거나 알 수 없는 형식입니다", [f for f in fs if f.err]
        if what == "ids":
            s = {int(x) for x in arg.split(",") if x}
            return "고른 사진", "", [f for f in fs if f.id in s]
        if what == "find":
            return f"'{q}' 찾기", "", self.find(q)
        return "", "", []

    def find(self, q: str) -> list[F]:
        words = q.lower().split()
        hit = None
        for w in words:
            s = set()
            for p in self.people:
                if p["name"] and w in p["name"].lower():
                    s |= p["files"]
            for c, ids in self.cat_of.items():
                if w in c.lower():
                    s |= ids
            m = re.fullmatch(r"(\d{4})(?:[-.년/]?(\d{1,2}))?월?", w)
            mm = re.fullmatch(r"(\d{1,2})월", w)
            for f in self.files:
                d = ymd(f.taken) if m or mm else None
                if (w in f.name.lower() or w in f.dir.lower() or (f.place and w in f.place.lower()) or (f.model and w in f.model.lower())
                        or (m and d.year == int(m[1]) and (not m[2] or d.month == int(m[2]))) or (mm and d.month == int(mm[1]))):
                    s.add(f.id)
            hit = s if hit is None else hit & s
        return [f for f in self.files if f.id in (hit or ())]


def bare(name: str) -> str:
    """'DSC_0417 (1).JPG' 와 'DSC_0417.JPG' 를 같은 이름으로 본다."""
    return COPY.sub("", os.path.splitext(name)[0]).strip().lower()


def camera(f: F) -> str:
    mk, md = f.make or "", f.model or ""
    return md if md and (not mk or md.lower().startswith(mk.lower().split()[0]) or mk == "Apple") else f"{mk} {md}".strip()


def safe_name(s: str) -> str:
    """폴더 이름으로 쓸 수 있게"""
    s = re.sub(r'[<>:"/\\|?*\x00-\x1f]', " ", s).strip().rstrip(".")
    return "_" + s if re.fullmatch(r"(?i)con|prn|aux|nul|com\d|lpt\d", s) else s or "이름 없음"


def same_shot(a, b, abox=None, bbox=None) -> bool:
    """작은 그림 둘을 겹쳐 보아 크기만 다른 같은 사진인지. 밝기나 색을 조금 고친 것까지는 같다고 본다."""
    import cv2

    if a is None or b is None:
        return False

    def cut(x, box):
        l, t, w, h = map(float, box.split(","))
        H, W = x.shape
        return x[int(t * H):max(int(t * H) + 8, int((t + h) * H)), int(l * W):max(int(l * W) + 8, int((l + w) * W))]

    for x, y in ((a, b), (cut(a, abox), b) if abox else (None, None), (a, cut(b, bbox)) if bbox else (None, None)):
        if x is None or min(x.shape) < 24 or min(y.shape) < 24:
            continue
        if abs(np.log((x.shape[1] / x.shape[0]) / (y.shape[1] / y.shape[0]))) > 0.05:
            continue
        side = min(160, max(x.shape), max(y.shape))
        s = side / max(x.shape)
        size = (max(16, round(x.shape[1] * s)), max(16, round(x.shape[0] * s)))
        p, q = [cv2.GaussianBlur(cv2.resize(v, size, interpolation=cv2.INTER_AREA), (3, 3), 0.8) for v in (x, y)]
        sp, sq = p.std(), q.std()
        if sp < 4 or sq < 4 or not 0.5 < sp / sq < 2:
            continue
        p, q = (p - p.mean()) / sp, (q - q.mean()) / sq
        if float((p * q).mean()) < 0.965:
            continue
        d = np.abs(p - q)
        t = 16
        h, w = d.shape[0] // t * t, d.shape[1] // t * t
        if h and w and d[:h, :w].reshape(h // t, t, w // t, t).mean(axis=(1, 3)).max() > 0.55:      # 한 군데라도 크게 다르면 다른 사진
            continue
        return True
    return False

