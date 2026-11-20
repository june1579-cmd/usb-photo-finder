"""사진/동영상 파일 읽기.

- JPEG: 파일 앞부분(약 128KB)에 들어 있는 EXIF 썸네일을 먼저 읽어 USB 하드에서 읽는 양을 크게 줄임
- HEIC/HEIF/AVIF: pillow-heif
- RAW(CR2, CR3, NEF, ARW, DNG ...): rawpy 로 내장 미리보기만 꺼냄
- 동영상: PyAV 로 몇 장면만 골라 디코딩
"""
from __future__ import annotations

import io
import os
import struct
from dataclasses import dataclass, field

import numpy as np
from PIL import Image, ImageOps

Image.MAX_IMAGE_PIXELS = 400_000_000

try:
    import pillow_heif

    pillow_heif.register_heif_opener()
    HAVE_HEIF = True
except Exception:  # pragma: no cover
    HAVE_HEIF = False

try:
    import rawpy

    HAVE_RAW = True
except Exception:  # pragma: no cover
    HAVE_RAW = False

try:
    import av

    # 주의: FFmpeg 로그를 파이썬으로 받으면(set_level(PANIC) 등) 여러 스레드에서 영상을 읽을 때
    # 프로그램 전체가 멈출 수 있음(PyAV 문서). 로그를 완전히 끈다.
    av.logging.set_level(None)
    HAVE_AV = True
except Exception:  # pragma: no cover
    HAVE_AV = False


JPEG_EXT = {".jpg", ".jpeg", ".jpe", ".jfif"}
IMAGE_EXT = JPEG_EXT | {".png", ".bmp", ".gif", ".webp", ".tif", ".tiff", ".avif"}
HEIF_EXT = {".heic", ".heif", ".hif"}
RAW_EXT = {".cr2", ".cr3", ".crw", ".nef", ".nrw", ".arw", ".srf", ".sr2", ".dng", ".orf",
           ".rw2", ".raf", ".pef", ".srw", ".x3f", ".3fr", ".kdc", ".mrw", ".erf", ".rwl", ".iiq"}
VIDEO_EXT = {".mp4", ".mov", ".m4v", ".avi", ".mkv", ".wmv", ".mts", ".m2ts", ".3gp", ".webm",
             ".mpg", ".mpeg", ".flv", ".insv", ".lrv"}


def kind_of(path: str) -> str | None:
    ext = os.path.splitext(path)[1].lower()
    if ext in IMAGE_EXT:
        return "image"
    if ext in HEIF_EXT:
        return "heif"
    if ext in RAW_EXT:
        return "raw"
    if ext in VIDEO_EXT:
        return "video"
    return None


@dataclass
class Preview:
    """비교용으로 읽어 들인 이미지 하나 (동영상이면 장면 하나)."""

    image: Image.Image          # RGB, 긴 변 최대 PREVIEW_MAX
    t: float | None = None      # 동영상 장면 시간(초)


@dataclass
class Loaded:
    previews: list[Preview] = field(default_factory=list)
    source: str = "full"        # 'thumb' = 내장 썸네일, 'full' = 원본
    width: int = 0              # 원본 크기 (알 수 있을 때)
    height: int = 0
    duration: float | None = None


PREVIEW_MAX = 512
VERIFY_MAX = 1200


def _shrink(img: Image.Image, max_side: int) -> Image.Image:
    if img.mode not in ("RGB",):
        if img.mode in ("RGBA", "LA", "P"):
            img = img.convert("RGBA")
            bg = Image.new("RGB", img.size, (255, 255, 255))
            bg.paste(img, mask=img.split()[-1])
            img = bg
        else:
            img = img.convert("RGB")
    w, h = img.size
    if max(w, h) > max_side:
        s = max_side / max(w, h)
        img = img.resize((max(1, round(w * s)), max(1, round(h * s))), Image.BILINEAR, reducing_gap=2.0)
    return img


# ---------------------------------------------------------------- EXIF 썸네일

_ORIENT_OPS = {
    2: (Image.FLIP_LEFT_RIGHT,),
    3: (Image.ROTATE_180,),
    4: (Image.FLIP_TOP_BOTTOM,),
    5: (Image.FLIP_LEFT_RIGHT, Image.ROTATE_90),
    6: (Image.ROTATE_270,),
    7: (Image.FLIP_LEFT_RIGHT, Image.ROTATE_270),
    8: (Image.ROTATE_90,),
}


