"""파일의 앞부분만 읽어 찍은 날짜, 위치, 기기, 크기, 길이를 알아낸다.

그림을 풀지 않으므로 외장하드에서도 빠르고, 깨진 파일을 만나도 프로그램이 멈추지 않는다.
시각은 모두 '벽시계 시각'으로 적는다: 찍은 곳의 시계가 가리킨 연월일시분초를 UTC 인 셈 치고 센 초.
"""
from __future__ import annotations

import calendar
import os
import re
import struct
import time
from datetime import datetime, timedelta, timezone

HEAD = 128 * 1024
NOW_SLACK = 2 * 86400
QT_EPOCH = 2082844800                # 1904-01-01 부터 1970-01-01 까지의 초


def wall(d: datetime) -> int:
    return calendar.timegm(d.timetuple())


def wall_from_epoch(t: float) -> int:
    """진짜 시각(UTC 초) → 이 PC 의 벽시계 시각"""
    try:
        return wall(datetime.fromtimestamp(t))
    except (OverflowError, OSError, ValueError):
        return int(t)


def sane(t: int | None) -> bool:
    return t is not None and 315619200 < t < time.time() + 14 * 3600 + NOW_SLACK      # 1980-01-02 ~ 모레


# ---------------------------------------------------------------- TIFF / EXIF
def _dt(s) -> int | None:
    m = re.match(rb"\s*(\d{4})[:\-/.](\d\d)[:\-/.](\d\d)[ T](\d\d):(\d\d)(?::(\d\d))?", s if isinstance(s, bytes) else str(s).encode())
    if not m:
        return None
    try:
        return wall(datetime(*[int(x or 0) for x in m.groups()]))
    except ValueError:
        return None


_SIZE = {1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8, 13: 4}


