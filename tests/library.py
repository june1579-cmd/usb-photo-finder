"""시험용 드라이브 두 개를 만든다. 사진은 그려서 만들거나(tests/pics) 공개 예제를 쓰고, 날짜·위치·이름을 여러 가지로 붙인다."""
from __future__ import annotations

import os
import random
import shutil
import struct
import sys
from datetime import datetime, timedelta

import numpy as np
from PIL import Image, ImageDraw, ImageFilter

HERE = os.path.dirname(os.path.abspath(__file__))
PICS = os.path.join(HERE, "pics")
SPOTS = {"송정": (35.1785, 129.2003), "기장": (35.2446, 129.2219), "양양": (37.9743, 128.7600), "서귀포": (33.2450, 126.4120)}


def exif(when: datetime | None, spot=None, make="Apple", model="iPhone 15 Pro") -> bytes:
    x = Image.Exif()
    if make:
        x[0x010F], x[0x0110] = make, model
    if when:
        s = when.strftime("%Y:%m:%d %H:%M:%S")
        x[0x0132] = s
        x.get_ifd(0x8769)[0x9003] = s
        x.get_ifd(0x8769)[0x9004] = s
    if spot:
        la, lo = SPOTS[spot]
        dms = lambda v: (float(int(v)), float(int(v * 60 % 60)), round(v * 3600 % 60, 2))  # noqa: E731
        x.get_ifd(0x8825).update({1: "N", 2: dms(la), 3: "E", 4: dms(lo)})
    return x.tobytes()


def pic(name: str, w=1600) -> Image.Image:
    im = Image.open(os.path.join(PICS, name + ".jpg")).convert("RGB")
    return im.resize((w, round(im.height * w / im.width)), Image.LANCZOS)


