"""정리 기능 테스트용 드라이브: 인물 10명×12장, 단체사진, 날짜·GPS 가 다른 여행 사진, 스크린샷."""
import glob, os, random, shutil, io
import piexif
from PIL import Image, ImageDraw
random.seed(3)
D = "/tmp/orgdrive"; shutil.rmtree(D, ignore_errors=True)
os.makedirs(f"{D}/인물"); os.makedirs(f"{D}/여행"); os.makedirs(f"{D}/단체"); os.makedirs(f"{D}/스크린샷")
people = sorted(glob.glob("/tmp/faces/*/"))
def deg(v):
    d = int(v); m = int((v - d) * 60); s = round(((v - d) * 60 - m) * 60 * 100)
    return ((d, 1), (m, 1), (s, 100))
def save(img, path, dt=None, gps=None):
    ex = {"0th": {piexif.ImageIFD.Make: b"TestCam"}, "Exif": {}, "GPS": {}, "1st": {}}
    if dt: ex["Exif"][piexif.ExifIFD.DateTimeOriginal] = dt.encode()
    if gps:
        ex["GPS"] = {1: b"N", 2: deg(gps[0]), 3: b"E", 4: deg(gps[1])}
    img.save(path, "JPEG", quality=90, exif=piexif.dump(ex))
truth = {}
# 인물 사진: 배경 위에 얼굴(250px) 크게 → 1인 사진
for pi, d in enumerate(people):
    name = d.rstrip("/").split("/")[-1]
    for k, f in enumerate(sorted(glob.glob(d + "*.jpg"))[:10]):
        bg = Image.new("RGB", (800, 1000), tuple(random.randint(60, 200) for _ in range(3)))
        face = Image.open(f).resize((500, 500)); bg.paste(face, (150, 200))
        p = f"{D}/인물/{name[:3]}_{k:02d}.jpg"
        save(bg, p, f"2023:0{1 + pi % 9}:{10 + k:02d} 1{k % 10}:00:00")
        truth[os.path.basename(p)] = name
# 단체사진: 2~4명
for g in range(8):
    n = 2 + g % 3
    who = random.sample(people, n)
    bg = Image.new("RGB", (1600, 1000), (90, 140, 190))
    for i, d in enumerate(who):
        f = sorted(glob.glob(d + "*.jpg"))[10 + (g % 2)]
        bg.paste(Image.open(f).resize((330, 330)), (60 + i * 380, 300))
    save(bg, f"{D}/단체/group_{g}.jpg", f"2024:05:05 1{g}:00:00", (35.1785, 129.2003))
    truth[f"group_{g}.jpg"] = "+".join(sorted(x.rstrip('/').split('/')[-1] for x in who))
# 여행: 송정 하루(오전), 같은날 오후 기장, 이틀 뒤 제주, 다음달 도쿄 (풍경 사진)
src = sorted(glob.glob("/tmp/testdrive/src/*.jpg"))
plan = [("2024:08:03 09:%02d:00", (35.1785, 129.2003), 6), ("2024:08:03 17:%02d:00", (35.2445, 129.2222), 4),
        ("2024:08:05 10:%02d:00", (33.4996, 126.5312), 6), ("2024:09:20 14:%02d:00", (35.6895, 139.6917), 5)]
k = 0
for fmt, gps, n in plan:
    for i in range(n):
        save(Image.open(src[k]).convert("RGB"), f"{D}/여행/trip_{k:02d}.jpg", fmt % (i * 7), gps); k += 1
# 연속촬영 3장 (거의 같은 사진, 1초 간격)
base = Image.open(src[40]).convert("RGB")
for i in range(3):
    save(base.rotate(i * 0.6), f"{D}/여행/burst_{i}.jpg", f"2024:08:05 10:59:0{i}", (33.4996, 126.5312))
# 스크린샷 (EXIF 없음, 세로 PNG)
for i in range(3):
    c = Image.new("RGB", (1080, 2340), (245, 245, 245)); dr = ImageDraw.Draw(c)
    for y in range(200, 2200, 90): dr.rectangle([60, y, 60 + random.randint(300, 950), y + 40], fill=(60, 60, 60))
    c.save(f"{D}/스크린샷/Screenshot_2024081{i}-120000.png")
import json; json.dump(truth, open("/tmp/orgdrive_truth.json", "w"), ensure_ascii=False)
print(sum(len(f) for _, _, f in os.walk(D)), "files")
