"""이름표에 sort 라고 적힌 사진 상자. 프로그램의 모든 그림을 여기서 만든다.

    python tools/icon.py [미리보기.png]      # fonttools brotli pillow playwright 와 크롬이 있어야 한다

만드는 것: app/sortbox/web/icon.svg, launcher/winres/icon.ico, launcher/frontend/index.html 안의 그림.
글자는 화면에 쓰는 글꼴(Wanted Sans)의 윤곽이라 글꼴이 없는 곳에서도 똑같이 보인다.
크기마다 그림이 다르다: 48 이상은 사진이 보이게, 24~40 은 이름표를 넓혀 글자를 키우고, 16 과 20 은 점을 하나씩 찍는다."""
from __future__ import annotations

import io
import os
import re
import struct
import sys

from fontTools.pens.boundsPen import BoundsPen
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen
from fontTools.ttLib import TTFont
from fontTools.varLib.instancer import instantiateVariableFont
from PIL import Image, ImageDraw
from playwright.sync_api import sync_playwright

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "app", "sortbox", "web")
DEEP, INK, CREAM, AMBER, MINT, TEAL, PINE = "#0b4f52", "#083b3f", "#f6f8f2", "#f5b041", "#5fd3c5", "#2fbcac", "#12877c"


def name(weight: int, left: float, right: float, base: float, track: int = -30, text: str = "sort") -> str:
    """왼쪽과 오른쪽 끝에 꼭 맞춘 글자 윤곽"""
    f = instantiateVariableFont(TTFont(os.path.join(WEB, "wanted-sans.woff2")), {"wght": weight})
    glyphs, cmap, x, row = f.getGlyphSet(), f.getBestCmap(), 0, []
    for ch in text:
        g = cmap[ord(ch)]
        box = BoundsPen(glyphs)
        glyphs[g].draw(box)
        row.append((g, x, box.bounds))
        x += glyphs[g].width + track
    first = row[0][1] + row[0][2][0]
    k = (right - left) / (row[-1][1] + row[-1][2][2] - first)
    out = ""
    for g, x, _ in row:
        p = SVGPathPen(glyphs, ntos=lambda v: f"{v:.1f}".rstrip("0").rstrip("."))
        glyphs[g].draw(TransformPen(p, (k, 0, 0, -k, left + (x - first) * k, base)))
        out += p.getCommands()
    return f'<path fill="{INK}" d="{out}"/>'


def big(back: str = DEEP) -> str:
    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><rect width="256" height="256" rx="54" fill="{back}"/>
<g transform="rotate(-8 88 78)"><rect x="42" y="24" width="92" height="108" rx="9" fill="#fff"/><path fill="{AMBER}" d="M51 33h74v90h-74z"/><circle cx="103" cy="56" r="11" fill="#fff"/></g>
<g transform="rotate(7 168 76)"><rect x="122" y="22" width="92" height="108" rx="9" fill="#fff"/><path fill="{MINT}" d="M131 31h74v90h-74z"/><path fill="{PINE}" d="M131 96l24-32 17 21 9-10 24 30v20h-74z"/></g>
<rect x="16" y="102" width="224" height="130" rx="18" fill="{TEAL}"/><rect x="28" y="116" width="200" height="102" rx="9" fill="{CREAM}"/>{name(850, 40, 216, 194)}</svg>'''


def middle() -> str:
    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><rect width="256" height="256" rx="48" fill="{DEEP}"/>
<rect x="42" y="22" width="84" height="110" rx="8" fill="{AMBER}" transform="rotate(-6 84 80)"/><rect x="130" y="20" width="84" height="110" rx="8" fill="{MINT}" transform="rotate(6 172 78)"/>
<rect x="6" y="92" width="244" height="142" rx="18" fill="{CREAM}"/>{name(800, 16, 240, 197)}</svg>'''


DOTS = {
    16: """
................
................
...aaaa.mmmm....
...aaaa.mmmm....
...aaaa.mmmm....
................
............#...
............#...
.###.###.##.###.
.#...#.#.#...#..
.###.#.#.#...#..
...#.#.#.#...#..
.###.###.#...##.
................
................
................""",
    20: """
....................
....................
....aaaaa.mmmmm.....
....aaaaa.mmmmm.....
....aaaaa.mmmmm.....
....aaaaa.mmmmm.....
....................
................#...
................#...
.####.####.###.###..
.#....#..#.#....#...
.#....#..#.#....#...
.####.#..#.#....#...
....#.#..#.#....#...
....#.#..#.#....#...
.####.####.#....###.
....................
....................
....................
....................""",
}


