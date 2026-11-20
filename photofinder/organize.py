"""분석 결과를 인물·사람 수·상황·시간·장소·연속촬영으로 묶는다 (파일은 건드리지 않음)."""
from __future__ import annotations

import time
from collections import Counter, defaultdict
from dataclasses import dataclass, field
from datetime import datetime

import numpy as np

from .library import Library, unf16
from .places import city_level

# ------------------------------------------------------------------ 상황·장르 기본 목록
DEFAULT_CATEGORIES = [
    {"name": "바다·서핑", "prompts": ["a photo of a person surfing on a wave", "a photo of the beach and the ocean",
                                   "a surfboard on the sand", "people swimming in the sea"]},
    {"name": "풍경", "prompts": ["a scenic landscape photo of mountains", "a photo of the sky and clouds",
                               "a sunset landscape", "a scenic nature photo"]},
    {"name": "음식", "prompts": ["a photo of food on a plate", "a photo of a meal at a restaurant",
                               "a photo of coffee and dessert"]},
    {"name": "아이", "strict": 0.01, "prompts": ["a photo of a baby", "a photo of young children playing"]},
    {"name": "반려동물", "prompts": ["a photo of a dog", "a photo of a cat"]},
    {"name": "행사·공연", "prompts": ["a photo of a concert or stage performance", "a photo of a festival crowd",
                                  "a photo of a ceremony or party"]},
    {"name": "작업·제품", "prompts": ["a product photo on a table", "a photo of handmade crafts in a workshop",
                                  "a photo of a painted surfboard"]},
    {"name": "스크린샷", "strict": 0.01, "prompts": ["a screenshot of a smartphone app", "a screenshot of a website",
                                 "a screenshot of a chat conversation"]},
    {"name": "문서·영수증", "strict": 0.005, "prompts": ["a photo of a printed document with text", "a photo of a receipt",
                                   "a scanned paper form"]},
]
# 어느 분류에도 안 맞는 사진을 '기타'로 보내기 위한 비교용 설명
NEGATIVES = ["a photo", "a photo of an object", "a close-up photo of an object", "a photo of a car",
             "a photo of a building", "a photo of a city street", "an abstract blurry photo", "a photo of a room interior",
             "a photo of a wall", "a photo of a person", "a portrait of a man", "a portrait of a woman",
             "a group of people"]

FACE_ASSIGN = 0.45      # 얼굴 하나를 인물/묶음에 넣는 유사도 기준
FACE_MERGE = 0.55       # 묶음끼리 합치는 기준 (평균 얼굴 기준)
MIN_CLUSTER = 2         # 이보다 적은 묶음은 '기타 얼굴'


@dataclass
class Group:
    key: str
    title: str
    pids: list[int]
    icon_face: int | None = None   # 얼굴 썸네일 face id
    icon_photo: int | None = None
    extra: dict = field(default_factory=dict)


@dataclass
class Photo:
    id: int
    rel: str
    path: str
    size: int
    mtime: int
    kind: str
    taken: float
    taken_src: str
    lat: float | None
    lon: float | None
    place: str | None
    npeople: int
    main_face: float
    sharp: float
    shot: int


