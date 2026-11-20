"""앱 아이콘(app.ico) 만들기: 파도 위 돋보기."""
from PIL import Image, ImageDraw
S = 256
im = Image.new("RGBA", (S, S), (0, 0, 0, 0)); d = ImageDraw.Draw(im)
d.rounded_rectangle([8, 8, S - 8, S - 8], 48, fill=(11, 107, 203))
for k, y in enumerate((150, 185)):
    pts = [(x, y + 14 * __import__("math").sin((x + k * 30) / 22)) for x in range(20, S - 19, 4)]
    d.line(pts, fill=(255, 255, 255, 200 - k * 60), width=10)
d.ellipse([60, 40, 170, 150], outline=(255, 255, 255), width=18)
d.line([(155, 135), (205, 185)], fill=(255, 255, 255), width=24)
im.save("app.ico", sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
