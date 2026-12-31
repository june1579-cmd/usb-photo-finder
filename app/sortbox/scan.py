"""폴더 훑기: 무엇이 있는지, 언제 어디서 찍었는지, 어느 것이 한 묶음인지, 내용이 같은 것이 있는지.

그림을 풀지 않는 일만 한다. 얼굴과 장면은 analyze.py 가 뒤이어 한다.
"""
from __future__ import annotations

import hashlib
import os
import re
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor

from . import meta, vols
from .db import DB
from .kinds import kind_of
from .places import place_name

HEAD_VER = 1
GATHER_DIR = "지울 것 모음 (sort)"
OLD_GATHER_DIR = "지울 것 모음 (소트박스)"            # 이름을 바꾸기 전에 모아 둔 것도 사진 목록에 넣지 않는다
SIDE_EXT = {".aae", ".xmp", ".thm", ".xml", ".lrf", ".lrv", ".srt", ".cpi", ".dop", ".pp3"}
SKIP_DIRS = {"$recycle.bin", "system volume information", "recycler", "found.000", "windows", "program files", "program files (x86)",
             "programdata", "appdata", "node_modules", "site-packages", "__pycache__", GATHER_DIR.lower(), OLD_GATHER_DIR}
CLOUD = 0x00400000 | 0x00040000 | 0x1000          # 원드라이브에만 있고 PC 에는 없는 파일
CHUNK = 64 * 1024

GOT = re.compile(r"kakaotalk|카카오톡|카톡|whatsapp|telegram|wechat|snapchat|(?:^|/)(?:received_|fb_img|line_\d|signal-|mmexport|photo_\d{4}-\d\d-\d\d_|"
                 r"img-\d{8}-wa\d|vid-\d{8}-wa\d|1\d{12}[^/\d]*\.\w+$)", re.I)
SHOT = re.compile(r"screen[ _]?shot|스크린 ?샷|화면 ?캡처|화면 ?기록|screen[ _]?recording|rpreplay|캡처|^capture|^snip", re.I)
CAM_NAME = re.compile(r"^(?:img_?\d|vid_?\d|mvi_|c\d{4}|dsc|_dsc|gh\d|gx\d|gopr|dji_|mov_?\d|p\d{7}|\d{8}_\d{6}|\d{5}\.mts|pxl_|mah\d|clip\d)", re.I)


def walk(vid: str, root: str, base: str, stop, tick=lambda n: None):
    """(드라이브 안 경로, 종류, 크기, 고친 시각, 원드라이브 여부) 들과, 읽지 못한 폴더들"""
    out, side, failed = [], [], []
    todo = [base]
    while todo and not stop():
        d = todo.pop()
        full = os.path.join(root, *d.split("/")) if d else root
        try:
            with os.scandir(vols.lp(full)) as it:
                entries = sorted(it, key=lambda e: e.name.lower())
        except OSError:
            failed.append(d)
            continue
        subs = []
        for e in entries:
            n = e.name
            low = n.lower()
            rel = f"{d}/{n}" if d else n
            try:
                if e.is_dir(follow_symlinks=False):
                    if low not in SKIP_DIRS and not n.startswith((".", "$")) and not (getattr(e.stat(follow_symlinks=False), "st_reparse_tag", 0) == 0xA0000003):
                        subs.append(rel)
                    continue
                if n.startswith("._") or not e.is_file(follow_symlinks=False):
                    continue
                ext = os.path.splitext(low)[1]
                if ext in SIDE_EXT:
                    side.append(rel)
                    continue
                k = kind_of(low)
                if not k:
                    continue
                s = e.stat(follow_symlinks=False)
                if s.st_size < (12288 if ext in (".png", ".gif", ".bmp", ".webp") else 4096):      # 아이콘 같은 작은 그림
                    continue
                cloud = 1 if getattr(s, "st_file_attributes", 0) & CLOUD else 0
                out.append((rel, k, s.st_size, int(s.st_mtime), cloud))
            except OSError:
                continue
        todo += reversed(subs)
        tick(len(out))
    return out, side, failed


