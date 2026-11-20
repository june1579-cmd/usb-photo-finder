"""GPS 좌표 → 지역 이름 (인터넷 없이). 자료: GeoNames (CC-BY 4.0)

국내는 '부산 해운대구 송정동' (읍·면·동), 해외는 '일본 도쿄' (인구 1만5천 이상 도시).
가까운 지역이 너무 멀면(바다 한가운데 등) 엉뚱한 이름 대신 None.
"""
from __future__ import annotations

import gzip
import math
import os
import sys
import threading

import numpy as np

_lock = threading.Lock()
_db = None


def _data_dir():
    base = getattr(sys, "_MEIPASS", None)
    if base and os.path.isdir(os.path.join(base, "photofinder", "data")):
        return os.path.join(base, "photofinder", "data")
    return os.path.join(os.path.dirname(os.path.abspath(__file__)), "data")


class _Table:
    def __init__(self, path, cell=1.0):
        lat, lon, lab = [], [], []
        with gzip.open(path, "rt", encoding="utf-8") as f:
            for line in f:
                a, b, c = line.rstrip("\n").split("\t")
                lat.append(float(a))
                lon.append(float(b))
                lab.append(c)
        self.lat = np.array(lat)
        self.lon = np.array(lon)
        self.lab = lab
        self.cell = cell
        self.grid: dict[tuple[int, int], list[int]] = {}
        for i, (a, b) in enumerate(zip(lat, lon)):
            self.grid.setdefault((int(math.floor(a / cell)), int(math.floor(b / cell))), []).append(i)

    def nearest(self, la, lo):
        ci, cj = int(math.floor(la / self.cell)), int(math.floor(lo / self.cell))
        idx = []
        for di in (-1, 0, 1):
            for dj in (-1, 0, 1):
                idx += self.grid.get((ci + di, cj + dj), [])
        if not idx:
            return None, 1e9
        idx = np.array(idx)
        dlat = np.radians(self.lat[idx] - la)
        dlon = np.radians(self.lon[idx] - lo)
        a = np.sin(dlat / 2) ** 2 + np.cos(math.radians(la)) * np.cos(np.radians(self.lat[idx])) * np.sin(dlon / 2) ** 2
        d = 6371.0 * 2 * np.arcsin(np.sqrt(a))
        k = int(np.argmin(d))
        return self.lab[idx[k]], float(d[k])


def _load():
    global _db
    with _lock:
        if _db is None:
            d = _data_dir()
            _db = (_Table(os.path.join(d, "places_kr.tsv.gz"), 0.5), _Table(os.path.join(d, "places_world.tsv.gz"), 1.0))
    return _db


def place_name(lat: float | None, lon: float | None) -> str | None:
    if lat is None or lon is None or (abs(lat) < 1e-6 and abs(lon) < 1e-6):
        return None
    kr, world = _load()
    if 32.5 <= lat <= 39.0 and 124.0 <= lon <= 132.0:
        name, dist = kr.nearest(lat, lon)
        if name and dist <= 12:
            return name
        if name and dist <= 30:
            return " ".join(name.split()[:2])  # 시·구 수준까지만
    name, dist = world.nearest(lat, lon)
    if name and dist <= 50:
        return name
    return None


def city_level(name: str | None) -> str | None:
    """'부산 해운대구 송정동' → '부산 해운대구' (장소를 넓게 묶을 때)"""
    if not name:
        return None
    parts = name.split()
    parts = parts[:2] if len(parts) >= 3 else parts
    if len(parts) == 2 and parts[0] == parts[1]:   # '제주 제주' → '제주'
        parts = parts[:1]
    return " ".join(parts)
