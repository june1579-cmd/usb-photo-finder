"""분석 일꾼. 화면과 다른 과정(프로세스)에서 돈다.

깨진 사진이나 영상을 풀다가 멈추거나 꺼져도 화면은 살아 있고, 그 파일만 건너뛴 뒤 다시 시작한다.
부모와는 표준 입출력으로 (길이, pickle) 을 주고받는다.
"""
from __future__ import annotations

import io
import os
import pickle
import queue
import struct
import sys
import threading

FRAMES = 8
SIDE = 1280


def send(out, lock, msg):
    b = pickle.dumps(msg, protocol=5)
    with lock:
        out.write(struct.pack("<I", len(b)) + b)
        out.flush()


def receive(f):
    h = f.read(4)
    if len(h) < 4:
        return None
    n = struct.unpack("<I", h)[0]
    b = f.read(n)
    return pickle.loads(b) if len(b) == n else None


def video_frames(path: str):
    """고르게 떨어진 장면 몇 장. 온전한 장면(키프레임)만 풀어서 4K 영상도 빠르다."""
    import av

    from .media import _shrink

    out, info = [], {}
    with av.open(path, timeout=60) as c:
        md = {k.lower(): v for k, v in (c.metadata or {}).items()}
        vs = next((s for s in c.streams if s.type == "video"), None)
        if vs is None:
            return out, info
        vs.thread_type = "AUTO"
        dur = c.duration / 1_000_000 if c.duration else float(vs.duration * vs.time_base) if vs.duration else 0.0
        turn = 0
        info = {"w": vs.codec_context.width, "h": vs.codec_context.height, "dur": dur or None, "made": md.get("creation_time") or md.get("date")}
        start = float(vs.start_time * vs.time_base) if vs.start_time is not None else 0.0
        n = max(1, min(FRAMES, int((dur or 0) // 1.5) + 1))
        vs.codec_context.skip_frame = "NONKEY"
        seen = set()
        for i in range(n):
            t = dur * (i + 0.5) / n if dur else 0.0
            try:
                if dur:
                    c.seek(int((t + start) / vs.time_base), stream=vs, backward=True, any_frame=False)
                for fr in c.decode(vs):
                    at = round(float(fr.time or 0) - start, 2)
                    if at not in seen:
                        seen.add(at)
                        turn = getattr(fr, "rotation", 0) or 0
                        im = _shrink(fr.to_image(), SIDE)
                        out.append((max(0.0, at), im.rotate(turn, expand=True) if turn else im))
                    break
            except Exception:
                continue
        if turn in (90, -90, 270, -270):
            info["w"], info["h"] = info["h"], info["w"]
    if not out:                                              # 찾아가기가 안 되는 영상은 처음 장면이라도
        with av.open(path, timeout=60) as c:
            for fr in c.decode(video=0):
                out.append((0.0, _shrink(fr.to_image(), SIDE)))
                break
    return out, info


def load(path: str, kind: str):
    """([(시각, 그림)], 알아낸 크기와 길이)"""
    from PIL import Image

    from . import media

    if kind == "video":
        return video_frames(path)
    if kind == "raw":
        L = media.load_raw(path, SIDE)
        return [(None, L.previews[0].image)], {}
    with Image.open(path) as im:
        w, h = im.size
        if im.format == "JPEG":
            im.draft("RGB", (SIDE, SIDE))
        im.load()
        o = 1
        try:
            o = im.getexif().get(0x0112, 1)
        except Exception:
            pass
        img = media.apply_orientation(media._shrink(im, SIDE), o)
    return [(None, img)], {"w": h if o in (5, 6, 7, 8) else w, "h": w if o in (5, 6, 7, 8) else h}


def work(path: str, kind: str, shot: bool, faces_on: bool):
    import numpy as np

    from . import faces, quality
    from .clipmodel import preprocess
    from .hashing import find_content_box, hashes_of, phash, trim_borders

    pics, info = load(path, kind)
    if not pics:
        raise ValueError("그림을 꺼낼 수 없음")
    marks = [quality.score(np.asarray(p)) for _, p in pics]
    best = 0
    if len(pics) > 1:                                        # 영상은 밝고 또렷한 장면을 대표로 쓴다
        best = max(range(len(pics)), key=lambda i: (marks[i]["light"] >= 40, min(marks[i]["focus"], 70), marks[i]["sharp"], -i))
    img, m = pics[best][1], marks[best]
    out = {**{k: v for k, v in info.items() if v is not None}, "focus": m["focus"], "light": m["light"], "sharp": m["sharp"], "flat": m["flat"]}
    trimmed = [trim_borders(p) for _, p in pics]
    out["hash"] = [hashes_of(p) for p in trimmed]
    out["times"] = [t for t, _ in pics]
    out["best"] = best
    if shot and kind != "video":                             # 화면 캡처 속에 든 사진
        box = find_content_box(img)
        if box.width * box.height < img.width * img.height * 0.92 and min(box.size) >= 120:
            g = box.convert("L")
            a, b = np.asarray(img.convert("L"), np.int16), np.asarray(g, np.int16)
            out["cph"] = phash(g)
            out["cbox"] = _where(a, b)
    found = faces.detect(img) if faces_on and not shot else []
    out["faces"] = [(*f.box, f.score, f.size_px, f.sharp, None if f.emb is None else f.emb.astype(np.float16).tobytes(), f.crop) for f in found]
    out["nface"], out["npeople"] = len(found), faces.count_people(found)
    th = img.copy()
    th.thumbnail((320, 320))
    b = io.BytesIO()
    th.save(b, "JPEG", quality=80)
    out["thumb"] = b.getvalue()
    return out, [preprocess(p) for p in trimmed]


def _where(a, b):
    """잘라 낸 그림이 본래 그림의 어디였는지(비율). 같은 배율로 잘랐으므로 자리만 찾으면 된다."""
    import cv2
    import numpy as np

    r = cv2.matchTemplate(a.astype(np.float32), b.astype(np.float32), cv2.TM_SQDIFF)
    _, _, at, _ = cv2.minMaxLoc(r)
    h, w = a.shape
    return f"{at[0] / w:.4f},{at[1] / h:.4f},{b.shape[1] / w:.4f},{b.shape[0] / h:.4f}"


def main(threads: int, faces_on: bool):
    out = os.fdopen(os.dup(1), "wb")                         # 다른 부품이 화면에 글을 적어도 섞이지 않게 길을 따로 둔다
    try:
        os.dup2(2, 1)
    except OSError:
        pass
    src, lock = sys.stdin.buffer, threading.Lock()
    import numpy as np

    from .clipmodel import ClipEmbedder

    clip = ClipEmbedder()
    todo: queue.Queue = queue.Queue()
    ready: queue.Queue = queue.Queue()

    def loop():
        while True:
            job = todo.get()
            if job is None:
                return
            i, path, kind, shot = job
            send(out, lock, ("start", i))
            try:
                ready.put((i, *work(path, kind, shot, faces_on)))
            except Exception as e:
                send(out, lock, ("fail", i, f"{type(e).__name__}: {e}"[:200]))

    def embed():
        while True:
            got = [ready.get()]
            while len(got) < 12:
                try:
                    got.append(ready.get(timeout=0.05))
                except queue.Empty:
                    break
            if any(g is None for g in got):
                return
            E = clip.embed([x for g in got for x in g[2]]).astype(np.float16)
            k = 0
            for i, r, xs in got:
                r["emb"] = [e.tobytes() for e in E[k:k + len(xs)]]
                k += len(xs)
                send(out, lock, ("done", i, r))

    for _ in range(threads):
        threading.Thread(target=loop, daemon=True).start()
    threading.Thread(target=embed, daemon=True).start()
    send(out, lock, ("ready",))
    while (m := receive(src)) is not None:
        todo.put(m)
    os._exit(0)