def source_of(rel: str, kind: str, m: dict) -> tuple[str, int]:
    """찍은 것(camera) / 받은 것(got) / 화면 캡처(shot) / 저장한 그림(saved)"""
    name = rel.rsplit("/", 1)[-1]
    cam = bool(m.get("make") or m.get("model"))
    w, h = m.get("w") or 0, m.get("h") or 0
    if m.get("shot") or (SHOT.search(name) and not cam):
        return "shot", 1
    if GOT.search("/".join(rel.split("/")[-2:])):
        return "got", 0
    if name.lower().endswith(".png") and not cam and min(w, h) >= 600 and max(w, h) / max(1, min(w, h)) >= 1.6:
        return "shot", 1
    if cam or kind == "raw" or (kind == "video" and (CAM_NAME.match(name) or name.lower().endswith((".mts", ".m2ts", ".insv")))):
        return "camera", 0
    return "saved", 0


# ---------------------------------------------------------------- 내용 비교
def quick_sig(path: str, size: int) -> bytes:
    """크기와 앞·가운데·끝 64KB. 사진과 영상에서는 이것만으로도 다른 파일이 같게 나오는 일이 사실상 없다."""
    h = hashlib.blake2b(size.to_bytes(8, "little"), digest_size=16)
    with open(vols.lp(path), "rb", buffering=0) as f:
        if size <= CHUNK * 3:
            h.update(f.read())
        else:
            for off in (0, (size - CHUNK) // 2, size - CHUNK):
                f.seek(off)
                h.update(f.read(CHUNK))
    return h.digest()


def full_sig(path: str, size: int, stop=lambda: False, tick=lambda n: None) -> bytes | None:
    h = hashlib.blake2b(size.to_bytes(8, "little"), digest_size=16)
    n = 0
    with open(vols.lp(path), "rb", buffering=0) as f:
        while b := f.read(4 << 20):
            if stop():
                return None
            h.update(b)
            n += len(b)
            tick(len(b))
    return h.digest() if n == size else None


# ---------------------------------------------------------------- 한 묶음 찾기
_EDIT = re.compile(r"^(img_)e(\d+(?: \(\d+\))?)$|^(.*?)(?:_편집|_edited|-edited)((?: \(\d+\))?)$")


def stem_key(name: str) -> tuple[str, bool]:
    s = os.path.splitext(name)[0].lower()
    m = _EDIT.match(s)
    return ((m[1] + m[2] if m[1] else m[3] + m[4]), True) if m else (s, False)


def pair_up(db: DB, vid: str, prefix: str):
    """라이브 포토(사진+영상), RAW+JPG, 아이폰에서 고친 사진을 한 묶음으로 잇는다."""
    rows = db.q("SELECT id, rel, kind, size, taken, dur, main FROM files WHERE vol=? AND gone=0 AND substr(rel,1,?)=?", (vid, len(prefix), prefix))
    groups = defaultdict(list)
    for r in rows:
        d, _, n = r[1].rpartition("/")
        key, edited = stem_key(n)
        groups[d, key].append((*r, n, edited))
    change = []
    for g in groups.values():
        mains = {r[0]: None for r in g}
        if len(g) > 1:
            pics = [r for r in g if r[2] in ("image", "heif") and r[7].lower().endswith((".heic", ".heif", ".jpg", ".jpeg"))]
            head = min((r for r in pics if not r[8]), key=lambda r: (r[2] != "heif", r[0]), default=None)
            if head is None:
                head = next((r for r in g if r[2] == "raw"), None)
            if head is not None:
                near = lambda r, s: r[4] is None or head[4] is None or abs(r[4] - head[4]) <= s  # noqa: E731
                for r in g:
                    if r[0] == head[0]:
                        continue
                    live = r[2] == "video" and r[3] < 60 << 20 and (r[5] is None or r[5] <= 6.5) and near(r, 86400)
                    raw = r[2] == "raw" and head[2] != "raw" and near(r, 3)
                    edit = r[8] and r[2] in ("image", "heif")
                    if live or raw or edit:
                        mains[r[0]] = head[0]
        change += [(m, i) for i, m in mains.items() if m != next(r[6] for r in g if r[0] == i)]
    if change:
        db.many("UPDATE files SET main=? WHERE id=?", change)


def pair_side(db: DB, vid: str, prefix: str, side: list[str]):
    """편집 정보(.AAE), 캠코더 정보(.XML), 드론의 작은 영상(.LRF) 처럼 딸린 파일을 주인에 잇는다."""
    where = {}
    for i, rel, main in db.q("SELECT id, rel, main FROM files WHERE vol=? AND gone=0 AND substr(rel,1,?)=?", (vid, len(prefix), prefix)):
        d, _, n = rel.rpartition("/")
        where.setdefault((d, stem_key(n)[0]), main or i)
        where.setdefault((d, n.lower()), main or i)                      # '사진.jpg.xmp'
    rows = []
    for rel in side:
        d, _, n = rel.rpartition("/")
        s = stem_key(n)[0]
        for k in (s, re.sub(r"m\d\d$", "", s), re.sub(r"^gl", "gx", s), re.sub(r"^gl", "gh", s), re.sub(r"^img_o", "img_", s)):
            if (d, k) in where:
                rows.append((vid, rel, where[d, k]))
                break
    with db.lock:
        db.c.execute("DELETE FROM sidecars WHERE vol=? AND substr(rel,1,?)=?", (vid, len(prefix), prefix))
        db.c.executemany("INSERT OR REPLACE INTO sidecars VALUES (?,?,?)", rows)
        db.c.commit()


# ---------------------------------------------------------------- 훑기
class Scan:
    def __init__(self, db: DB, say, stop):
        self.db, self.say, self.stop = db, say, stop        # say(단계, 한 것, 모두)

    def root(self, vid: str, base: str) -> bool:
        """폴더 하나를 훑어 기록과 맞춘다. 끝까지 했으면 True."""
        v = vols.by_id(vid)
        if not v:
            return False
        db = self.db
        self.say("walk", 0, 0)
        found, side, failed = walk(vid, v.root, base, self.stop, lambda n: self.say("walk", n, 0))
        if self.stop():
            return False
        prefix = base + "/" if base else ""
        known = {r[0]: r for r in db.q("SELECT rel, id, size, mtime, gone, head, cloud, name FROM files WHERE vol=? AND substr(rel,1,?)=?", (vid, len(prefix), prefix))}
        here = {f[0] for f in found}
        failed = tuple(d + "/" for d in failed)
        lost = [r for rel, r in known.items() if rel not in here and not r[4] and not (failed and rel.startswith(failed))]
        if base in [d[:-1] for d in failed]:                 # 폴더 자체를 열지 못했다. 사라진 것이 아니다
            return False
        new, changed, back = [], [], []
        for f in found:
            r = known.get(f[0])
            if r is None:
                new.append(f)
            elif r[2] != f[2] or abs(r[3] - f[3]) > 2 or r[6] != f[4]:
                changed.append((f, r[1]))
            elif r[4]:
                back.append(r[1])
        # 밖에서 이름이나 자리를 바꾼 파일은 같은 파일로 알아보고 분석한 것을 그대로 쓴다
        same = defaultdict(list)
        for r in lost:
            same[r[2], r[3]].append(r)
        moved = []
        for f in new[:]:
            c = same.get((f[2], f[3]))
            if c:
                r = next((x for x in c if x[7].lower() == f[0].rsplit("/", 1)[-1].lower()), c[0] if len(c) == 1 and f[2] > 200_000 else None)
                if r:
                    c.remove(r)
                    lost.remove(r)
                    new.remove(f)
                    moved.append((f[0], f[0].rsplit("/", 1)[-1], r[1]))
        with db.lock:
            c = db.c
            c.executemany("UPDATE files SET gone=1 WHERE id=?", [(r[1],) for r in lost])
            c.executemany("UPDATE files SET rel=?, name=? WHERE id=?", moved)
            c.executemany("UPDATE files SET gone=0 WHERE id=?", [(i,) for i in back])
            c.executemany("INSERT INTO files (vol, rel, name, kind, size, mtime, cloud) VALUES (?,?,?,?,?,?,?)",
                          [(vid, f[0], f[0].rsplit("/", 1)[-1], *f[1:]) for f in new])
            c.executemany("UPDATE files SET size=?, mtime=?, cloud=?, gone=0, head=0, done=0, err=NULL, qsig=NULL, full=NULL WHERE id=?",
                          [(f[2], f[3], f[4], i) for f, i in changed])
            c.commit()
        ok = self.heads(vid, v.root, prefix)
        self.say("pair", 0, 0)
        pair_up(db, vid, prefix)
        pair_side(db, vid, prefix, side)
        return ok

    def heads(self, vid: str, root: str, prefix: str) -> bool:
        db = self.db
        todo = db.q("SELECT id, rel, kind, size, mtime FROM files WHERE vol=? AND gone=0 AND cloud=0 AND head<? AND substr(rel,1,?)=? ORDER BY rel",
                    (vid, HEAD_VER, len(prefix), prefix))

        def look(r):
            i, rel, kind, size, mtime = r
            path = os.path.join(root, *rel.split("/"))
            try:
                m = meta.read(vols.lp(path), kind, size, mtime)
            except OSError as e:
                return ("off", i, str(e)) if not os.path.exists(root) else ("bad", i, str(e), rel, mtime)
            except Exception as e:  # 규격에서 벗어난 머리말. 분석할 때 그림을 풀며 다시 본다
                m = {"odd": str(e)[:80]}
            t, src, doubt = meta.settle(m, rel.rsplit("/", 1)[-1], mtime)
            where, shot = source_of(rel, kind, m)
            place = place_name(m.get("lat"), m.get("lon"))
            row = (m.get("w"), m.get("h"), m.get("dur"), m.get("make"), m.get("model"), m.get("lat"), m.get("lon"), place, t, src, doubt, where, shot, HEAD_VER, i)
            return "ok", row

        def flush(rows):
            with db.lock:
                db.c.executemany("UPDATE files SET w=?, h=?, dur=?, make=?, model=?, lat=?, lon=?, place=?, taken=?, tsrc=?, doubt=?, src=?, shot=?, head=? WHERE id=?", rows)
                db.c.commit()
            rows.clear()

        rows: list = []
        n = 0
        with ThreadPoolExecutor(3) as ex:
            for i in range(0, len(todo), 300):
                for r in ex.map(look, todo[i:i + 300]):
                    n += 1
                    if r[0] == "ok":
                        rows.append(r[1])
                    elif r[0] == "off":                      # 드라이브가 빠졌다
                        flush(rows)
                        return False
                    else:
                        t, src, doubt = meta.settle({}, r[3].rsplit("/", 1)[-1], r[4])
                        rows.append((None, None, None, None, None, None, None, None, t, src, doubt, "saved", 0, HEAD_VER, r[1]))
                    if n % 40 == 0:
                        self.say("head", n, len(todo))
                flush(rows)
                if self.stop():
                    return False
        return True

    # ------------------------------------------------------------ 똑같은 파일
    def same(self, big: bool) -> bool:
        """크기가 같은 것끼리 앞·가운데·끝을 비교하고, 그것도 같으면 처음부터 끝까지 비교한다. big: 50MB 넘는 것"""
        db, live = self.db, "gone=0 AND cloud=0"
        todo = db.q(f"SELECT id, vol, rel, size FROM files WHERE {live} AND qsig IS NULL AND size IN "
                    f"(SELECT size FROM files WHERE {live} GROUP BY size HAVING COUNT(*)>1) ORDER BY vol, rel")
        rows = []
        for k, (i, vid, rel, size) in enumerate(todo):
            if self.stop():
                break
            p = vols.full(vid, rel)
            try:
                sig = quick_sig(p, size) if p else None
            except OSError:
                sig = None
            if sig:
                rows.append((sig, CHUNK * 3, sig, i))
            if k % 20 == 0:
                self.say("same", k, len(todo))
        db.many("UPDATE files SET qsig=?, full=CASE WHEN size<=? THEN ? ELSE full END WHERE id=?", rows)
        if self.stop():
            return False
        todo = db.q(f"SELECT id, vol, rel, size FROM files WHERE {live} AND full IS NULL AND size {'>' if big else '<='} 52428800 AND qsig IN "
                    f"(SELECT qsig FROM files WHERE {live} AND qsig IS NOT NULL GROUP BY qsig HAVING COUNT(*)>1) ORDER BY size")
        total, done = sum(r[3] for r in todo), 0
        for i, vid, rel, size in todo:
            p = vols.full(vid, rel)

            def tick(n):
                nonlocal done
                done += n
                self.say("same", done >> 20, max(1, total >> 20))

            try:
                sig = full_sig(p, size, self.stop, tick) if p else None
            except OSError:
                sig = None
            if self.stop():
                return False
            if sig:
                db.run("UPDATE files SET full=? WHERE id=?", (sig, i))
        return True
