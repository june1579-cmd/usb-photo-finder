"""폴더 분석: 날짜·위치·얼굴·AI 특징·썸네일을 구해 library 에 저장 (중간에 멈춰도 이어서 가능)."""
from __future__ import annotations

import io
import os
import re
import threading
import time
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from datetime import datetime
from typing import Callable

import numpy as np
from PIL import Image, ImageOps

from . import media
from .cache import FeatureCache
from .hashing import hashes_of, trim_borders
from .library import Library
from .places import place_name

ANALYZE_MAX = 1280

# 파일 이름 속 날짜 (카톡·스크린샷 등 EXIF 가 없는 사진)
_NAME_DT = [
    re.compile(r"(20\d\d|19\d\d)[-_.]?(0[1-9]|1[0-2])[-_.]?(0[1-9]|[12]\d|3[01])[ _T-]?([01]\d|2[0-3])[-_.:]?([0-5]\d)[-_.:]?([0-5]\d)"),
    re.compile(r"(20\d\d|19\d\d)[-_.](0[1-9]|1[0-2])[-_.](0[1-9]|[12]\d|3[01])"),
    re.compile(r"(?<!\d)(20\d\d)(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])(?!\d)"),
]
_SHOT_NAME = re.compile(r"screenshot|screen ?shot|스크린샷|캡처|capture|snip", re.I)


def _exif_dt(s):
    try:
        s = s.strip().replace("\x00", "")
        return datetime.strptime(s[:19], "%Y:%m:%d %H:%M:%S").timestamp()
    except Exception:
        return None


def _rat(v):
    try:
        return float(v[0]) / float(v[1]) if isinstance(v, tuple) else float(v)
    except Exception:
        return None


def _gps(gps: dict):
    try:
        lat = gps.get(2)
        lon = gps.get(4)
        if not lat or not lon:
            return None, None
        la = _rat(lat[0]) + _rat(lat[1]) / 60 + _rat(lat[2]) / 3600
        lo = _rat(lon[0]) + _rat(lon[1]) / 60 + _rat(lon[2]) / 3600
        if str(gps.get(1, "N")).upper().startswith("S"):
            la = -la
        if str(gps.get(3, "E")).upper().startswith("W"):
            lo = -lo
        if abs(la) < 1e-6 and abs(lo) < 1e-6:
            return None, None
        return la, lo
    except Exception:
        return None, None


def exif_meta(im: Image.Image) -> dict:
    out = {}
    try:
        ex = im.getexif()
    except Exception:
        return out
    if not ex:
        return out
    try:
        sub = ex.get_ifd(0x8769)
    except Exception:
        sub = {}
    t = None
    for tag in (0x9003, 0x9004):
        if sub.get(tag):
            t = _exif_dt(str(sub.get(tag)))
            if t:
                break
    if not t and ex.get(0x0132):
        t = _exif_dt(str(ex.get(0x0132)))
    if t:
        out["taken"], out["taken_src"] = t, "exif"
    try:
        la, lo = _gps(ex.get_ifd(0x8825))
        if la is not None:
            out["lat"], out["lon"] = la, lo
    except Exception:
        pass
    out["camera"] = bool(ex.get(0x010F) or ex.get(0x0110))
    out["orient"] = ex.get(0x0112, 1)
    return out


def name_date(name: str):
    for rx in _NAME_DT:
        m = rx.search(name)
        if m:
            g = [int(x) for x in m.groups()]
            try:
                return datetime(*g).timestamp()
            except ValueError:
                continue
    return None


def _iso6709(s: str):
    m = re.match(r"([+-]\d+\.?\d*)([+-]\d+\.?\d*)", s or "")
    return (float(m.group(1)), float(m.group(2))) if m else (None, None)


