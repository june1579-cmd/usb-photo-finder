"""검색 엔진: 찾기 버튼을 누르면 그때 드라이브를 훑으며 같은/비슷한 사진을 찾는다."""
from __future__ import annotations

import hashlib
import os
import threading
import time
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from dataclasses import dataclass, field
from typing import Callable

import numpy as np
from PIL import Image

from . import media
from .cache import FeatureCache
from .hashing import hamming, hashes_of, query_hash_variants, trim_borders

SKIP_DIRS = {"$recycle.bin", "system volume information", "recycler", ".trashes", ".spotlight-v100",
             ".fseventsd", ".temporaryitems", "found.000", "$windows.~bt", "$windows.~ws"}

SAME, SIMILAR = "same", "similar"


@dataclass
class SearchOptions:
    roots: list[str]
    find_similar: bool = True          # AI 로 내용이 비슷한 사진까지
    sim_threshold: float = 0.82        # 비슷한 사진 기준 (0.70~0.95)
    include_images: bool = True
    include_heif: bool = True
    include_raw: bool = True
    include_video: bool = True
    use_cache: bool = True             # 계산한 지문을 기억해 다음 검색을 빠르게
    workers: int = 4                   # USB HDD 는 4 정도가 적당
    video_frames: int = 8
    max_verify: int = 500              # 원본으로 다시 확인할 최대 개수
    min_bytes: int = 2048


@dataclass
class Result:
    path: str
    kind: str
    category: str                  # same / similar
    label: str                     # 사람이 읽는 설명
    score: float                   # 0~100 (높을수록 비슷)
    size: int
    mtime: float
    clip: float | None = None
    hdist: int | None = None
    t: float | None = None         # 동영상 장면 시간
    verified: bool = False
    width: int = 0
    height: int = 0
    thumb: Image.Image | None = None


@dataclass
class _Item:
    path: str
    kind: str
    size: int
    mtime: int
    src: str = "full"
    w: int = 0
    h: int = 0
    times: list | None = None
    hashes: list = field(default_factory=list)
    tensors: list | None = None
    emb: np.ndarray | None = None
    thumb: Image.Image | None = None
    cached: bool = False


