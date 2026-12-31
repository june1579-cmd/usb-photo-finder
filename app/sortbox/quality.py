"""사진이 흐린지, 어두운지 점수로 매긴다(0 나쁨 ~ 100 좋음).

흐림은 '한 번 더 흐리게 했을 때 얼마나 달라지는가'로 잰다(Crété 외, 2007). 이미 흐린 사진은 거의 달라지지 않는다.
flat 은 까닭을 담는다: 1 내용이 거의 없음, 2 어두운 쪽, 4 밝은 쪽.
배경을 일부러 흐리게 찍은 사진을 흐리다고 하지 않도록, 사진을 조각으로 나눠 가장 또렷한 곳을 기준으로 삼는다.
"""
from __future__ import annotations

import cv2
import numpy as np

TILE = 48


def _tiles(a: np.ndarray) -> np.ndarray:
    h, w = a.shape[0] // TILE * TILE, a.shape[1] // TILE * TILE
    return a[:h, :w].reshape(h // TILE, TILE, w // TILE, TILE).sum(axis=(1, 3)) / (TILE * TILE)


def _blur(f: np.ndarray, axis: int) -> float | None:
    b = cv2.blur(f, (9, 1) if axis else (1, 9))
    d, e = np.abs(np.diff(f, axis=axis)), np.abs(np.diff(b, axis=axis))
    have, lost = _tiles(d), _tiles(np.maximum(0, d - e))
    ok = have > 1.6
    if ok.sum() < max(3, ok.size * 0.02):
        return None
    return float(np.percentile(1 - lost[ok] / have[ok], 15))


def score(rgb: np.ndarray) -> dict:
    g = cv2.cvtColor(rgb, cv2.COLOR_RGB2GRAY)
    s = 1024 / max(g.shape)
    if s < 1:
        g = cv2.resize(g, None, fx=s, fy=s, interpolation=cv2.INTER_AREA)
    f = cv2.GaussianBlur(g, (3, 3), 0.7).astype(np.float32)
    lo, mid, hi = np.percentile(f, (5, 50, 95))
    dark, glare = max(0.0, (hi - 18) / 82 * 100), max(0.0, (250 - lo) / 45 * 100)
    light = min(100.0, dark, glare)
    blur = [b for b in (_blur(f, 0), _blur(f, 1)) if b is not None] if min(g.shape) >= TILE * 3 else []
    flat = not blur and hi - lo < 40
    focus = 100.0 if not blur else float(np.clip((0.86 - max(blur)) / (0.86 - 0.45) * 100, 0, 100))
    lap = cv2.Laplacian(f, cv2.CV_32F)
    t = np.sort(_tiles(lap * lap).ravel()) if min(g.shape) >= TILE else np.array([0.0])
    return {"focus": round(focus, 1), "light": round(light, 1), "flat": int(flat) | (0 if light >= 100 else 2 if dark <= glare else 4), "sharp": float(t[-max(1, len(t) // 5):].mean()), "blur": max(blur) if blur else None}
