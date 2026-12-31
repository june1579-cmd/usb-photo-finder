"""지각 해시(pHash, dHash) — 크기 변경·압축·스크린샷에도 거의 같은 값이 나오는 '사진 지문'."""
from __future__ import annotations

import numpy as np
from PIL import Image


def _dct_matrix(n: int) -> np.ndarray:
    k = np.arange(n)
    m = np.cos(np.pi * (2 * k[None, :] + 1) * k[:, None] / (2 * n))
    m[0] *= 1 / np.sqrt(2)
    return m * np.sqrt(2 / n)


_D32 = _dct_matrix(32)
_BITS = (1 << np.arange(63, -1, -1, dtype=np.uint64)).astype(np.uint64)


def _pack(bits: np.ndarray) -> int:
    return int((bits.flatten().astype(np.uint64) * _BITS).sum())


def phash(gray: Image.Image) -> int:
    a = np.asarray(gray.resize((32, 32), Image.LANCZOS), dtype=np.float64)
    d = _D32 @ a @ _D32.T
    low = d[:8, :8].flatten()
    med = np.median(low[1:])
    return _pack(low > med)


def dhash(gray: Image.Image) -> int:
    a = np.asarray(gray.resize((9, 8), Image.LANCZOS), dtype=np.int16)
    return _pack(a[:, 1:] > a[:, :-1])


def hamming(a: int, b: int) -> int:
    return (a ^ b).bit_count()


def trim_borders(img: Image.Image, tol: int = 18) -> Image.Image:
    """스크린샷/뷰어의 단색 여백(검정·흰색 띠)을 잘라낸다."""
    small = img.convert("L")
    s = 1.0
    if max(small.size) > 400:
        s = 400 / max(small.size)
        small = small.resize((max(1, int(small.width * s)), max(1, int(small.height * s))), Image.BILINEAR)
    a = np.asarray(small, dtype=np.int16)
    h, w = a.shape
    corners = [a[0, 0], a[0, -1], a[-1, 0], a[-1, -1]]
    bg = int(np.median(corners))
    diff = np.abs(a - bg) > tol
    rows = diff.sum(axis=1) > max(2, w * 0.02)
    cols = diff.sum(axis=0) > max(2, h * 0.02)
    if not rows.any() or not cols.any():
        return img
    r0, r1 = int(np.argmax(rows)), h - int(np.argmax(rows[::-1]))
    c0, c1 = int(np.argmax(cols)), w - int(np.argmax(cols[::-1]))
    if (r1 - r0) * (c1 - c0) < 0.25 * h * w or (r0, r1, c0, c1) == (0, h, 0, w):
        return img
    return img.crop((int(c0 / s), int(r0 / s), int(np.ceil(c1 / s)), int(np.ceil(r1 / s))))


def find_content_box(img: Image.Image) -> Image.Image:
    """스크린샷에서 상태표시줄·버튼 같은 화면 요소를 빼고 '사진 부분'만 찾는다.
    무늬가 거의 없는 줄(검은 띠 등)로 나뉜 영역 중 가장 '사진다운' 덩어리를 고름."""
    small = img.convert("L")
    s = 1.0
    if max(small.size) > 400:
        s = 400 / max(small.size)
        small = small.resize((max(1, int(small.width * s)), max(1, int(small.height * s))), Image.BILINEAR)
    a = np.asarray(small, dtype=np.int16)
    h, w = a.shape
    g = np.zeros_like(a)
    g[:, 1:] = np.abs(np.diff(a, axis=1))
    g[1:, :] = np.maximum(g[1:, :], np.abs(np.diff(a, axis=0)))
    act = g > 6

    def best_run(profile, n, min_len):
        flat = profile < 0.012
        # 사진 안의 짧은 민무늬 구간(하늘 등)은 끊지 않음
        gap = max(2, n // 40)
        i = 0
        while i < n:
            if flat[i]:
                j = i
                while j < n and flat[j]:
                    j += 1
                if i > 0 and j < n and j - i <= gap:
                    flat[i:j] = False
                i = j
            else:
                i += 1
        runs, start = [], None
        for i in range(n + 1):
            if i < n and not flat[i]:
                if start is None:
                    start = i
            elif start is not None:
                runs.append((start, i))
                start = None
        runs = [r for r in runs if r[1] - r[0] >= min_len]
        if not runs:
            return 0, n
        return max(runs, key=lambda r: profile[r[0]:r[1]].sum())

    r0, r1 = best_run(act.mean(axis=1), h, max(8, h // 10))
    rstd = a.std(axis=1)
    while r0 > 0 and rstd[r0 - 1] > 1.5:   # 하늘처럼 밋밋하지만 완전 단색은 아닌 줄까지 넓힘
        r0 -= 1
    while r1 < h and rstd[r1] > 1.5:
        r1 += 1
    c0, c1 = best_run(act[r0:r1].mean(axis=0), w, max(8, w // 10))
    if (r1 - r0) * (c1 - c0) < 0.08 * h * w or (r0, r1, c0, c1) == (0, h, 0, w):
        return img
    box = img.crop((int(c0 / s), int(r0 / s), int(np.ceil(c1 / s)), int(np.ceil(r1 / s))))
    return trim_borders(box)


def hashes_of(img: Image.Image) -> tuple[int, int]:
    g = trim_borders(img).convert("L")
    return phash(g), dhash(g)


def query_hash_variants(img: Image.Image) -> list[tuple[int, int, str]]:
    """질문 사진의 회전·좌우반전·여백제거 버전 해시들. (pHash, dHash, 종류)"""
    out = {}
    tags = {None: "", Image.ROTATE_90: "rot", Image.ROTATE_180: "rot", Image.ROTATE_270: "rot",
            Image.FLIP_LEFT_RIGHT: "mirror"}
    for base in (img, trim_borders(img), find_content_box(img)):
        g = base.convert("L")
        for t, tag in tags.items():
            gg = g if t is None else g.transpose(t)
            out.setdefault((phash(gg), dhash(gg)), tag)
    return [(a, b, tag) for (a, b), tag in out.items()]