class Searcher:
    def __init__(
        self,
        query: Image.Image,
        opts: SearchOptions,
        query_path: str | None = None,
        on_progress: Callable[[str, int, int, dict], None] | None = None,
        on_result: Callable[[Result], None] | None = None,
        on_remove: Callable[[str], None] | None = None,
        on_log: Callable[[str], None] | None = None,
    ):
        self.query = query.convert("RGB")
        self.opts = opts
        self.query_path = query_path
        self.on_progress = on_progress or (lambda *a: None)
        self.on_result = on_result or (lambda r: None)
        self.on_remove = on_remove or (lambda p: None)
        self.on_log = on_log or (lambda s: None)
        self.cancel = threading.Event()
        self.stats = dict(files=0, done=0, same=0, similar=0, errors=0, cached=0, verified=0)
        self.results: dict[str, Result] = {}

    # ------------------------------------------------------------------ 준비
    def _prepare_query(self):
        self.q_hashes = query_hash_variants(self.query)
        self.q_emb = None
        self.clip = None
        if self.opts.find_similar:
            from .clipmodel import ClipEmbedder, preprocess, preprocess_pad

            self.clip = ClipEmbedder()
            self._pre = preprocess
            tr = trim_borders(self.query)
            qs = [preprocess(self.query), preprocess(tr), preprocess_pad(tr)]
            self.q_emb = self.clip.embed(qs)
        from .matcher import QueryFeatures

        self.q_feat = QueryFeatures(trim_borders(self.query))
        self.q_md5 = None
        self.q_size = None
        if self.query_path and os.path.isfile(self.query_path):
            self.q_size = os.path.getsize(self.query_path)

    def _wanted_kinds(self):
        o = self.opts
        k = set()
        if o.include_images:
            k.add("image")
        if o.include_heif:
            k.add("heif")
        if o.include_raw:
            k.add("raw")
        if o.include_video:
            k.add("video")
        return k

    # ------------------------------------------------------------------ 파일 목록
    def _walk(self):
        kinds = self._wanted_kinds()
        out = []
        stack = list(self.opts.roots)
        last = time.time()
        while stack:
            if self.cancel.is_set():
                break
            d = stack.pop()
            try:
                with os.scandir(d) as it:
                    entries = sorted(it, key=lambda e: e.name.lower())
            except (PermissionError, FileNotFoundError, OSError):
                continue
            subdirs = []
            for e in entries:
                try:
                    if e.is_dir(follow_symlinks=False):
                        n = e.name.lower()
                        if n in SKIP_DIRS or n.startswith("."):
                            continue
                        subdirs.append(e.path)
                    elif e.is_file(follow_symlinks=False):
                        if e.name.startswith("._"):
                            continue
                        k = media.kind_of(e.name)
                        if k in kinds:
                            st = e.stat()
                            if st.st_size >= self.opts.min_bytes:
                                out.append((e.path, k, st.st_size, int(st.st_mtime)))
                except OSError:
                    continue
            stack.extend(reversed(subdirs))
            if time.time() - last > 0.3:
                last = time.time()
                self.on_progress("walk", len(out), 0, self.stats)
        return out

    # ------------------------------------------------------------------ 파일 하나 처리 (작업 스레드)
    def _process(self, entry, cache: FeatureCache) -> _Item:
        path, kind, size, mtime = entry
        it = _Item(path, kind, size, mtime)
        c = cache.get(path, size, mtime)
        if c and (not self.opts.find_similar or c["emb"] is not None):
            it.src, it.w, it.h = c["src"], c["w"], c["h"]
            it.times = list(c["times"]) if c["times"] is not None else None
            it.hashes, it.emb, it.cached = c["hashes"], c["emb"], True
            return it
        loaded = media.load_for_search(path, kind, fast=True, video_frames=self.opts.video_frames)
        prev = loaded.previews
        if kind == "video":
            seen, uniq = set(), []
            for p in prev:
                key = round(p.t or 0, 1)
                if key not in seen:
                    seen.add(key)
                    uniq.append(p)
            prev = uniq
        if not prev:
            raise ValueError("읽을 수 있는 장면이 없음")
        it.src, it.w, it.h = loaded.source, loaded.width, loaded.height
        it.times = [p.t or 0.0 for p in prev] if kind == "video" else None
        trimmed = [trim_borders(p.image) for p in prev]
        it.hashes = [hashes_of(t) for t in trimmed]
        if self.opts.find_similar:
            it.tensors = [self._pre(t) for t in trimmed]
        th = prev[0].image.copy()
        th.thumbnail((220, 220))
        it.thumb = th
        return it

    # ------------------------------------------------------------------ 점수
    def _hash_dist(self, hashes):
        best = (99, 99, 0)
        for i, (ph, dh) in enumerate(hashes):
            for qp, qd, _ in self.q_hashes:
                hp = hamming(ph, qp)
                if hp < best[0] or (hp == best[0] and hamming(dh, qd) < best[1]):
                    best = (hp, hamming(dh, qd), i)
        return best

    def _score(self, it: _Item):
        hp, hd, hi = self._hash_dist(it.hashes)
        sim, si = None, 0
        if self.q_emb is not None and it.emb is not None:
            s = self.q_emb @ it.emb.T  # (q, frames)
            flat = int(np.argmax(s))
            sim = float(s.flat[flat])
            si = flat % s.shape[1]
        thr = self.opts.sim_threshold
        strong = hp <= 6 or (hp <= 10 and hd <= 14)
        if strong:
            cat = SAME
        elif sim is not None and sim >= thr:
            cat = SIMILAR
        else:
            cat = None
        # 원본으로 다시 확인할 후보인가
        need_verify = strong or hp <= 18 or (sim is not None and sim >= min(thr, 0.86) - 0.12)
        frame = hi if strong or sim is None else si
        t = it.times[frame] if it.times else None
        return cat, need_verify, hp, sim, t

    def _make_result(self, it, cat, hp, sim, t, label=None, verified=False, score=None):
        if score is None:
            score = max(0.0, 100 - hp * 2.5) if cat == SAME else (sim or 0) * 100
        if label is None:
            label = "같은 사진" if cat == SAME else "비슷한 사진"
        return Result(it.path, it.kind, cat, label, round(score, 1), it.size, it.mtime, sim, hp, t, verified,
                      it.w, it.h, it.thumb)

    # ------------------------------------------------------------------ 실행
    def run(self):
        t0 = time.time()
        self.on_progress("prepare", 0, 0, self.stats)
        self._prepare_query()
        self.on_progress("walk", 0, 0, self.stats)
        files = self._walk()
        self.stats["files"] = len(files)
        self.on_log(f"검색 대상 {len(files):,}개 파일")
        cache = FeatureCache(enabled=self.opts.use_cache)
        verify_q: list[tuple[float, _Item, float | None, int, float | None]] = []
        pending_emb: list[_Item] = []
        last_emit = 0.0

        def finish(it: _Item):
            nonlocal last_emit
            cat, need_verify, hp, sim, t = self._score(it)
            if not it.cached:
                cache.put(it.path, it.size, it.mtime, it.kind, it.src, it.w, it.h, it.times, it.hashes, it.emb)
            else:
                self.stats["cached"] += 1
            if cat:
                r = self._make_result(it, cat, hp, sim, t)
                self.results[it.path] = r
                self.stats[cat] += 1
                self.on_result(r)
            if need_verify:
                pri = (1000 - hp) if hp <= 10 else (sim or 0) * 100 + max(0, 18 - hp)
                verify_q.append((pri, it, sim, hp, t))
            self.stats["done"] += 1

        def flush_emb(force=False):
            n = sum(len(i.tensors) for i in pending_emb)
            if not pending_emb or (n < 32 and not force):
                return
            allt = [x for i in pending_emb for x in i.tensors]
            e = self.clip.embed(allt)
            k = 0
            for i in pending_emb:
                m = len(i.tensors)
                i.emb = e[k:k + m]
                k += m
                i.tensors = None
                finish(i)
            pending_emb.clear()

        with ThreadPoolExecutor(max_workers=max(1, self.opts.workers)) as ex:
            inflight = set()
            fit = iter(files)
            exhausted = False
            while not self.cancel.is_set():
                while not exhausted and len(inflight) < self.opts.workers * 6:
                    try:
                        e = next(fit)
                    except StopIteration:
                        exhausted = True
                        break
                    inflight.add(ex.submit(self._process, e, cache))
                if not inflight:
                    break
                done, inflight = wait(inflight, timeout=0.5, return_when=FIRST_COMPLETED)
                for fut in done:
                    try:
                        it = fut.result()
                    except Exception as err:  # 손상 파일 등
                        self.stats["errors"] += 1
                        self.stats["done"] += 1
                        continue
                    if it.emb is None and it.tensors:
                        pending_emb.append(it)
                    else:
                        finish(it)
                flush_emb(force=exhausted and not inflight)
                if time.time() - last_emit > 0.25:
                    last_emit = time.time()
                    self.on_progress("scan", self.stats["done"], len(files), self.stats)
            if self.cancel.is_set():
                for f in inflight:
                    f.cancel()
            else:
                flush_emb(force=True)
        cache.commit()
        self.on_progress("scan", self.stats["done"], len(files), self.stats)

        # ------------------------------------------------------------ 2차 확인
        if not self.cancel.is_set():
            verify_q.sort(key=lambda x: -x[0])
            todo = verify_q[: self.opts.max_verify]
            self._verify_all(todo)
        cache.close()
        self.stats["seconds"] = round(time.time() - t0, 1)
        self.on_progress("done", self.stats["done"], self.stats["files"], self.stats)
        return sorted(self.results.values(), key=lambda r: (r.category != SAME, -r.score))

    def _file_md5(self, path):
        h = hashlib.md5()
        with open(path, "rb") as f:
            for chunk in iter(lambda: f.read(1 << 20), b""):
                h.update(chunk)
        return h.hexdigest()

    def _verify_one(self, item):
        _, it, sim, hp, t = item
        img = media.load_for_verify(it.path, it.kind, t)
        if img is None:
            return it, None
        from .matcher import verify_any

        ph, dh = hashes_of(img)
        fhp, ftag = min((hamming(ph, q[0]), q[2]) for q in self.q_hashes)
        v = verify_any(self.q_feat, img, try_mirror=(sim or 0) >= 0.8 or fhp <= 14)
        exact = False
        if self.q_size is not None and it.size == self.q_size and it.kind != "video":
            if self.q_md5 is None:
                self.q_md5 = self._file_md5(self.query_path)
            exact = self._file_md5(it.path) == self.q_md5
        if it.thumb is None:
            th = img.copy()
            th.thumbnail((220, 220))
            it.thumb = th
        return it, dict(fhp=fhp, ftag=ftag, v=v, exact=exact, sim=sim, hp=hp, t=t, img_w=img.width, img_h=img.height)

    def _verify_all(self, todo):
        total = len(todo)
        self.on_log(f"후보 {total}개를 원본으로 다시 확인합니다")
        thr = self.opts.sim_threshold
        done_n = 0
        with ThreadPoolExecutor(max_workers=max(1, self.opts.workers)) as ex:
            futs = [ex.submit(self._verify_one, x) for x in todo]
            for fut in futs:
                if self.cancel.is_set():
                    for f in futs:
                        f.cancel()
                    break
                try:
                    it, info = fut.result()
                except Exception:
                    self.stats["errors"] += 1
                    done_n += 1
                    continue
                done_n += 1
                self.stats["verified"] = done_n
                self.on_progress("verify", done_n, total, self.stats)
                if info is None:
                    continue
                v, fhp, sim, t = info["v"], info["fhp"], info["sim"], info["t"]
                inl, ncc, ov = v["inliers"], v["ncc"], v["overlap"]
                cat, label, score = None, None, None
                if info["exact"]:
                    cat, label, score = SAME, "같은 사진 · 똑같은 파일(사본)", 100.0
                elif fhp <= 8 and (inl >= 15 or ncc >= 0.8 or info["hp"] <= 6):
                    how = {"mirror": "좌우 반전", "rot": "회전됨"}.get(info["ftag"], "크기/압축/보정 차이")
                    cat, label, score = SAME, f"같은 사진 · {how}", 99 - fhp
                elif inl >= 18 and ncc >= 0.86 and ov >= 0.10:
                    cc = v["cand_cover"]
                    if v.get("mirrored"):
                        part = "좌우 반전"
                    elif cc > 0.9 and ov > 0.9:
                        part = "크기/압축/보정 차이"
                    elif cc > 0.9:
                        part = "질문 화면 속 사진과 일치"
                    elif ov > 0.9:
                        part = "질문 이미지는 이 사진의 일부(확대/잘림)"
                    else:
                        part = "일부만 겹침(잘린 사진)"
                    cat, label, score = SAME, f"같은 사진 · {part}", 90 + min(9, inl / 30)
                elif sim is not None and (sim >= thr or (inl >= 40 and ncc >= 0.5)):
                    scene = " · 같은 장면" if (inl >= 40 and ncc >= 0.5) else ""
                    cat, label, score = SIMILAR, f"비슷한 사진{scene}", sim * 100
                if it.kind == "video" and cat:
                    label = label.replace("사진", "장면", 1) + (f" ({_fmt_t(t)})" if t is not None else "")
                old = self.results.get(it.path)
                if cat is None:
                    if old is not None:
                        self.stats[old.category] -= 1
                        del self.results[it.path]
                        self.on_remove(it.path)
                    continue
                r = self._make_result(it, cat, info["hp"], sim, t, label, True, score)
                r.hdist = fhp
                if old is not None:
                    self.stats[old.category] -= 1
                self.stats[cat] += 1
                self.results[it.path] = r
                self.on_result(r)


def _fmt_t(t):
    t = int(t or 0)
    return f"{t // 60}:{t % 60:02d}"