def apply_orientation(img: Image.Image, orientation: int) -> Image.Image:
    for op in _ORIENT_OPS.get(orientation or 1, ()):
        img = img.transpose(op)
    return img


def _parse_exif_thumb(head: bytes):
    """JPEG 앞부분에서 (썸네일 bytes, orientation, 원본 w, h) 를 꺼낸다."""
    if head[:2] != b"\xff\xd8":
        return None
    pos, n = 2, len(head)
    thumb = None
    orient = 1
    size = (0, 0)
    while pos + 4 <= n:
        if head[pos] != 0xFF:
            break
        marker = head[pos + 1]
        if marker in (0xD8, 0x01) or 0xD0 <= marker <= 0xD7:
            pos += 2
            continue
        seglen = struct.unpack(">H", head[pos + 2:pos + 4])[0]
        seg = head[pos + 4:pos + 2 + seglen]
        if marker == 0xE1 and seg[:6] == b"Exif\x00\x00" and thumb is None:
            r = _parse_tiff(seg[6:])
            if r:
                thumb, orient = r
        elif marker in (0xC0, 0xC1, 0xC2, 0xC3) and len(seg) >= 5:
            h, w = struct.unpack(">HH", seg[1:5])
            size = (w, h)
            break
        elif marker == 0xDA:
            break
        pos += 2 + seglen
    return thumb, orient, size


def _parse_tiff(t: bytes):
    if len(t) < 8:
        return None
    bo = t[:2]
    if bo == b"II":
        e = "<"
    elif bo == b"MM":
        e = ">"
    else:
        return None
    try:
        ifd0 = struct.unpack(e + "I", t[4:8])[0]

        def read_ifd(off):
            cnt = struct.unpack(e + "H", t[off:off + 2])[0]
            tags = {}
            for i in range(cnt):
                p = off + 2 + i * 12
                tag, typ, c = struct.unpack(e + "HHI", t[p:p + 8])
                if typ == 3:
                    val = struct.unpack(e + "H", t[p + 8:p + 10])[0]
                else:
                    val = struct.unpack(e + "I", t[p + 8:p + 12])[0]
                tags[tag] = val
            nxt = struct.unpack(e + "I", t[off + 2 + cnt * 12: off + 6 + cnt * 12])[0]
            return tags, nxt

        tags0, ifd1 = read_ifd(ifd0)
        orient = tags0.get(0x0112, 1)
        if not ifd1 or ifd1 >= len(t):
            return None, orient
        tags1, _ = read_ifd(ifd1)
        off, ln = tags1.get(0x0201), tags1.get(0x0202)
        if off and ln and off + ln <= len(t):
            data = t[off:off + ln]
            if data[:2] == b"\xff\xd8":
                return data, orient
        return None, orient
    except Exception:
        return None


def _trim_dark_bars(img: Image.Image) -> Image.Image:
    """카메라 썸네일의 위/아래 검은 띠(160x120 에 3:2 사진 넣을 때 생김) 제거."""
    a = np.asarray(img.convert("L"), dtype=np.int16)
    rows = a.max(axis=1) > 24
    cols = a.max(axis=0) > 24
    if rows.sum() < a.shape[0] * 0.4 or cols.sum() < a.shape[1] * 0.4:
        return img
    r0, r1 = np.argmax(rows), len(rows) - np.argmax(rows[::-1])
    c0, c1 = np.argmax(cols), len(cols) - np.argmax(cols[::-1])
    if (r0, r1, c0, c1) == (0, a.shape[0], 0, a.shape[1]):
        return img
    return img.crop((c0, r0, c1, r1))