def load_for_analysis(path: str, kind: str):
    """(PIL 이미지 긴 변 ≤1280, 메타 dict)"""
    meta: dict = {}
    if kind in ("image", "heif"):
        with Image.open(path) as im:
            w, h = im.size
            meta.update(exif_meta(im))
            if im.format == "JPEG":
                im.draft("RGB", (ANALYZE_MAX, ANALYZE_MAX))
            im.load()
            img = media._shrink(im, ANALYZE_MAX)
        img = media.apply_orientation(img, meta.get("orient", 1))
        if meta.get("orient", 1) in (5, 6, 7, 8):
            w, h = h, w
        meta["w"], meta["h"] = w, h
        meta["fmt"] = os.path.splitext(path)[1].lower()
    elif kind == "raw":
        import rawpy

        with rawpy.imread(path) as raw:
            meta["w"], meta["h"] = raw.sizes.width, raw.sizes.height
            try:
                th = raw.extract_thumb()
            except Exception:
                th = None
            if th is not None and th.format == rawpy.ThumbFormat.JPEG:
                im = Image.open(io.BytesIO(th.data))
                meta.update(exif_meta(im))
                img = media.apply_orientation(media._shrink(im, ANALYZE_MAX), meta.get("orient", 1))
            else:
                img = media.load_raw(path, ANALYZE_MAX).previews[0].image
        meta["camera"] = True
    elif kind == "video":
        import av

        with av.open(path) as c:
            md = {k.lower(): v for k, v in (c.metadata or {}).items()}
            vs = next((s for s in c.streams if s.type == "video"), None)
            if vs is not None:
                md.update({k.lower(): v for k, v in (vs.metadata or {}).items() if k.lower() not in md})
            ct = md.get("creation_time") or md.get("com.apple.quicktime.creationdate")
            if ct:
                try:
                    meta["taken"] = datetime.fromisoformat(ct.replace("Z", "+00:00")).timestamp()
                    meta["taken_src"] = "video"
                except Exception:
                    pass
            loc = md.get("location") or md.get("com.apple.quicktime.location.iso6709")
            la, lo = _iso6709(loc) if loc else (None, None)
            if la is not None:
                meta["lat"], meta["lon"] = la, lo
        L = media.load_video(path, 3, ANALYZE_MAX)
        if not L.previews:
            raise ValueError("동영상 장면을 읽지 못함")
        img = L.previews[len(L.previews) // 2].image
        meta["w"], meta["h"] = L.width, L.height
        meta["camera"] = True
    else:
        raise ValueError(kind)
    return img, meta


class Analyzer:
    def __init__(self, folder: str, lib: Library, do_faces: bool = True, workers: int = 4,
                 kinds=("image", "heif", "raw", "video"),
                 on_progress: Callable[[str, int, int, dict], None] | None = None,
                 on_log: Callable[[str], None] | None = None):
        self.folder = folder
        self.lib = lib
        self.do_faces = do_faces
        self.workers = workers
        self.kinds = set(kinds)
        self.on_progress = on_progress or (lambda *a: None)
        self.on_log = on_log or (lambda s: None)
        self.cancel = threading.Event()
        self.stats = dict(files=0, done=0, skipped=0, new=0, errors=0, faces=0)
        self.limit_image, self.limit_video = 120, 240   # 한 파일에 허용하는 최대 시간(초)
        self._running: dict[str, float] = {}             # 실제로 읽기 시작한 시각

    def _timed(self, entry):
        self._running[entry[0]] = time.time()
        try:
            return self._work(entry)
        finally:
            self._running.pop(entry[0], None)

    def _work(self, entry):
        path, kind, size, mtime = entry
        img, meta = load_for_analysis(path, kind)
        info = {k: meta.get(k) for k in ("taken", "taken_src", "lat", "lon", "w", "h")}
        if not info.get("taken"):
            t = name_date(os.path.basename(path))
            info["taken"], info["taken_src"] = (t, "name") if t else (float(mtime), "mtime")
        info["place"] = place_name(info.get("lat"), info.get("lon"))
        name = os.path.basename(path)
        ar = max(img.width, img.height) / max(1, min(img.width, img.height))
        info["shot"] = int(bool(_SHOT_NAME.search(name)) or
                           (meta.get("fmt") == ".png" and not meta.get("camera") and ar >= 1.6))
        faces = None
        if self.do_faces:
            from . import faces as F

            faces = F.detect(img)
            info["nfaces"] = len(faces)
            info["npeople"] = F.count_people(faces)
            info["main_face"] = max((f.box[2] for f in faces), default=0.0)
        g = np.asarray(img.convert("L").resize((min(512, img.width), min(512, img.height))), dtype=np.float32)
        info["sharp"] = float(np.var(np.diff(g, axis=0)) + np.var(np.diff(g, axis=1)))
        tr = trim_borders(img)
        hashes = [hashes_of(tr)]
        tensor = self._pre(tr)
        th = img.copy()
        th.thumbnail((256, 256))
        b = io.BytesIO()
        th.save(b, "JPEG", quality=78)
        info["thumb"] = b.getvalue()
        return entry, info, faces, tensor, hashes

    def run(self):
        from .clipmodel import ClipEmbedder, preprocess

        t0 = time.time()
        self._pre = preprocess
        clip = ClipEmbedder()
        self.on_progress("walk", 0, 0, self.stats)
        files = media.walk_media([self.folder], self.kinds, 2048, self.cancel,
                                 lambda n: self.on_progress("walk", n, 0, self.stats))
        self.stats["files"] = len(files)
        todo = []
        for e in files:
            _, ok = self.lib.status(e[0], e[2], e[3], self.do_faces)
            if ok:
                self.stats["skipped"] += 1
            else:
                todo.append(e)
        self.stats["done"] = self.stats["skipped"]
        self.on_log(f"사진 {len(files):,}개 중 새로 분석할 것 {len(todo):,}개")
        cache = FeatureCache()
        pending = []
        last = 0.0
        last_flush = [time.time()]

        def flush(force=False):
            if not pending:
                return
            if len(pending) < 24 and not force and time.time() - last_flush[0] < 5:
                return
            E = clip.embed([p[3] for p in pending])
            for (entry, info, faces, _, hashes), e in zip(pending, E):
                path, kind, size, mtime = entry
                info["emb"] = e
                self.lib.upsert_photo(path, size, mtime, kind, info, faces)
                if kind != "video":  # 동영상은 검색 때 여러 장면을 보므로 검색 기억에 넣지 않음
                    cache.put(path, size, mtime, kind, "full", info.get("w") or 0, info.get("h") or 0,
                              None, hashes, e[None, :])
                self.stats["new"] += 1
                self.stats["faces"] += len(faces or [])
            self.lib.commit()
            cache.commit()
            pending.clear()
            last_flush[0] = time.time()

        def give_up(entry, reason):
            path, kind, size, mtime = entry
            self.stats["errors"] += 1
            self.stats["done"] += 1
            try:
                self.lib.mark_skipped(path, size, mtime, reason)
            except Exception:
                pass
            self.on_log(f"건너뜀: {os.path.basename(path)} ({reason})")

        # 멈춘 파일이 있어도 계속 진행하도록 여유 스레드를 둔다 (멈춘 스레드는 버리고 넘어감)
        spare = 8
        ex = ThreadPoolExecutor(max_workers=self.workers + spare)
        started = {}
        stuck = 0
        it = iter(todo)
        inflight = set()
        exhausted = False
        try:
            while not self.cancel.is_set():
                if stuck >= spare:
                    self.on_log("멈추는 파일이 너무 많아 분석을 중단했습니다. 프로그램을 다시 켜고 [분석 시작] 을 누르면 그 파일들은 건너뜁니다.")
                    break
                while not exhausted and len(inflight) < self.workers * 3:
                    try:
                        e = next(it)
                    except StopIteration:
                        exhausted = True
                        break
                    f = ex.submit(self._timed, e)
                    inflight.add(f)
                    started[f] = (e, time.time())
                if not inflight:
                    break
                done, inflight = wait(inflight, timeout=0.5, return_when=FIRST_COMPLETED)
                for f in done:
                    entry, _t = started.pop(f, (None, 0))
                    try:
                        pending.append(f.result())
                        self.stats["done"] += 1
                    except Exception as err:
                        if entry:
                            give_up(entry, f"읽기 실패: {err}"[:200])
                # 감시: 한 파일이 너무 오래 걸리면 건너뜀 (다음 분석에서도 다시 시도하지 않음)
                now = time.time()
                for f in list(inflight):
                    entry, _ = started[f]
                    t1 = self._running.get(entry[0])
                    limit = self.limit_video if entry[1] == "video" else self.limit_image
                    if t1 is not None and now - t1 > limit:
                        inflight.discard(f)
                        started.pop(f, None)
                        self._running.pop(entry[0], None)
                        stuck += 1
                        give_up(entry, f"{limit}초 넘게 걸려 건너뜀")
                flush(force=exhausted and not inflight)
                if time.time() - last > 0.3:
                    last = time.time()
                    self.on_progress("analyze", self.stats["done"], len(files), self.stats)
        finally:
            for f in inflight:
                f.cancel()
            ex.shutdown(wait=False, cancel_futures=True)
        flush(force=True)
        cache.close()
        self.stats["seconds"] = round(time.time() - t0, 1)
        self.on_progress("done", self.stats["done"], len(files), self.stats)
        return self.stats
