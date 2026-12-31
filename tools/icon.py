"""화면의 icon.svg 로 SortBox.exe 의 그림(icon.ico)을 만든다. 크롬이 있어야 한다."""
import io
import os
import sys

from PIL import Image
from playwright.sync_api import sync_playwright

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
svg = open(os.path.join(ROOT, "app", "sortbox", "web", "icon.svg"), encoding="utf-8").read()
with sync_playwright() as p:
    b = p.chromium.launch(executable_path=os.environ.get("CHROME", "/usr/bin/google-chrome"), args=["--no-sandbox"])
    pg = b.new_page(viewport={"width": 1024, "height": 1024})
    pg.set_content(f"<style>*{{margin:0}}svg{{width:1024px;height:1024px;display:block}}</style>{svg}")
    im = Image.open(io.BytesIO(pg.screenshot(omit_background=True))).convert("RGBA")
    b.close()
out = os.path.join(ROOT, "launcher", "winres", "icon.ico")
im.resize((256, 256), Image.LANCZOS).save(out, sizes=[(s, s) for s in (16, 20, 24, 32, 40, 48, 64, 128, 256)], append_images=[im.resize((s, s), Image.LANCZOS) for s in (16, 20, 24, 32, 40, 48, 64, 128)])
print(out, os.path.getsize(out), file=sys.stderr)