def load_jpeg_fast(path: str) -> Loaded | None:
    """EXIF 썸네일이 쓸만하면 그걸로, 아니면 None."""
    with open(path, "rb") as f:
        head = f.read(131072)
    r = _parse_exif_thumb(head)
    if not r:
        return None
    thumb, orient, (w, h) = r
    if not thumb:
        return None
    try:
        im = Image.open(io.BytesIO(thumb))
        im.load()
    except Exception:
        return None
    im = _trim_dark_bars(im.convert("RGB"))
    if min(im.size) < 90:
        return None
    # 썸네일 비율이 원본과 크게 다르면 (잘린 썸네일) 믿지 않음
    if w and h:
        r_main = w / h
        r_th = im.size[0] / im.size[1]
        if abs(np.log(r_main / r_th)) > 0.06:
            return None
    im = apply_orientation(im, orient)
    if orient in (5, 6, 7, 8):
        w, h = h, w
    return Loaded([Preview(im)], "thumb", w, h)


# ---------------------------------------------------------------- 일반 로더

def load_image_full(path: str, max_side: int = PREVIEW_MAX) -> Loaded:
    with Image.open(path) as im:
        w, h = im.size
        if im.format == "JPEG":
            im.draft("RGB", (max_side, max_side))
        try:
            im.seek(0)
        except Exception:
            pass
        im.load()
        exif_orient = 1
        try:
            exif_orient = im.getexif().get(0x0112, 1)
        except Exception:
            pass
        img = _shrink(im, max_side)
    img = apply_orientation(img, exif_orient)
    if exif_orient in (5, 6, 7, 8):
        w, h = h, w
    return Loaded([Preview(img)], "full", w, h)


def load_raw(path: str, max_side: int = PREVIEW_MAX) -> Loaded:
    with rawpy.imread(path) as raw:
        try:
            th = raw.extract_thumb()
        except Exception:
            th = None
        sizes = raw.sizes
        w, h = sizes.width, sizes.height
        if th is not None and th.format == rawpy.ThumbFormat.JPEG:
            im = Image.open(io.BytesIO(th.data))
            im.draft("RGB", (max_side, max_side))
            orient = 1
            try:
                orient = im.getexif().get(0x0112, 1)
            except Exception:
                pass
            img = apply_orientation(_shrink(im, max_side), orient)
        elif th is not None and th.format == rawpy.ThumbFormat.BITMAP:
            img = _shrink(Image.fromarray(th.data), max_side)
        else:
            rgb = raw.postprocess(half_size=True, use_camera_wb=True, output_bps=8)
            img = _shrink(Image.fromarray(rgb), max_side)
        flip = getattr(sizes, "flip", 0)
        if th is None or th.format != rawpy.ThumbFormat.JPEG:
            if flip == 3:
                img = img.transpose(Image.ROTATE_180)
            elif flip == 5:
                img = img.transpose(Image.ROTATE_90)
            elif flip == 6:
                img = img.transpose(Image.ROTATE_270)
    return Loaded([Preview(img)], "thumb", w, h)