def rgb(c: str) -> tuple[int, int, int]:
    return int(c[1:3], 16), int(c[3:5], 16), int(c[5:7], 16)


def dots(n: int) -> Image.Image:
    rows, k = DOTS[n].split(), 16
    assert len(rows) == n and all(len(r) == n for r in rows)
    edge = Image.new("L", (n * k, n * k), 0)
    ImageDraw.Draw(edge).rounded_rectangle((0, 0, n * k - 1, n * k - 1), n / 5.2 * k, fill=255)
    im = Image.new("RGB", (n, n), rgb(DEEP))
    for y, row in enumerate(rows):
        for x, c in enumerate(row):
            if c != ".":
                im.putpixel((x, y), {"#": (255, 255, 255), "a": rgb(AMBER), "m": rgb(MINT)}[c])
    im.putalpha(edge.resize((n, n), Image.LANCZOS))
    return im


def dib(im: Image.Image) -> bytes:
    """작은 크기는 어느 프로그램에서나 읽히는 옛 방식(BGRA 와 가림판)으로 넣는다"""
    w, h = im.size
    r, g, b, a = im.transpose(Image.FLIP_TOP_BOTTOM).split()
    line = (w + 31) // 32 * 4
    mask = bytearray(line * h)
    for i, v in enumerate(a.get_flattened_data()):
        if v < 128:
            mask[i // w * line + i % w // 8] |= 0x80 >> i % w % 8
    return struct.pack("<IiiHHIIiiII", 40, w, h * 2, 1, 32, 0, w * h * 4 + len(mask), 0, 0, 0, 0) + Image.merge("RGBA", (b, g, r, a)).tobytes() + bytes(mask)


def png(im: Image.Image) -> bytes:
    out = io.BytesIO()
    im.save(out, "PNG", optimize=True)
    return out.getvalue()


def main() -> None:
    with sync_playwright() as p:
        browser = p.chromium.launch(executable_path=os.environ.get("CHROME", "/usr/bin/google-chrome"), args=["--no-sandbox"])
        page = browser.new_page()

        def draw(svg: str, n: int) -> Image.Image:
            """네 배로 그려 줄인다. 처음부터 그 크기로 그리는 것보다 가장자리가 고르다"""
            page.set_viewport_size({"width": n * 4, "height": n * 4})
            page.set_content(f"<style>*{{margin:0}}svg{{width:{n * 4}px;height:{n * 4}px;display:block}}</style>{svg}")
            return Image.open(io.BytesIO(page.screenshot(omit_background=True))).convert("RGBA").resize((n, n), Image.LANCZOS)

        full, wide = big(), middle()
        images = [dots(16), dots(20)] + [draw(wide, n) for n in (24, 30, 32, 36, 40)] + [draw(full, n) for n in (48, 60, 64, 72, 80, 96, 128, 256)]
        browser.close()

    data = [dib(im) if im.width <= 64 else png(im) for im in images]
    at = 6 + 16 * len(images)
    head = struct.pack("<HHH", 0, 1, len(images))
    for im, d in zip(images, data):
        head += struct.pack("<BBBBHHII", im.width % 256, im.height % 256, 0, 0, 1, 32, len(d), at)
        at += len(d)
    with open(os.path.join(ROOT, "launcher", "winres", "icon.ico"), "wb") as f:
        f.write(head + b"".join(data))
    with open(os.path.join(WEB, "icon.svg"), "w", encoding="utf-8") as f:
        f.write(full + "\n")
    path = os.path.join(ROOT, "launcher", "frontend", "index.html")
    with open(path, encoding="utf-8") as f:
        html = f.read()
    html = re.sub(r"<svg.*?</svg>", lambda _: big("rgba(255,255,255,.08)").replace("<svg ", '<svg aria-hidden="true" '), html, count=1, flags=re.S)
    with open(path, "w", encoding="utf-8") as f:
        f.write(html)

    if len(sys.argv) > 1:                                    # 밝은 바탕과 어두운 바탕에 나란히 놓고 본다
        sheet = Image.new("RGB", (1560, 640), (243, 243, 243))
        ImageDraw.Draw(sheet).rectangle((0, 320, 1560, 640), fill=(32, 32, 32))
        for y in (20, 340):
            x = 20
            for im in reversed(images):
                sheet.paste(im, (x, y), im)
                x += im.width + 18
        sheet.save(sys.argv[1])


if __name__ == "__main__":
    main()