class Tiff:
    def __init__(self, b: bytes, more=None):
        self.b, self.more = b, more          # more(off, n): 앞부분에 없는 자리를 파일에서 더 읽는 함수
        self.e = "<" if b[:2] == b"II" else ">" if b[:2] == b"MM" else None

    def raw(self, off, n):
        if off + n <= len(self.b):
            return self.b[off:off + n]
        return self.more(off, n) if self.more and n < 4_000_000 else b""

    def ifd(self, off, want=None) -> dict:
        out: dict = {}
        head = self.raw(off, 2)
        if len(head) < 2:
            return out
        n = struct.unpack(self.e + "H", head)[0]
        if n > 1000:
            return out
        body = self.raw(off + 2, n * 12 + 4)
        for i in range(min(n, len(body) // 12)):
            tag, typ, cnt = struct.unpack_from(self.e + "HHI", body, i * 12)
            if want is not None and tag not in want:
                continue
            size = _SIZE.get(typ, 0) * cnt
            if not size or size > 70000:
                continue
            data = body[i * 12 + 8:i * 12 + 12][:size] if size <= 4 else self.raw(struct.unpack_from(self.e + "I", body, i * 12 + 8)[0], size)
            if len(data) < size:
                continue
            if typ in (3, 8):
                v = struct.unpack(self.e + ("H" if typ == 3 else "h") * cnt, data)
            elif typ in (4, 9, 13):
                v = struct.unpack(self.e + ("i" if typ == 9 else "I") * cnt, data)
            elif typ in (5, 10):
                v = struct.unpack(self.e + ("II" if typ == 5 else "ii") * cnt, data)
                v = tuple(a / b if b else 0.0 for a, b in zip(v[::2], v[1::2]))
            else:
                v = data
            out[tag] = v[0] if isinstance(v, tuple) and len(v) == 1 else v
        nxt = body[n * 12:n * 12 + 4]
        out["next"] = struct.unpack(self.e + "I", nxt)[0] if len(nxt) == 4 else 0
        return out


def _text(v) -> str:
    return v.split(b"\0")[0].decode("utf-8", "replace").strip() if isinstance(v, bytes) else ""


def _put_ifd0(out: dict, t0: dict):
    if _text(t0.get(0x010F)):
        out["make"] = _text(t0[0x010F])
    if _text(t0.get(0x0110)):
        out["model"] = _text(t0[0x0110])
    if isinstance(t0.get(0x0112), int):
        out["orient"] = t0[0x0112]
    if _text(t0.get(0x0131)):
        out["soft"] = _text(t0[0x0131])


def _put_exif(out: dict, x: dict, t0: dict):
    for v in (x.get(0x9003), x.get(0x9004), t0.get(0x0132)):
        t = _dt(v) if isinstance(v, bytes) else None
        if t is not None:
            out["taken"], out["tsrc"] = t, "exif"
            break
    if isinstance(x.get(0xA002), int) and isinstance(x.get(0xA003), int):
        out.setdefault("xw", x[0xA002]), out.setdefault("xh", x[0xA003])
    note = x.get(0x9286)
    if isinstance(note, bytes) and b"creenshot" in note:     # 아이폰은 화면 캡처에 이렇게 적어 둔다
        out["shot"] = True


def _put_gps(out: dict, g: dict):
    try:
        la, lo = [v[0] + v[1] / 60 + v[2] / 3600 for v in (g[2], g[4])]
        if _text(g.get(1)).upper().startswith("S"):
            la = -la
        if _text(g.get(3)).upper().startswith("W"):
            lo = -lo
        if (abs(la) > 1e-6 or abs(lo) > 1e-6) and abs(la) <= 90 and abs(lo) <= 180:
            out["lat"], out["lon"] = la, lo
    except (KeyError, TypeError, IndexError):
        pass


def tiff_meta(b: bytes, more=None, dims=False) -> dict:
    out: dict = {}
    t = Tiff(b, more)
    if not t.e or len(b) < 8:
        return out
    t0 = t.ifd(struct.unpack(t.e + "I", b[4:8])[0])
    _put_ifd0(out, t0)
    x = t.ifd(t0[0x8769]) if isinstance(t0.get(0x8769), int) else {}
    _put_exif(out, x, t0)
    if isinstance(t0.get(0x8825), int):
        _put_gps(out, t.ifd(t0[0x8825]))
    if t0.get("next"):
        t1 = t.ifd(t0["next"], (0x0201, 0x0202))
        if isinstance(t1.get(0x0201), int) and isinstance(t1.get(0x0202), int):
            th = t.raw(t1[0x0201], t1[0x0202])
            if th[:2] == b"\xff\xd8":
                out["thumb"] = th
    if dims:                                                # RAW: 여러 장이 들어 있으면 가장 큰 것이 본래 크기다
        best = [(t0.get(0x0100), t0.get(0x0101))]
        subs = t0.get(0x014A)
        for off in ([subs] if isinstance(subs, int) else subs or ())[:6]:
            s = t.ifd(off, (0x0100, 0x0101))
            best.append((s.get(0x0100), s.get(0x0101)))
        best = [b for b in best if isinstance(b[0], int) and isinstance(b[1], int)]
        if best:
            out["w"], out["h"] = max(best, key=lambda b: b[0] * b[1])
    return out


# ---------------------------------------------------------------- 사진
def jpeg_meta(b: bytes) -> dict:
    out: dict = {}
    pos, n = 2, len(b)
    while pos + 4 <= n and b[pos] == 0xFF:
        m = b[pos + 1]
        if m == 0xFF:
            pos += 1
            continue
        if m in (0xD8, 0x01) or 0xD0 <= m <= 0xD7:
            pos += 2
            continue
        ln = struct.unpack(">H", b[pos + 2:pos + 4])[0]
        seg = b[pos + 4:pos + 2 + ln]
        if m == 0xE1 and seg[:6] == b"Exif\0\0" and "exif" not in out:
            out.update(tiff_meta(seg[6:]), exif=True)
        elif 0xC0 <= m <= 0xCF and m not in (0xC4, 0xC8, 0xCC) and len(seg) >= 5:
            out["h"], out["w"] = struct.unpack(">HH", seg[1:5])
            break
        elif m == 0xDA:
            break
        pos += 2 + ln
    return out


def png_meta(b: bytes) -> dict:
    out: dict = {}
    if len(b) > 24:
        out["w"], out["h"] = struct.unpack(">II", b[16:24])
    pos = 8
    while pos + 12 <= len(b):
        ln, kind = struct.unpack(">I4s", b[pos:pos + 8])
        body = b[pos + 8:pos + 8 + ln]
        if kind == b"eXIf":
            out.update({k: v for k, v in tiff_meta(body).items() if k not in ("w", "h")})
        elif kind in (b"tEXt", b"iTXt") and b"creenshot" in body[:4000]:
            out["shot"] = True
        elif kind in (b"IDAT", b"IEND"):
            break
        pos += 12 + ln
    return out


def _boxes(b: bytes, off: int, end: int):
    while off + 8 <= end:
        size, kind = struct.unpack(">I4s", b[off:off + 8])
        head = 8
        if size == 1 and off + 16 <= end:
            size, head = struct.unpack(">Q", b[off + 8:off + 16])[0], 16
        elif size == 0:
            size = end - off
        if size < head:
            return
        yield kind, off + head, min(end, off + size)
        off += size


def heif_meta(f, b: bytes) -> dict:
    out: dict = {}
    meta = next(((s, e) for k, s, e in _boxes(b, 0, len(b)) if k == b"meta"), None)
    if not meta:
        return out
    exif_ids, locs, dims, turn = set(), {}, [], 0
    for k, s, e in _boxes(b, meta[0] + 4, meta[1]):
        if k == b"iinf":
            ver = b[s]
            p = s + (6 if ver == 0 else 8)
            for k2, s2, _ in _boxes(b, p, e):
                if k2 == b"infe" and b[s2] >= 2:
                    wide = b[s2] == 3
                    iid = struct.unpack(">I" if wide else ">H", b[s2 + 4:s2 + (8 if wide else 6)])[0]
                    if b[s2 + (10 if wide else 8):s2 + (14 if wide else 12)] == b"Exif":
                        exif_ids.add(iid)
        elif k == b"iloc":
            ver, sizes = b[s], struct.unpack(">H", b[s + 4:s + 6])[0]
            so, sl, sb, si = sizes >> 12 & 15, sizes >> 8 & 15, sizes >> 4 & 15, sizes & 15 if ver else 0
            p = s + 6
            n, p = (struct.unpack(">I", b[p:p + 4])[0], p + 4) if ver == 2 else (struct.unpack(">H", b[p:p + 2])[0], p + 2)
            num = lambda q, z: int.from_bytes(b[q:q + z], "big")  # noqa: E731
            for _ in range(min(n, 5000)):
                iid, p = (num(p, 4), p + 4) if ver == 2 else (num(p, 2), p + 2)
                p += (2 if ver else 0) + 2
                base, p = num(p, sb), p + sb
                cnt, p = num(p, 2), p + 2
                for j in range(cnt):
                    p += si
                    o, p = num(p, so), p + so
                    ln, p = num(p, sl), p + sl
                    if j == 0:
                        locs[iid] = (base + o, ln)
                if p > e:
                    break
        elif k == b"iprp":
            for k2, s2, e2 in _boxes(b, s, e):
                if k2 == b"ipco":
                    for k3, s3, _ in _boxes(b, s2, e2):
                        if k3 == b"ispe":
                            dims.append(struct.unpack(">II", b[s3 + 4:s3 + 12]))
                        elif k3 == b"irot" and not turn:
                            turn = b[s3] & 3
    if dims:
        w, h = max(dims, key=lambda d: d[0] * d[1])
        out["w"], out["h"] = (h, w) if turn in (1, 3) else (w, h)
    for iid in exif_ids:
        if iid in locs:
            o, ln = locs[iid]
            if 10 < ln < 2_000_000:
                f.seek(o)
                x = f.read(ln)
                skip = struct.unpack(">I", x[:4])[0] + 4
                got = tiff_meta(x[skip:] if skip < len(x) else x[4:])
                got.pop("orient", None)                     # HEIC 는 그림 쪽에 이미 돌린 값이 있다
                out.update(got, exif=True)
                break
    return out


def raw_meta(f, b: bytes, size: int) -> dict:
    def more(off, n):
        if off + n > size:
            return b""
        f.seek(off)
        return f.read(n)

    if b[:15] == b"FUJIFILMCCD-RAW":
        o, n = struct.unpack(">II", b[84:92])
        return jpeg_meta(more(o, min(n, HEAD)))
    if b[4:12] == b"ftypcrx ":                               # CR3
        out: dict = {}
        moov = next(((s, e) for k, s, e in _boxes(b, 0, len(b)) if k == b"moov"), None)
        if moov:
            for k, s, e in _boxes(b, *moov):
                if k == b"uuid" and b[s:s + 4] == b"\x85\xc0\xb6\x87":
                    for k2, s2, e2 in _boxes(b, s + 16, e):
                        if k2[:3] == b"CMT":
                            t = Tiff(b[s2:e2])
                            if t.e:
                                d = t.ifd(struct.unpack(t.e + "I", b[s2 + 4:s2 + 8])[0])
                                if k2 == b"CMT1":
                                    _put_ifd0(out, d)
                                    if isinstance(d.get(0x0100), int) and isinstance(d.get(0x0101), int):
                                        out["w"], out["h"] = d[0x0100], d[0x0101]
                                elif k2 == b"CMT2":
                                    _put_exif(out, d, {})
                                elif k2 == b"CMT4":
                                    _put_gps(out, d)
        return out
    return tiff_meta(b, more, dims=True)


# ---------------------------------------------------------------- 동영상
def _iso_time(s: str) -> int | None:
    m = re.match(r"\s*(\d{4})-?(\d\d)-?(\d\d)[T ](\d\d):?(\d\d):?(\d\d)", s)
    try:
        return wall(datetime(*map(int, m.groups()))) if m else None
    except ValueError:
        return None


def _iso_place(out: dict, s: str):
    m = re.match(r"([+-]\d+\.?\d*)([+-]\d+\.?\d*)", s or "")
    if m and (abs(float(m[1])) > 1e-6 or abs(float(m[2])) > 1e-6):
        out["lat"], out["lon"] = float(m[1]), float(m[2])


def mp4_meta(f, size: int, mtime: float) -> dict:
    out: dict = {}
    made = 0

    def walk(off, end):
        while off + 8 <= end:
            f.seek(off)
            h = f.read(16)
            if len(h) < 8:
                return
            n, kind = struct.unpack(">I4s", h[:8])
            head = 8
            if n == 1 and len(h) == 16:
                n, head = struct.unpack(">Q", h[8:16])[0], 16
            elif n == 0:
                n = end - off
            if n < head:
                return
            yield kind, off + head, off + n
            off += n

    def read(s, e, cap=1 << 20):
        f.seek(s)
        return f.read(min(e - s, cap))

    def keys(s, e):                                          # 애플과 안드로이드가 기기 이름, 위치, 시각을 적는 자리
        b = read(s, e)
        start = 4 if b[4:8] not in (b"hdlr", b"keys", b"ilst") else 0
        names, found = [], {}
        for k, a, z in _boxes(b, start, len(b)):
            if k == b"keys":
                names = [b[p + 0:q].decode("utf-8", "replace") for _, p, q in _boxes(b, a + 8, z)]
            elif k == b"ilst":
                for k2, p, q in _boxes(b, a, z):
                    i = int.from_bytes(k2, "big")
                    for k3, x, y in _boxes(b, p, q):
                        if k3 == b"data" and 1 <= i <= len(names):
                            found[names[i - 1]] = b[x + 8:y].decode("utf-8", "replace")
            elif k == b"xml " and b"NonRealTimeMeta" in b[a:z]:
                sony(b[a:z])
        t = _iso_time(found.get("com.apple.quicktime.creationdate", ""))
        if t is not None:
            out["taken"], out["tsrc"], out["exact"] = t, "video", True
        for name, to in (("make", "make"), ("model", "model"), ("software", "soft")):
            if found.get("com.apple.quicktime." + name):
                out[to] = found["com.apple.quicktime." + name]
        _iso_place(out, found.get("com.apple.quicktime.location.ISO6709", ""))
        if any(n.startswith("com.android") for n in names):
            out.setdefault("make", "Android")

    def sony(x: bytes):                                      # 소니 캠코더와 카메라가 붙이는 글
        m = re.search(rb'CreationDate value="([^"]+)"', x)
        if m and _iso_time(m[1].decode()) is not None:
            out["taken"], out["tsrc"], out["exact"] = _iso_time(m[1].decode()), "video", True
        m = re.search(rb'Device manufacturer="([^"]*)" modelName="([^"]*)"', x)
        if m:
            out["make"], out["model"] = m[1].decode(), m[2].decode()

    def moov(s, e):
        nonlocal made
        for k, a, z in walk(s, e):
            if k == b"mvhd":
                b = read(a, z)
                if b[0] == 1:
                    made, scale, dur = struct.unpack(">Q8xIQ", b[4:32])
                else:
                    made, scale, dur = struct.unpack(">I4xII", b[4:20])
                if scale and dur and dur != 0xFFFFFFFF:
                    out["dur"] = dur / scale
            elif k == b"trak":
                for k2, a2, z2 in walk(a, z):
                    if k2 == b"tkhd":
                        b = read(a2, z2)
                        p = 88 if b[0] == 1 else 76
                        w, h = [v / 65536 for v in struct.unpack(">II", b[p:p + 8])]
                        if w * h > out.get("w", 0) * out.get("h", 0):
                            m = struct.unpack(">ii", b[p - 36:p - 28])
                            out["w"], out["h"] = (int(h), int(w)) if m[0] == 0 and m[1] else (int(w), int(h))
            elif k == b"meta":
                keys(a, z)
            elif k == b"udta":
                b = read(a, z)
                for k2, a2, z2 in _boxes(b, 0, len(b)):
                    v = b[a2 + 4:z2].decode("utf-8", "replace").strip("\0 ")
                    if k2 == b"\xa9xyz":
                        _iso_place(out, v)
                    elif k2 == b"\xa9mak":
                        out.setdefault("make", v)
                    elif k2 == b"\xa9mod":
                        out.setdefault("model", v)
                    elif k2 == b"meta":
                        keys(a + a2, a + z2)

    for k, a, z in walk(0, size):
        if k == b"moov":
            moov(a, min(z, size))
        elif k == b"meta":
            keys(a, min(z, size))
    if "taken" not in out and made > QT_EPOCH + 315619200:
        utc = made - QT_EPOCH
        as_local = utc - _offset(utc)                        # 시계를 UTC 가 아니라 그 나라 시각으로 적는 기기도 있다
        near = lambda t: abs(t - mtime) < 900 + out.get("dur", 0)  # noqa: E731
        out["taken"] = utc if near(as_local) and not near(utc) else wall_from_epoch(utc)
        out["tsrc"] = "video"
    return out


def _offset(t: float) -> int:
    try:
        return int((datetime.fromtimestamp(t) - datetime.fromtimestamp(t, timezone.utc).replace(tzinfo=None)) / timedelta(seconds=1))
    except (OverflowError, OSError, ValueError):
        return 0


_MAKERS = {0x0103: "Panasonic", 0x0108: "Sony", 0x1011: "Canon", 0x1104: "JVC"}


def mts_meta(f, size: int) -> dict:
    """캠코더의 AVCHD 영상(.MTS). 찍은 시각이 영상 신호 안에 적혀 있다."""
    out: dict = {}
    b = f.read(3 << 20)
    step = 192 if len(b) > 400 and b[4] == 0x47 and b[196] == 0x47 else 188
    lead = step - 188

    def scan(b, first):
        by_pid: dict[int, bytearray] = {}
        pts = []
        start = 0
        if not first:                                        # 끝부분을 읽을 때는 묶음의 시작을 찾는다
            while start < min(len(b), 600) and not (len(b) > start + lead + step * 2 and b[start + lead] == 0x47 and b[start + lead + step] == 0x47):
                start += 1
        for p in range(start + lead, len(b) - 187, step):
            if b[p] != 0x47:
                continue
            pid, flags, unit = (b[p + 1] & 31) << 8 | b[p + 2], b[p + 3], b[p + 1] & 0x40
            q = p + 4 + (b[p + 4] + 1 if flags & 0x20 else 0)
            if not flags & 0x10 or q >= p + 188:
                continue
            pay = b[q:p + 188]
            if unit and pay[:3] == b"\0\0\1" and 0xE0 <= pay[3] <= 0xEF:
                if pay[7] & 0x80 and len(pay) > 14:
                    v = pay[9:14]
                    pts.append((v[0] >> 1 & 7) << 30 | v[1] << 22 | (v[2] >> 1) << 15 | v[3] << 7 | v[4] >> 1)
                by_pid.setdefault(pid, bytearray())
            if first and pid in by_pid and len(by_pid[pid]) < 1 << 20:
                by_pid[pid] += pay
        return by_pid, pts

    streams, pts = scan(b, True)
    for es in streams.values():
        i = es.find(b"MDPM")
        if i < 0:
            continue
        d = bytes(es[i + 4:i + 400]).replace(b"\0\0\3", b"\0\0")
        tags = {d[1 + 5 * k]: d[2 + 5 * k:6 + 5 * k] for k in range(min(d[0], 70)) if len(d) >= 6 + 5 * k}
        if 0x18 in tags and 0x19 in tags:
            n = [int(f"{x:02x}") if x & 15 < 10 and x >> 4 < 10 else -1 for x in tags[0x18][1:] + tags[0x19]]
            try:
                out["taken"], out["tsrc"], out["exact"] = wall(datetime(n[0] * 100 + n[1], *n[2:])), "sei", True
            except ValueError:
                pass
        if 0xE0 in tags:
            out["make"] = _MAKERS.get(int.from_bytes(tags[0xE0][:2], "big"), "")
        break
    if size > 4 << 20:
        f.seek(-(2 << 20), 2)
        pts += scan(f.read(), False)[1]
    if len(pts) > 1:
        out["dur"] = ((max(pts) - pts[0]) & (1 << 33) - 1) / 90000
    return out


# ---------------------------------------------------------------- 파일 이름과 폴더 이름
_FULL = re.compile(r"(?<!\d)(19[89]\d|20\d\d)[-_.: ]?(0[1-9]|1[0-2])[-_.: ]?(0[1-9]|[12]\d|3[01])(?:[ _T.\-]|at|에서|오전|오후|\s)*([01]\d|2[0-3])[-_.: ]?([0-5]\d)[-_.: ]?([0-5]\d)(?!\d{4})")
_DAY = re.compile(r"(?<!\d)(19[89]\d|20\d\d)([-_.]?)(0[1-9]|1[0-2])\2(0[1-9]|[12]\d|3[01])(?!\d)")
_EPOCH = re.compile(r"(?<!\d)(1[0-9]{9})(\d{3})(?!\d)")
_YMD_DIR = re.compile(r"^(19[89]\d|20\d\d)([-_. ]?)(0[1-9]|1[0-2])\2(0[1-9]|[12]\d|3[01])(?!\d)")
_YM_DIR = re.compile(r"^(19[89]\d|20\d\d)(?:[-_. ]?(0[1-9]|1[0-2])|[-_.]([1-9]))(?!\d)")
_YM_KO = re.compile(r"^(19[89]\d|20\d\d)년 ?(1[0-2]|0?[1-9])월(?: ?(\d\d?)일)?")
_YEAR_DIR = re.compile(r"^(19[89]\d|20\d\d)년?$")
_ONLY_MONTH = re.compile(r"^(1[0-2]|0?[1-9])월?$")


def name_date(name: str) -> int | None:
    m = _FULL.search(name)
    if m:
        try:
            h = int(m[4]) + (12 if "오후" in m[0] and int(m[4]) < 12 else 0) - (12 if "오전" in m[0] and int(m[4]) == 12 else 0)
            t = wall(datetime(int(m[1]), int(m[2]), int(m[3]), h, int(m[5]), int(m[6])))
            if sane(t):
                return wall_from_epoch(t) if name.startswith("PXL_") else t      # 픽셀은 이름을 UTC 로 짓는다
        except ValueError:
            pass
    m = _DAY.search(name)
    if m:
        try:
            t = wall(datetime(int(m[1]), int(m[3]), int(m[4]), 12))
            if sane(t):
                return t
        except ValueError:
            pass
    m = _EPOCH.search(name)
    if m and sane(int(m[1])) and int(m[1]) > 1_100_000_000:
        return wall_from_epoch(int(m[1]))
    return None


def dir_month(rel_dir: str) -> tuple[int, int, int] | None:
    """폴더 이름이 말하는 (연, 월, 일 또는 0). '2026-08', '2026년 8월', '2019-08-12 워크샵', '2024/03' 을 안다."""
    parts = rel_dir.split("/")
    for i in range(len(parts) - 1, -1, -1):
        p = parts[i]
        if m := _YMD_DIR.match(p):
            return int(m[1]), int(m[3]), int(m[4])
        if m := _YM_DIR.match(p):
            return int(m[1]), int(m[2] or m[3]), 0
        if m := _YM_KO.match(p):
            return int(m[1]), int(m[2]), int(m[3] or 0)
        if i and _ONLY_MONTH.match(p) and _YEAR_DIR.match(parts[i - 1]):
            return int(parts[i - 1][:4]), int(_ONLY_MONTH.match(p)[1]), 0
    return None


# ---------------------------------------------------------------- 한 파일
def read(path: str, kind: str, size: int, mtime: float) -> dict:
    ext = os.path.splitext(path)[1].lower()
    out: dict = {}
    with open(path, "rb") as f:
        if kind == "video":
            if ext in (".mts", ".m2ts"):
                out = mts_meta(f, size)
            else:
                b = f.read(12)
                if b[4:8] in (b"ftyp", b"moov", b"mdat", b"wide", b"free", b"skip", b"pnot"):
                    out = mp4_meta(f, size, mtime)
                else:
                    out["later"] = True                      # avi, wmv, mkv 는 분석할 때 읽는다
        else:
            b = f.read(HEAD)
            if b[:2] == b"\xff\xd8":
                out = jpeg_meta(b)
            elif b[:8] == b"\x89PNG\r\n\x1a\n":
                out = png_meta(b)
            elif kind == "raw":
                out = raw_meta(f, b, size)
            elif b[4:8] == b"ftyp":
                out = heif_meta(f, b)
            elif b[:4] in (b"II*\0", b"MM\0*"):
                out = raw_meta(f, b, size)
            elif b[:6] in (b"GIF87a", b"GIF89a"):
                out["w"], out["h"] = struct.unpack("<HH", b[6:10])
            elif b[:2] == b"BM":
                out["w"], out["h"] = struct.unpack("<ii", b[18:26])
                out["h"] = abs(out["h"])
            elif b[:4] == b"RIFF" and b[8:12] == b"WEBP":
                k = b[12:16]
                if k == b"VP8X":
                    out["w"], out["h"] = 1 + int.from_bytes(b[24:27], "little"), 1 + int.from_bytes(b[27:30], "little")
                elif k == b"VP8 ":
                    out["w"], out["h"] = [v & 0x3FFF for v in struct.unpack("<HH", b[26:30])]
                elif k == b"VP8L":
                    v = int.from_bytes(b[21:25], "little")
                    out["w"], out["h"] = (v & 0x3FFF) + 1, (v >> 14 & 0x3FFF) + 1
    if out.get("orient") in (5, 6, 7, 8) and "w" in out:
        out["w"], out["h"] = out["h"], out["w"]
    if "taken" in out and not sane(out["taken"]):
        out["badclock"] = out.pop("taken")
        out.pop("tsrc", None)
    return out


_RESET = {(1980, 1, 1), (1970, 1, 1), (1979, 12, 31), (2000, 1, 1), (2001, 1, 1), (2002, 1, 1), (2003, 1, 1), (2004, 1, 1),
          (2005, 1, 1), (2006, 1, 1), (2007, 1, 1), (2008, 1, 1), (2009, 1, 1), (2010, 1, 1), (2012, 1, 1)}


def settle(m: dict, name: str, mtime: float) -> tuple[int, str, int]:
    """(찍은 때, 어디서 알았나, 의심) — 촬영 기록, 파일 이름, 수정한 날짜 순서로 믿는다.
    의심: 0 없음, 1 수정한 날짜뿐, 2 카메라 시계가 처음 상태였던 것 같음"""
    t = m.get("taken")
    named = name_date(name)
    if t is not None:
        d = datetime.fromtimestamp(t, timezone.utc)
        if (d.year, d.month, d.day) in _RESET and not m.get("exact"):
            if named and abs(named - t) > 3 * 86400:
                return named, "name", 0
            return t, m.get("tsrc", "exif"), 2
        return t, m.get("tsrc", "exif"), 0
    if named is not None:
        return named, "name", 0
    return wall_from_epoch(mtime), "mtime", 1