def load_video(path: str, n_frames: int = 8, max_side: int = PREVIEW_MAX) -> Loaded:
    previews: list[Preview] = []
    with av.open(path) as c:
        vs = next((s for s in c.streams if s.type == "video"), None)
        if vs is None:
            return Loaded([], "full")
        dur = None
        if c.duration:
            dur = c.duration / 1_000_000
        elif vs.duration and vs.time_base:
            dur = float(vs.duration * vs.time_base)
        w, h = vs.codec_context.width, vs.codec_context.height
        if not dur or dur <= 0:
            for i, fr in enumerate(c.decode(vs)):
                if i % 30 == 0:
                    previews.append(Preview(_shrink(fr.to_image(), max_side), float(fr.time or 0)))
                if len(previews) >= n_frames:
                    break
            return Loaded(previews, "full", w, h, dur)
        n = max(1, min(n_frames, int(dur // 1.5) + 1))
        times = [dur * (i + 0.5) / n for i in range(n)]
        tb = vs.time_base
        start = float(vs.start_time * tb) if vs.start_time is not None else 0.0
        for t in times:
            try:
                c.seek(int((t + start) / tb), stream=vs, any_frame=False, backward=True)
                for k, fr in enumerate(c.decode(vs)):  # 키프레임부터 원하는 시각 근처까지 (최대 45장)
                    ft = float(fr.time) - start if fr.time is not None else t
                    if ft >= t - 0.25 or k >= 45:
                        previews.append(Preview(_shrink(fr.to_image(), max_side), ft))
                        break
            except Exception:
                continue
    if not previews:
        # 키프레임이 드문 영상(화면 녹화 등)은 탐색이 안 될 수 있어 처음부터 차례로 읽으며 고른다
        with av.open(path) as c:
            vs = next((s for s in c.streams if s.type == "video"), None)
            start = float(vs.start_time * vs.time_base) if vs.start_time is not None else 0.0
            want = [dur * (i + 0.5) / n_frames for i in range(n_frames)] if dur else [0.0]
            k = 0
            for i, fr in enumerate(c.decode(vs)):
                ft = (float(fr.time) - start) if fr.time is not None else 0.0
                if k < len(want) and ft >= want[k]:
                    previews.append(Preview(_shrink(fr.to_image(), max_side), ft))
                    k += 1
                if k >= len(want) or i > 9000:
                    break
    return Loaded(previews, "full", w, h, dur)


def load_for_search(path: str, kind: str, fast: bool = True, video_frames: int = 8) -> Loaded:
    """1차 검색용으로 가볍게 읽기."""
    if kind == "image":
        if fast and os.path.splitext(path)[1].lower() in JPEG_EXT:
            r = load_jpeg_fast(path)
            if r is not None:
                return r
        return load_image_full(path)
    if kind == "heif":
        return load_image_full(path)
    if kind == "raw":
        return load_raw(path)
    if kind == "video":
        return load_video(path, video_frames)
    raise ValueError(kind)


def load_for_verify(path: str, kind: str, t: float | None = None) -> Image.Image | None:
    """2차 확인용으로 원본을 크게 읽기 (동영상이면 t 초 장면)."""
    if kind in ("image", "heif"):
        return load_image_full(path, VERIFY_MAX).previews[0].image
    if kind == "raw":
        return load_raw(path, VERIFY_MAX).previews[0].image
    if kind == "video":
        with av.open(path) as c:
            vs = next((s for s in c.streams if s.type == "video"), None)
            if vs is None:
                return None
            start = float(vs.start_time * vs.time_base) if vs.start_time is not None else 0.0
            if t:
                try:
                    c.seek(int((t + start) / vs.time_base), stream=vs, backward=True)
                    for fr in c.decode(vs):
                        return _shrink(fr.to_image(), VERIFY_MAX)
                except Exception:
                    pass
        with av.open(path) as c:  # 탐색이 안 되면 처음부터 차례로
            vs = next((s for s in c.streams if s.type == "video"), None)
            for i, fr in enumerate(c.decode(vs)):
                ft = (float(fr.time) - start) if fr.time is not None else 0.0
                if ft >= (t or 0) - 0.05 or i > 9000:
                    return _shrink(fr.to_image(), VERIFY_MAX)
    return None


def open_query_image(path_or_image) -> Image.Image:
    if isinstance(path_or_image, Image.Image):
        img = path_or_image
    else:
        kind = kind_of(path_or_image)
        if kind == "raw":
            return load_raw(path_or_image, VERIFY_MAX).previews[0].image
        if kind == "video":
            return load_for_verify(path_or_image, "video", None)
        img = Image.open(path_or_image)
        img = ImageOps.exif_transpose(img)
    return _shrink(img, 1600)


SKIP_DIRS = {"$recycle.bin", "system volume information", "recycler", ".trashes", ".spotlight-v100",
             ".fseventsd", ".temporaryitems", "found.000", "$windows.~bt", "$windows.~ws"}


def walk_media(roots, kinds, min_bytes=2048, cancel=None, on_count=None):
    """폴더를 훑어 (경로, 종류, 크기, 수정시각) 목록. 폴더 안 순서대로(USB HDD 에 유리)."""
    import time as _t

    out = []
    stack = list(reversed(list(roots)))
    last = _t.time()
    while stack:
        if cancel is not None and cancel.is_set():
            break
        d = stack.pop()
        try:
            with os.scandir(d) as it:
                entries = sorted(it, key=lambda e: e.name.lower())
        except OSError:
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
                    k = kind_of(e.name)
                    if k in kinds:
                        st = e.stat()
                        if st.st_size >= min_bytes:
                            out.append((e.path, k, st.st_size, int(st.st_mtime)))
            except OSError:
                continue
        stack.extend(reversed(subdirs))
        if on_count and _t.time() - last > 0.3:
            last = _t.time()
            on_count(len(out))
    return out