def noisy(im: Image.Image, seed: int, shift=0) -> Image.Image:
    """같은 장면을 다시 찍은 것처럼 조금 다르게"""
    r = np.random.default_rng(seed)
    a = np.asarray(im.transform(im.size, Image.AFFINE, (1, 0, shift, 0, 1, shift // 2), Image.BILINEAR), np.float32)
    return Image.fromarray(np.clip(a + r.normal(0, 3, a.shape), 0, 255).astype(np.uint8))


class Drive:
    def __init__(self, root: str):
        self.root = root
        os.makedirs(root, exist_ok=True)

    def path(self, rel: str) -> str:
        p = os.path.join(self.root, *rel.split("/"))
        os.makedirs(os.path.dirname(p), exist_ok=True)
        return p

    def jpg(self, rel: str, im: Image.Image, when=None, spot=None, q=90, make="Apple", model="iPhone 15 Pro", mtime=None):
        ex = exif(when, spot, make, model) if make or when else b""
        im.save(self.path(rel), "JPEG", quality=q, **({"exif": ex} if ex else {}))
        self.time(rel, mtime or when)

    def heic(self, rel: str, im: Image.Image, when, spot=None):
        import pillow_heif

        pillow_heif.register_heif_opener()
        im.save(self.path(rel), "HEIF", quality=80, exif=exif(when, spot))
        self.time(rel, when)

    def png(self, rel: str, im: Image.Image, when: datetime):
        im.save(self.path(rel), "PNG")
        self.time(rel, when)

    def time(self, rel: str, when: datetime | None):
        if when:
            os.utime(self.path(rel), (when.timestamp(),) * 2)

    def video(self, rel: str, names: list[str], when: datetime, seconds=3.0, apple=False, fps=12, size=(640, 480), local=False):
        import av

        p = self.path(rel)
        opt = {"movflags": "use_metadata_tags"} if apple else {}
        with av.open(p, "w", options=opt) as c:
            if apple:
                c.metadata.update({"com.apple.quicktime.make": "Apple", "com.apple.quicktime.model": "iPhone 15 Pro",
                                   "com.apple.quicktime.creationdate": when.strftime("%Y-%m-%dT%H:%M:%S+0900")})
            c.metadata["creation_time"] = (when.astimezone().astimezone(tz=__import__("datetime").timezone.utc)).strftime("%Y-%m-%dT%H:%M:%S.000000Z")
            s = c.add_stream("libx264", rate=fps, options={"preset": "ultrafast"})
            s.width, s.height = size
            n = max(1, int(seconds * fps))
            for i in range(n):
                im = pic(names[min(len(names) - 1, i * len(names) // n)], 700).resize(size)
                for k in s.encode(av.VideoFrame.from_image(im)):
                    c.mux(k)
            for k in s.encode():
                c.mux(k)
        self.time(rel, when)

    def copy(self, a: str, b: str):
        shutil.copy2(self.path(a), self.path(b))

    def grow(self, rel: str, size: int):
        """큰 영상 흉내: 뒤를 빈 칸으로 늘린다(디스크 자리는 거의 쓰지 않는다)."""
        with open(self.path(rel), "r+b") as f:
            f.seek(0, 2)
            n = size - f.tell()
            f.write(struct.pack(">I4sQ", 1, b"free", n))
            f.truncate(size)


def screenshot(im: Image.Image) -> Image.Image:
    s = Image.new("RGB", (1170, 2532), (16, 22, 23))
    w = im.resize((1170, round(im.height * 1170 / im.width)), Image.LANCZOS)
    s.paste(w, (0, (2532 - w.height) // 2))
    d = ImageDraw.Draw(s)
    for x in (90, 520, 950):
        d.ellipse([x, 2360, x + 90, 2450], outline=(220, 220, 220), width=6)
    d.rectangle([70, 60, 230, 90], fill=(235, 235, 235))
    return s


def mts(when: datetime, seconds=6) -> bytes:
    """찍은 시각이 신호 안에 적힌 캠코더 영상의 앞뒤(그림은 없음)"""
    bcd = lambda v: v // 10 << 4 | v % 10  # noqa: E731
    sei = (b"\0\0\1\x06\x05\x2f" + bytes.fromhex("17ee8c60f84d11d98cd60800200c9a66") + b"MDPM\x03"
           + bytes([0x18, 0x93, bcd(when.year // 100), bcd(when.year % 100), bcd(when.month), 0x19, bcd(when.day), bcd(when.hour), bcd(when.minute), bcd(when.second)])
           + b"\xe0\x01\x08\x30\x00\x80")

    def packet(pts, body, unit, cc):
        pes = b""
        if unit:
            t = int(pts * 90000)
            pes = b"\0\0\1\xe0\0\0\x80\x80\x05" + bytes([0x21 | t >> 29 & 14, t >> 22 & 255, 1 | t >> 14 & 254, t >> 7 & 255, 1 | t << 1 & 254])
        pay = (pes + body)[:184]
        stuff = 184 - len(pay)
        head = bytes([0x47, (0x40 if unit else 0) | 0x10, 0x11])
        if stuff:
            ad = bytes([stuff - 1]) + (b"\0" + b"\xff" * (stuff - 2) if stuff > 1 else b"")
            return b"\0\0\0\0" + head + bytes([0x30 | cc]) + ad + pay
        return b"\0\0\0\0" + head + bytes([0x10 | cc]) + pay

    out = packet(1, b"\0\0\0\1\x67" + b"\x11" * 30 + sei[:60], True, 0) + packet(1, sei[60:], False, 1)
    k = 2
    while len(out) < 40000:
        out += packet(1, b"\x55" * 184, False, k & 15)
        k += 1
    return out + packet(1 + seconds, b"\x44" * 100, True, k & 15)


def build(d: Drive, e: Drive, c: Drive | None = None, many: int = 0) -> dict:
    """D: 정리할 외장하드, E: 백업 외장하드, C: PC 사진 폴더. 돌려주는 값은 시험에서 맞춰 볼 답"""
    rnd = random.Random(7)
    T = datetime
    # 1) 이미 날짜 폴더에 있는 아이폰 사진(라이브 포토 짝과 편집 기록 포함)
    t = T(2026, 8, 14, 10, 42, 5)
    d.heic("아이폰 사진/2026-08/20260814_104205_IMG_2231.HEIC", pic("big1"), t, "송정")
    d.video("아이폰 사진/2026-08/20260814_104205_IMG_2231.MOV", ["wave1", "wave2"], t, 2.4, apple=True)
    for i, n in enumerate(["sea1", "sea2", "boards1", "paint1", "group1", "coffee"]):
        d.jpg(f"아이폰 사진/2026-08/2026081{4 + i // 3}_1{i}0000_IMG_22{40 + i}.JPG", pic(n), T(2026, 8, 14 + i // 3, 10 + i), "송정")
    for m, names in ((9, ["food1", "food2", "dog1"]), (10, ["mount1", "stage1", "kid1"]), (11, ["dusk2", "food3", "dog2"]), (12, ["mount2", "paint2", "sky1"])):
        for i, n in enumerate(names):
            d.jpg(f"아이폰 사진/2026-{m:02d}/2026{m:02d}{5 + i * 7:02d}_120000_IMG_3{m}{i}.JPG", pic(n), T(2026, m, 5 + i * 7, 12), ["송정", "기장", None][i % 3])
    # 2) 날짜 폴더 밖
    d.heic("아이폰 백업/새 폴더 (3)/IMG_1188.HEIC", pic("surf1"), T(2025, 10, 3, 17, 5), "기장")
    d.video("아이폰 백업/새 폴더 (3)/IMG_1188.MOV", ["surf1", "surf2"], T(2025, 10, 3, 17, 5), 2.0, apple=True)
    with open(d.path("아이폰 백업/새 폴더 (3)/IMG_1188.AAE"), "w") as f:
        f.write("<plist></plist>")
    d.jpg("아이폰 백업/새 폴더 (3)/IMG_1190.JPG", pic("surf3"), T(2025, 10, 3, 17, 9), "기장")
    d.jpg("카메라/100MSDCF/DSC_0417.JPG", pic("dusk1", 2400), T(2021, 5, 2, 19, 20), None, 95, "SONY", "ILCE-7M4")
    d.jpg("카메라/100MSDCF/DSC_0418.JPG", pic("drone1", 2400), T(2021, 5, 2, 19, 24), None, 95, "SONY", "ILCE-7M4")
    d.jpg("카톡 사진/KakaoTalk_20260714_183022.jpg", pic("group2", 960), None, None, 70, "", "", mtime=T(2026, 7, 14, 18, 30, 25))
    d.video("캠코더/정리 전/C0083.MP4", ["wave1", "surf1", "wave2", "surf3"], T(2026, 12, 6, 14, 3), 9)
    with open(d.path("캠코더/예전/00012.MTS"), "wb") as f:
        f.write(mts(T(2019, 8, 4, 15, 31, 12)))
    d.jpg("제주 여행/IMG_0777.JPG", pic("sky1", 1400), T(2019, 3, 9, 11), "서귀포")          # 뜻을 담아 이름 지은 폴더
    # 3) 날짜를 모르는 것
    im = pic("receipt", 1200)
    im.save(d.path("옛날 사진/스캔0004.jpg"), quality=88)
    d.time("옛날 사진/스캔0004.jpg", T(2017, 6, 1, 9))
    pic("map", 1100).save(d.path("카메라/100MSDCF/DSC_0419.JPG"), quality=90)               # 앞뒤 번호로 짐작할 수 있다
    d.time("카메라/100MSDCF/DSC_0419.JPG", T(2024, 1, 1))
    # 4) 똑같은 파일
    d.copy("아이폰 사진/2026-08/20260814_104205_IMG_2231.HEIC", "내려받기/IMG_2231 (1).HEIC")
    d.copy("아이폰 사진/2026-09/20260905_120000_IMG_390.JPG", "바탕화면/food copy.JPG")
    d.copy("아이폰 사진/2026-09/20260912_120000_IMG_391.JPG", "바탕화면/IMG_391.JPG")
    # 5) 크기만 다른 같은 사진: 카톡 축소본, 화면 캡처, 다시 저장한 것
    d.jpg("카톡 사진/KakaoTalk_20260814_190101.jpg", pic("big1", 960), None, None, 72, "", "", mtime=T(2026, 8, 14, 19, 1))
    d.png("아이폰 사진/2026-08/20260815_080000_IMG_2260.PNG", screenshot(pic("big1")), T(2026, 8, 15, 8))
    d.jpg("내려받기/DSC_0417 (1).JPG", pic("dusk1", 2400), T(2021, 5, 2, 19, 20), None, 60, "SONY", "ILCE-7M4")
    # 6) 연속 촬영
    base = pic("burst3", 1500)
    for i in range(5):
        x = noisy(base, i, i * 6)
        if i == 3:
            x = x.filter(ImageFilter.GaussianBlur(7))
        d.jpg(f"아이폰 사진/2026-09/20260906_1042{5 + i:02d}_IMG_45{i:02d}.JPG", x, T(2026, 9, 6, 10, 42, 5 + i), "송정")
    # 7) 흐리거나 어두운 것
    d.jpg("아이폰 사진/2026-10/20261002_090000_IMG_4600.JPG", pic("boards2").filter(ImageFilter.GaussianBlur(11)), T(2026, 10, 2, 9), "송정")
    d.jpg("아이폰 사진/2026-10/20261002_220000_IMG_4601.JPG", Image.fromarray((np.asarray(pic("night")) * 0.10).astype(np.uint8)), T(2026, 10, 2, 22), "송정")
    # 8) 큰 영상
    d.video("캠코더/2026 여름/C0091.MP4", ["wave2", "surf2", "wave1"], T(2026, 8, 21, 11, 2), 8)
    d.grow("캠코더/2026 여름/C0091.MP4", 2_600_000_000)
    d.video("드론/DJI_0042.MP4", ["drone1", "drone2"], T(2026, 9, 6, 9, 30), 6)
    d.grow("드론/DJI_0042.MP4", 1_300_000_000)
    # 9) 오래된 캡처와 문서
    for i, n in enumerate(["chat", "shot1", "shot2"]):
        s = Image.new("RGB", (1080, 2340), (255, 255, 255))
        s.paste(pic(n, 1080), (0, 300))
        d.png(f"내려받기/Screenshot_2024030{i + 1}-091544.png", s, T(2024, 3, i + 1, 9, 15, 44))
    # 10) 얼굴: 공개 예제 사진(NASA, 아일린 콜린스)을 다르게 자른 것
    face = Image.open(os.path.join(PICS, "face.png")).convert("RGB")
    for i in range(4):
        x = face.crop((10 * i, 4 * i, 440 + 15 * i, 420 + 12 * i)).resize((1200, round(1200 * (416 + 8 * i) / (430 + 5 * i))), Image.LANCZOS)
        d.jpg(f"아이폰 사진/2026-11/202611{10 + i}_100000_IMG_50{i:02d}.JPG", noisy(x, 50 + i), T(2026, 11, 10 + i, 10), "송정")
    # 11) 깨진 파일, 사진이 아닌 파일, 이름이 긴 파일
    with open(d.path("옛날 사진/깨진 사진.jpg"), "wb") as f:
        f.write(b"\xff\xd8\xff\xe0\0\x10JFIF" + bytes(rnd.randrange(256) for _ in range(9000)))
    d.time("옛날 사진/깨진 사진.jpg", T(2016, 5, 5))
    with open(d.path("옛날 사진/메모.txt"), "w") as f:
        f.write("사진이 아님")
    for i in range(many):
        n = ["sea1", "sea2", "mount1", "mount2", "food1", "dog1", "surf1", "wave1", "stage1", "paint1", "kid1", "coffee"][i % 12]
        w = T(2016, 1, 5) + timedelta(hours=rnd.random() * 24 * 365 * 10.9)
        im = pic(n, 900)
        x0, y0 = rnd.randrange(120), rnd.randrange(80)
        im = im.crop((x0, y0, x0 + 760, y0 + 540))
        d.jpg(f"{'사진 모음' if i % 9 else '카메라/DCIM'}/{w:%Y-%m}/{w:%Y%m%d_%H%M%S}_{i}.jpg" if i % 9 else f"카메라/DCIM/IMG_{i:05d}.jpg", noisy(im, i), w, ["송정", "기장", "양양", "서귀포", None][i % 5], 70)
    # 백업: 8~11월은 있고 12월과 캠코더는 없다. 한 폴더는 이름이 다르다
    for rel in sorted(os.listdir(os.path.join(d.root, "아이폰 사진"))):
        if rel < "2026-12":
            shutil.copytree(os.path.join(d.root, "아이폰 사진", rel), os.path.join(e.root, "사진 백업", "폰 " + rel if rel == "2026-10" else rel), dirs_exist_ok=True)
    p = os.path.join(e.root, "사진 백업", "2026-09")
    for f in os.listdir(p)[:2]:                              # 이름도 고친 때도 다르지만 내용은 같다
        os.rename(os.path.join(p, f), os.path.join(p, "바꾼 이름 " + f[-7:]))
        os.utime(os.path.join(p, "바꾼 이름 " + f[-7:]))
    if c:
        c.jpg("다운로드/IMG_9001.JPG", pic("coffee", 1300), T(2025, 3, 2, 9, 15), "송정")
        shutil.copy2(d.path("아이폰 사진/2026-10/20261005_120000_IMG_3100.JPG"), c.path("다운로드/같은 사진.JPG"))
    return {}


if __name__ == "__main__":
    if sys.argv[1] == "--windows":                           # 진짜 드라이브에: library.py --windows X:\\ Y:\\
        build(Drive(sys.argv[2]), Drive(sys.argv[3]))
        print(sum(len(f) for r in sys.argv[2:4] for _, _, f in os.walk(r)), "개")
        raise SystemExit
    out = sys.argv[1]
    shutil.rmtree(out, ignore_errors=True)
    build(Drive(out + "/D"), Drive(out + "/E"), Drive(out + "/C"), int(sys.argv[2]) if len(sys.argv) > 2 else 0)
    print(sum(len(f) for _, _, f in os.walk(out)), "개")
