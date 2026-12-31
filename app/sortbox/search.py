"""사진 한 장으로 찾기: 같은 사진(축소본, 캡처, 잘라 낸 것, 좌우 반전)과 비슷한 사진, 영상 속 장면까지."""
from __future__ import annotations

import io
import os
import threading

import numpy as np
from PIL import Image

from . import vols
from .brain import Brain, F
from .db import DB


class Search:
    def __init__(self, db: DB, brain: Brain):
        self.db, self.brain = db, brain
        self.n = 0
        self.state: dict = {"n": 0, "run": False, "same": [], "like": [], "done": 0, "total": 0}
        self.pic: Image.Image | None = None

    def start(self, img: Image.Image, skip: int = 0):
        self.n += 1
        self.pic = img
        self.state = {"n": self.n, "run": True, "same": [], "like": [], "done": 0, "total": 0, "error": ""}
        threading.Thread(target=self._run, args=(self.n, img, skip), daemon=True).start()

    def _run(self, n: int, img: Image.Image, skip: int):
        s = self.state
        try:
            self._find(n, img, skip, s)
        except Exception as e:
            s["error"] = f"{type(e).__name__}: {e}"[:200]
            raise
        finally:
            s["run"] = False

    def _find(self, n, img, skip, s):
        from .clipmodel import ClipEmbedder, preprocess, preprocess_pad
        from .hashing import hamming, hashes_of, query_hash_variants, trim_borders
        from .matcher import QueryFeatures, verify_any

        img = img.convert("RGB")
        img.thumbnail((1600, 1600))
        tr = trim_borders(img)
        qh = query_hash_variants(img)
        Q = ClipEmbedder().embed([preprocess(img), preprocess(tr), preprocess_pad(tr)])
        by = self.brain.by
        E, row = self.brain.emb()
        ids = np.array(list(row), np.int64)
        best: dict[int, tuple[float, int, float | None]] = {}      # 번호 → (비슷함, 지문 거리, 영상 시각)
        mask = (1 << 64) - 1
        if len(ids):
            sim = (Q @ E.T).max(0)
            fs = [by.get(int(i)) for i in ids]
            ph = np.array([(f.ph or 0) & mask if f else 0 for f in fs], np.uint64)
            d = np.min([np.bitwise_count(ph ^ np.uint64(a)) for a, _, _ in qh], axis=0)
            for i, f, a, b in zip(ids, fs, sim, d):
                if f and (a >= 0.70 or b <= 18):
                    best[int(i)] = (float(a), int(b), None)
        fr = self.db.q("SELECT file_id, t, ph, emb FROM frames")
        if fr:
            X = np.frombuffer(b"".join(r[3] for r in fr), np.float16).astype(np.float32).reshape(-1, 512)
            sim = (Q @ X.T).max(0)
            for r, a in zip(fr, sim):
                b = min(hamming(r[2] & mask, q[0]) for q in qh)
                if r[0] in by and (a >= 0.74 or b <= 14) and (r[0] not in best or a > best[r[0]][0] or best[r[0]][2] is None):
                    best[r[0]] = (float(a), b, r[1])
        best.pop(skip, None)
        order = sorted(best, key=lambda i: (best[i][1] > 10, -best[i][0]))
        look = [i for i in order if best[i][1] <= 18 or best[i][0] >= 0.76][:160]
        s["total"] = len(look)
        feat = QueryFeatures(tr)
        for i in look:
            if self.n != n:
                return
            f, (a, b, t) = by[i], best[i]
            pic = self._big(f, t)
            s["done"] += 1
            if pic is None:
                continue
            v = verify_any(feat, pic, try_mirror=a >= 0.8 or b <= 14)
            ph, _ = hashes_of(pic)
            near, tag = min((hamming(ph, q[0]), q[2]) for q in qh)
            label, score = "", 0.0
            if near <= 8 and (v["inliers"] >= 15 or v["ncc"] >= 0.8 or b <= 6):
                label, score = {"mirror": "좌우 반전", "rot": "돌린 것"}.get(tag, "같은 사진"), 99 - near
            elif v["inliers"] >= 18 and v["ncc"] >= 0.86 and v["overlap"] >= 0.10:
                c, o = v["cand_cover"], v["overlap"]
                label = "좌우 반전" if v.get("mirrored") else "같은 사진" if c > 0.9 and o > 0.9 else "찾는 화면에 든 사진" if c > 0.9 else "이 사진의 일부" if o > 0.9 else "일부가 겹침"
                score = 90 + min(9, v["inliers"] / 30)
            if label:
                s["same"].append({"id": i, "label": label, "score": score, "t": t})
                s["same"].sort(key=lambda r: -r["score"])
            elif a >= 0.80 or (v["inliers"] >= 40 and v["ncc"] >= 0.5):
                s["like"].append({"id": i, "label": "같은 장면" if v["inliers"] >= 40 and v["ncc"] >= 0.5 else "", "score": a * 100, "t": t})
                s["like"].sort(key=lambda r: -r["score"])
        got = {r["id"] for r in s["same"] + s["like"]} | set(look)
        more = [i for i in order if i not in got and best[i][0] >= 0.82][:240]
        s["like"] = sorted(s["like"] + [{"id": i, "label": "", "score": best[i][0] * 100, "t": best[i][2]} for i in more], key=lambda r: -r["score"])

    def _big(self, f: F, t) -> Image.Image | None:
        from . import media

        p = vols.full(f.vol, f.rel)
        try:
            if p and os.path.exists(vols.lp(p)):
                return media.load_for_verify(vols.lp(p), f.kind, t)
        except Exception:
            pass
        r = self.db.one("SELECT jpg FROM thumbs WHERE id=?", (f.id,))
        return Image.open(io.BytesIO(r[0])).convert("RGB") if r else None