class Organizer:
    def __init__(self, lib: Library):
        self.lib = lib
        self.photos: dict[int, Photo] = {}
        self.emb: np.ndarray | None = None
        self.order: list[int] = []
        self.root = ""

    # ------------------------------------------------------------------ 불러오기
    def load(self, folder: str):
        rows, root = self.lib.photos_under(folder)
        self.root = root
        self.photos = {}
        embs = []
        for r in rows:
            (pid, rel, path, size, mtime, kind, taken, tsrc, lat, lon, place, w, h, nf, npl, mf, sharp, shot, emb) = r
            import os

            cur = os.path.join(root, rel)
            self.photos[pid] = Photo(pid, rel, cur, size, mtime, kind, taken or mtime, tsrc or "mtime", lat, lon,
                                     place, npl or 0, mf or 0, sharp or 0, shot or 0)
            embs.append(unf16(emb, 512)[0] if emb else np.zeros(512, np.float32))
        self.order = list(self.photos)
        self.emb = np.stack(embs) if embs else np.zeros((0, 512), np.float32)
        self.idx = {pid: i for i, pid in enumerate(self.order)}
        return len(self.photos)

    # ------------------------------------------------------------------ 인물
    def people(self) -> tuple[list[Group], Group | None]:
        pids = list(self.photos)
        faces = self.lib.faces_for_photos(pids)
        rejects = self.lib.rejects()
        # 이름 있는 인물의 기준 얼굴(확인·등록된 얼굴)
        ref = defaultdict(list)
        for fid, person, emb in self.lib.person_faces(confirmed_only=True):
            ref[person].append(unf16(emb, 128)[0])
        names = {p: n for p, n, hidden in self.lib.persons() if not hidden}
        ref = {p: np.stack(v) for p, v in ref.items() if p in names}
        person_faces = defaultdict(list)   # person -> [(fid, pid)]
        loose = []                          # (fid, pid, emb, quality)
        for fid, pid, x, y, w, h, score, size, sharp, emb, person, assigned in faces:
            if assigned >= 2:
                if person in names:
                    person_faces[person].append((fid, pid))
                continue  # 숨긴(미분류로 뺀) 얼굴은 다시 묶지 않음
            if emb is None or score < 0.85:
                continue
            e = unf16(emb, 128)[0]
            loose.append((fid, pid, e, size * (1 + min(sharp or 0, 400) / 400)))
        save = []
        # 1) 이름 있는 인물에 자동 배정 (가장 비슷한 확인 얼굴 3개 평균)
        rest = []
        if ref and loose:
            plist = list(ref)
            for fid, pid, e, q in loose:
                best, bp = 0.0, None
                for p in plist:
                    s = np.sort(ref[p] @ e)[::-1][:3].mean()
                    if s > best and (fid, p) not in rejects:
                        best, bp = s, p
                if bp is not None and best >= FACE_ASSIGN:
                    person_faces[bp].append((fid, pid))
                    save.append((fid, bp, -1))
                else:
                    rest.append((fid, pid, e, q))
        else:
            rest = loose
        # 2) 나머지 얼굴 묶기 (좋은 얼굴부터, 평균 얼굴과 비교)
        rest.sort(key=lambda t: -t[3])
        cents: list[np.ndarray] = []
        sums: list[np.ndarray] = []
        members: list[list[tuple[int, int]]] = []
        for fid, pid, e, q in rest:
            if cents:
                C = np.stack(cents)
                sims = C @ e
                k = int(np.argmax(sims))
                if sims[k] >= FACE_ASSIGN:
                    sums[k] = sums[k] + e
                    cents[k] = sums[k] / np.linalg.norm(sums[k])
                    members[k].append((fid, pid))
                    continue
            sums.append(e.copy())
            cents.append(e.copy())
            members.append([(fid, pid)])
        # 3) 비슷한 묶음 합치기
        changed = True
        while changed and len(cents) > 1:
            changed = False
            C = np.stack(cents)
            S = C @ C.T
            np.fill_diagonal(S, -1)
            i, j = np.unravel_index(int(np.argmax(S)), S.shape)
            if S[i, j] >= FACE_MERGE:
                i, j = min(i, j), max(i, j)
                sums[i] = sums[i] + sums[j]
                cents[i] = sums[i] / np.linalg.norm(sums[i])
                members[i] += members[j]
                for L in (sums, cents, members):
                    L.pop(j)
                changed = True
        groups = []
        for person, fl in person_faces.items():
            ps = sorted({p for _, p in fl})
            groups.append(Group(f"person:{person}", names[person], ps, icon_face=fl[0][0],
                                extra={"person": person, "faces": fl}))
        groups.sort(key=lambda g: -len(g.pids))
        clusters = sorted(members, key=len, reverse=True)
        others = []
        n = 0
        for k, fl in enumerate(clusters):
            for fid, _ in fl:
                save.append((fid, None, k))
            ps = sorted({p for _, p in fl})
            if len(ps) >= MIN_CLUSTER:
                n += 1
                groups.append(Group(f"cluster:{k}", f"이름 없는 인물 {n}", ps, icon_face=fl[0][0],
                                    extra={"cluster": k, "faces": fl}))
            else:
                others += fl
        self.lib.save_auto_assignments(save)
        other = Group("faces:other", "기타 얼굴 (한두 장만 나온 사람)", sorted({p for _, p in others}),
                      icon_face=others[0][0] if others else None, extra={"faces": others}) if others else None
        return groups, other

    # ------------------------------------------------------------------ 사람 수
    def headcount(self) -> list[Group]:
        g0, g1, g2 = [], [], []
        for p in self.photos.values():
            (g0 if p.npeople == 0 else g1 if p.npeople == 1 else g2).append(p.id)
        return [Group("count:2", "단체사진 (2명 이상)", g2), Group("count:1", "1명 사진 (셀카·인물)", g1),
                Group("count:0", "사람 없는 사진", g0)]

    # ------------------------------------------------------------------ 상황·장르
    def categories(self, cats: list[dict], threshold: float = 0.0) -> tuple[list[Group], Group]:
        from .textclip import TextEmbedder

        n = len(self.order)
        if n == 0:
            return [], Group("cat:none", "기타 (분류 안 됨)", [])
        te = TextEmbedder()
        prompt_cats, prompts = [], []
        for ci, c in enumerate(cats):
            for p in c.get("prompts", []):
                if p.strip():
                    prompt_cats.append(ci)
                    prompts.append(p.strip())
        E = self.emb
        nc = len(cats)
        member = np.zeros((n, nc), bool)
        if prompts:
            T = te.embed(prompts)
            neg = (E @ te.embed(NEGATIVES).T).max(axis=1)        # 어디에도 안 맞을 때의 기준점
            S = E @ T.T
            best = np.full((n, nc), -1.0, np.float32)
            for j, ci in enumerate(prompt_cats):
                best[:, ci] = np.maximum(best[:, ci], S[:, j])
            margin = best - neg[:, None]                           # 기준점보다 얼마나 더 맞나
            top = best.max(axis=1, keepdims=True)
            # 가장 잘 맞는 분류 (+ 거의 비슷하게 맞는 두 번째 분류)
            strict = np.array([c.get("strict", 0.0) for c in cats], np.float32)
            member = (margin >= threshold + strict[None, :]) & (best >= top - 0.008)
        # 예시 사진으로 만든 분류
        for ci, c in enumerate(cats):
            ex = [e for e in self.lib.embeddings(c.get("examples", [])).values()]
            if ex:
                cen = np.stack(ex).mean(0)
                cen /= np.linalg.norm(cen)
                member[:, ci] |= (E @ cen) >= c.get("example_sim", 0.80)
        # 규칙: 스크린샷 — 카메라 촬영 정보(EXIF 날짜)가 있는 사진은 스크린샷이 아님, 이름/형식 규칙은 확정
        for ci, c in enumerate(cats):
            if c["name"] == "스크린샷":
                member[:, ci] &= np.array([self.photos[p].taken_src != "exif" for p in self.order])
                member[:, ci] |= np.array([self.photos[p].shot == 1 for p in self.order])
        groups = []
        for ci, c in enumerate(cats):
            ids = [self.order[i] for i in np.where(member[:, ci])[0]]
            groups.append(Group(f"cat:{ci}", c["name"], ids))
        none = [self.order[i] for i in np.where(~member.any(axis=1))[0]]
        return groups, Group("cat:none", "기타 (분류 안 됨)", none)

    # ------------------------------------------------------------------ 시간
    def _sorted(self):
        return sorted(self.photos.values(), key=lambda p: p.taken)

    def by_month(self) -> list[Group]:
        years = defaultdict(lambda: defaultdict(list))
        for p in self._sorted():
            d = datetime.fromtimestamp(p.taken)
            years[d.year][d.month].append(p.id)
        out = []
        for y in sorted(years, reverse=True):
            months = [Group(f"month:{y}-{m:02d}", f"{m}월", ids) for m, ids in sorted(years[y].items(), reverse=True)]
            out.append(Group(f"year:{y}", f"{y}년", [i for g in months for i in g.pids], extra={"children": months}))
        return out

    def events(self, gap_hours: float = 3.0, with_place: bool = False) -> list[Group]:
        ps = self._sorted()
        evs, cur = [], []
        for p in ps:
            if cur and (p.taken - cur[-1].taken > gap_hours * 3600 or
                        (with_place and self._far(cur[-1], p))):
                evs.append(cur)
                cur = []
            cur.append(p)
        if cur:
            evs.append(cur)
        out = []
        wd = "월화수목금토일"
        for k, ev in enumerate(reversed(evs)):
            a, b = datetime.fromtimestamp(ev[0].taken), datetime.fromtimestamp(ev[-1].taken)
            title = f"{a:%Y-%m-%d}({wd[a.weekday()]})"
            if b.date() != a.date():
                title += f" ~ {b:%m-%d}" if b.year == a.year else f" ~ {b:%Y-%m-%d}"
            if with_place:
                pl = Counter(city_level(p.place) for p in ev if p.place).most_common(1)
                if pl:
                    title += f" {pl[0][0]}"
            out.append(Group(f"event:{k}", title, [p.id for p in ev], icon_photo=ev[len(ev) // 2].id))
        return out

    @staticmethod
    def _far(a: Photo, b: Photo, km: float = 30.0) -> bool:
        if a.lat is None or b.lat is None:
            return False
        dlat = np.radians(b.lat - a.lat)
        dlon = np.radians(b.lon - a.lon)
        h = np.sin(dlat / 2) ** 2 + np.cos(np.radians(a.lat)) * np.cos(np.radians(b.lat)) * np.sin(dlon / 2) ** 2
        return 6371 * 2 * np.arcsin(np.sqrt(h)) > km

    # ------------------------------------------------------------------ 장소
    def by_place(self) -> list[Group]:
        tree = defaultdict(lambda: defaultdict(list))
        none = []
        for p in self._sorted():
            if p.place:
                tree[city_level(p.place)][p.place].append(p.id)
            else:
                none.append(p.id)
        out = []
        for city in sorted(tree, key=lambda c: -sum(len(v) for v in tree[c].values())):
            kids = [Group(f"place:{pl}", pl.split()[-1] if len(pl.split()) >= 3 else pl, ids)
                    for pl, ids in sorted(tree[city].items(), key=lambda kv: -len(kv[1]))]
            out.append(Group(f"city:{city}", city, [i for g in kids for i in g.pids],
                             extra={"children": kids if len(kids) > 1 or kids[0].title != city else []}))
        if none:
            out.append(Group("place:none", "위치 정보 없음", none))
        return out

    # ------------------------------------------------------------------ 연속 촬영
    def bursts(self, seconds: float = 30, sim: float = 0.92) -> list[Group]:
        ps = self._sorted()
        out, cur = [], []

        def close():
            if len(cur) >= 2:
                best = max(cur, key=lambda p: p.sharp)
                d = datetime.fromtimestamp(cur[0].taken)
                out.append(Group(f"burst:{cur[0].id}", f"{d:%Y-%m-%d %H:%M} · {len(cur)}장", [p.id for p in cur],
                                 icon_photo=best.id, extra={"best": best.id}))

        for p in ps:
            if cur:
                q = cur[-1]
                s = float(self.emb[self.idx[p.id]] @ self.emb[self.idx[q.id]])
                if p.taken - q.taken <= seconds and s >= sim and p.kind != "video":
                    cur.append(p)
                    continue
                close()
            cur = [p]
        close()
        return list(reversed(out))


def default_categories():
    return [dict(c) for c in DEFAULT_CATEGORIES]
