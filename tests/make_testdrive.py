"""테스트용 가짜 USB 드라이브 만들기."""
import io, os, random, shutil, sys
import numpy as np, piexif, av
from PIL import Image, ImageDraw, ImageEnhance, ImageFilter
import pillow_heif
pillow_heif.register_heif_opener()
random.seed(1)
SRC = "/tmp/testdrive/src"; D = "/tmp/testdrive/drive"
shutil.rmtree(D, ignore_errors=True)
for sub in ["DCIM/100CANON", "사진/2024 여름", "백업/복사본", "스크린샷", "동영상", "아이폰"]:
    os.makedirs(os.path.join(D, sub), exist_ok=True)

def save_with_thumb(img, path, orient=1, q=92):
    th = img.copy(); th.thumbnail((160, 160))
    b = io.BytesIO(); th.save(b, "JPEG", quality=80)
    exif = {"0th": {piexif.ImageIFD.Orientation: orient, piexif.ImageIFD.Make: b"Canon"},
            "Exif": {}, "1st": {piexif.ImageIFD.JPEGInterchangeFormat: 0, piexif.ImageIFD.JPEGInterchangeFormatLength: 0},
            "thumbnail": b.getvalue(), "GPS": {}}
    img.save(path, "JPEG", quality=q, exif=piexif.dump(exif))

def phone_ui(img, w=1170, h=2532, png=True):
    c = Image.new("RGB", (w, h), (0, 0, 0)); d = ImageDraw.Draw(c)
    s = w / img.width; im = img.resize((w, int(img.height * s)))
    y = (h - im.height) // 2; c.paste(im, (0, y))
    d.rectangle([0, 0, w, 140], fill=(20, 20, 20)); d.text((40, 50), "9:41   LTE  87%", fill=(255, 255, 255))
    d.rectangle([0, h - 260, w, h], fill=(25, 25, 25))
    for i in range(4): d.ellipse([120 + i * 260, h - 190, 200 + i * 260, h - 110], fill=(200, 200, 200))
    return c

files = sorted(os.listdir(SRC)); imgs = {f: Image.open(os.path.join(SRC, f)).convert("RGB") for f in files}
# 1) 원본 (EXIF 썸네일 포함) — 일부는 세로 회전 태그
for i, f in enumerate(files):
    im = imgs[f]
    if i % 7 == 0:
        save_with_thumb(im.transpose(Image.ROTATE_90), f"{D}/DCIM/100CANON/IMG_{i:04d}.JPG", orient=6)  # 저장은 눕혀서, 태그로 세움
    else:
        save_with_thumb(im, f"{D}/DCIM/100CANON/IMG_{i:04d}.JPG")
T = files[3]   # 찾을 대상 사진 (p13.jpg)
print("target", T)
tgt = imgs[T]
# 2) 대상의 여러 변형
shutil.copy(f"{D}/DCIM/100CANON/IMG_0003.JPG", f"{D}/백업/복사본/IMG_0003 (1).JPG")          # 똑같은 사본
tgt.resize((800, 533)).save(f"{D}/사진/2024 여름/카톡사진_축소.jpg", quality=55)            # 축소+압축
phone_ui(tgt).save(f"{D}/스크린샷/Screenshot_20240801.png")                                 # 폰 스크린샷
tgt.crop((300, 150, 1300, 900)).save(f"{D}/사진/2024 여름/잘라낸사진.jpg", quality=85)     # 잘라내기
tgt.transpose(Image.FLIP_LEFT_RIGHT).save(f"{D}/사진/2024 여름/좌우반전.jpg")              # 좌우반전
ImageEnhance.Brightness(tgt).enhance(1.25).save(f"{D}/사진/2024 여름/밝게보정.jpg")        # 보정
tgt.save(f"{D}/아이폰/IMG_5001.HEIC", quality=70)                                           # HEIC
# 비슷한 사진 (연속 촬영 흉내: 살짝 이동+회전+노출)
b1 = tgt.rotate(3, resample=Image.BICUBIC).crop((60, 40, 1560, 1040)).resize((1600, 1067))
ImageEnhance.Brightness(b1).enhance(0.85).save(f"{D}/DCIM/100CANON/IMG_9001.JPG")
b2 = tgt.crop((200, 0, 1600, 933)).resize((1600, 1067)).filter(ImageFilter.GaussianBlur(1.5))
ImageEnhance.Color(b2).enhance(1.4).save(f"{D}/DCIM/100CANON/IMG_9002.JPG")
# 3) 동영상: 다른 사진 2초 → 대상 사진 천천히 확대 3초 → 다른 사진 2초
out = av.open(f"{D}/동영상/여행영상.mp4", "w"); st = out.add_stream("libx264", rate=24); st.width, st.height = 1280, 720; st.pix_fmt = "yuv420p"
def frames(im, n, zoom=False):
    for k in range(n):
        z = 1 + (0.15 * k / n if zoom else 0)
        w, h = im.width / z, im.height / z
        c = im.crop(((im.width - w) / 2, (im.height - h) / 2, (im.width + w) / 2, (im.height + h) / 2)).resize((1280, 720))
        for p in st.encode(av.VideoFrame.from_image(c)): out.mux(p)
frames(imgs[files[20]], 48); frames(tgt, 72, True); frames(imgs[files[40]], 48)
for p in st.encode(): out.mux(p)
out.close()
# 다른 동영상 (대상 없음)
out = av.open(f"{D}/동영상/다른영상.mp4", "w"); st = out.add_stream("libx264", rate=24); st.width, st.height = 1280, 720; st.pix_fmt = "yuv420p"
frames(imgs[files[50]], 48); frames(imgs[files[60]], 48)
for p in st.encode(): out.mux(p)
out.close()
# 4) 질문용 사진들 (드라이브 밖)
Q = "/tmp/testdrive/query"; os.makedirs(Q, exist_ok=True)
phone_ui(tgt, 1080, 2340).save(f"{Q}/q_screenshot.png")
# 모니터를 폰으로 찍은 사진 흉내 (원근 왜곡+흐림+색 틀어짐+노이즈)
import cv2
a = np.asarray(tgt.resize((1200, 800))); h, w = a.shape[:2]
src = np.float32([[0, 0], [w, 0], [w, h], [0, h]]); dst = np.float32([[90, 60], [w - 40, 20], [w - 10, h - 30], [60, h - 80]])
M = cv2.getPerspectiveTransform(src, dst); wa = cv2.warpPerspective(a, M, (w, h), borderValue=(30, 30, 30))
wa = cv2.GaussianBlur(wa, (5, 5), 0).astype(np.int16); wa = wa * np.array([0.9, 1.0, 1.15]) + np.random.normal(0, 8, wa.shape)
Image.fromarray(np.clip(wa, 0, 255).astype(np.uint8)).save(f"{Q}/q_monitor_photo.jpg", quality=80)
tgt.crop((500, 300, 1100, 700)).save(f"{Q}/q_small_crop.jpg")
print("ok", sum(len(fs) for _, _, fs in os.walk(D)), "files")
