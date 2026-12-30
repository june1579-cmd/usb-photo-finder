# 시험용 사진과 동영상을 만든다. 사용: python3 media.py <폴더>
# 바다와 하늘을 닮은 그림이고, 찍은 때와 찍은 곳의 시차를 진짜 아이폰처럼 적어 넣는다.
import datetime, math, os, random, subprocess, sys
from PIL import Image, ImageDraw, ImageFilter

out = sys.argv[1]
os.makedirs(out, exist_ok=True)
random.seed(7)
SKY = [((250, 196, 120), (236, 120, 92)), ((140, 200, 236), (230, 242, 248)), ((40, 60, 110), (216, 128, 120)), ((96, 164, 210), (250, 226, 190)), ((180, 206, 214), (240, 240, 232))]


def scene(w, h, n):
    r = random.Random(n)
    a, b = SKY[n % len(SKY)]
    im = Image.new("RGB", (w // 4, h // 4))
    d = ImageDraw.Draw(im)
    W, H = im.size
    line = int(H * (0.42 + 0.16 * r.random()))
    for y in range(line):
        k = y / line
        d.line([(0, y), (W, y)], tuple(int(a[i] + (b[i] - a[i]) * k) for i in range(3)))
    x, y = int(W * r.uniform(0.2, 0.8)), int(line * r.uniform(0.35, 0.8))
    d.ellipse([x - W // 16, y - W // 16, x + W // 16, y + W // 16], (255, 244, 214))
    sea = [(18, 92, 110), (24, 120, 130), (14, 70, 100)][n % 3]
    for y in range(line, H):
        k = (y - line) / max(1, H - line)
        d.line([(0, y), (W, y)], tuple(int(sea[i] + (r.random() * 10) + 40 * k * math.sin(y / (2 + 9 * k) + n)) for i in range(3)))
    for i in range(3 + n % 4):
        y0 = line + (H - line) * (0.35 + 0.18 * i)
        d.line([(x, y0 + 5 * math.sin(x / 17 + i + n)) for x in range(0, W, 3)], (236, 246, 244), width=2 + i)
    if n % 2:
        s = [(W * 0.1, H), (W * 0.45, H * 0.86), (W, H * 0.8), (W, H)]
        d.polygon(s, (226, 200, 160))
    return im.filter(ImageFilter.GaussianBlur(0.6)).resize((w, h), Image.BICUBIC)


def shot(name, when, zone, n, size=(2016, 1512)):
    im = scene(*size, n)
    e = Image.Exif()
    t = when.strftime("%Y:%m:%d %H:%M:%S")
    e[271], e[272], e[306], e[274] = "Apple", "iPhone 13 Pro", t, 1
    x = e.get_ifd(0x8769)
    x[0x9003], x[0x9004], x[0x9010], x[0x9011], x[0x9012] = t, t, zone, zone, zone
    im.save(f"{out}/{name}", quality=88, exif=e)


day = datetime.datetime(2026, 12, 27, 8, 40, 5)
for i in range(26):
    shot(f"IMG_{2001 + i}.JPG", day - datetime.timedelta(days=i * 9.3, hours=i % 7), "+09:00" if i % 6 else "+01:00", i, (1512, 2016) if i % 3 == 1 else (2016, 1512))
try:
    import pillow_heif
    pillow_heif.register_heif_opener()
    for i in range(3):
        shot(f"IMG_{2101 + i}.HEIC", day - datetime.timedelta(days=2 + i, hours=3), "+09:00", 40 + i)
except ImportError:
    pass


def movie(name, when, secs, extra):
    scene(1280, 720, 60 + secs).save("/tmp/still.png")
    subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-loop", "1", "-t", str(secs), "-r", "30", "-i", "/tmp/still.png", "-f", "lavfi", "-t", str(secs), "-i", "sine=frequency=330:sample_rate=44100",
                    *extra, "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", "-metadata", "creation_time=" + when.strftime("%Y-%m-%dT%H:%M:%SZ"), "-movflags", "+faststart", f"{out}/{name}"], check=True)


pan = ["-vf", "scale=1600:-2,crop=1280:720:x='160+160*sin(t)':y=60", "-c:v", "libx264"]
movie("IMG_2201.MOV", day - datetime.timedelta(days=1), 6, [*pan, "-crf", "24"])
movie("IMG_2202.MOV", day - datetime.timedelta(days=33), 3, [*pan, "-crf", "26"])
# 나누어 올릴 만큼 큰 동영상
movie("IMG_2203.MOV", day - datetime.timedelta(days=60), 20, ["-vf", "scale=1600:-2,crop=1280:720:x='160+160*sin(t)':y=60,noise=alls=60:allf=t", "-c:v", "libx264", "-b:v", "40M", "-minrate", "40M", "-maxrate", "40M", "-bufsize", "40M", "-preset", "ultrafast"])
for f in sorted(os.listdir(out)):
    print(f, os.path.getsize(f"{out}/{f}"))
