"""빌드한 프로그램이 제대로 도는지 스스로 점검 (GitHub Actions 빌드 확인용).

사용: USBPhotoFinder.exe --selftest 결과파일.txt
"""
from __future__ import annotations

import os
import sys
import tempfile
import traceback

import numpy as np
from PIL import Image, ImageDraw, ImageFilter


def _scene(seed: int) -> Image.Image:
    rng = np.random.default_rng(seed)
    base = rng.integers(0, 255, (12, 18, 3)).astype(np.uint8)
    im = Image.fromarray(base).resize((1500, 1000), Image.BICUBIC)
    d = ImageDraw.Draw(im)
    for _ in range(60):
        x, y = rng.integers(0, 1500), rng.integers(0, 1000)
        r = int(rng.integers(10, 120))
        c = tuple(int(v) for v in rng.integers(0, 255, 3))
        if rng.random() < 0.5:
            d.ellipse([x - r, y - r, x + r, y + r], fill=c, outline=(0, 0, 0), width=3)
        else:
            d.rectangle([x - r, y - r // 2, x + r, y + r // 2], fill=c, outline=(255, 255, 255), width=3)
    return im.filter(ImageFilter.GaussianBlur(0.8))


def run(out_path: str) -> int:
    log = []
    ok = True
    try:
        import av
        import pillow_heif  # noqa: F401
        import rawpy  # noqa: F401

        from . import media
        from .search import SAME, Searcher, SearchOptions

        tmp = tempfile.mkdtemp(prefix="pf_selftest_")
        drive = os.path.join(tmp, "드라이브 테스트")
        os.makedirs(os.path.join(drive, "하위폴더"))
        imgs = [_scene(i) for i in range(12)]
        for i, im in enumerate(imgs):
            im.save(os.path.join(drive, f"사진_{i:02d}.jpg"), quality=90)
        t = imgs[5]
        t.resize((600, 400)).save(os.path.join(drive, "하위폴더", "축소.jpg"), quality=60)
        t.crop((300, 200, 1200, 800)).save(os.path.join(drive, "하위폴더", "잘라냄.png"))
        t.save(os.path.join(drive, "하위폴더", "아이폰.heic"))
        # 동영상
        vp = os.path.join(drive, "하위폴더", "영상.mp4")
        c = av.open(vp, "w")
        s = c.add_stream("mpeg4", rate=24)
        s.width, s.height, s.pix_fmt = 960, 640, "yuv420p"
        for im in (imgs[1], t, imgs[2]):
            fr = im.resize((960, 640))
            for _ in range(36):
                for p in s.encode(av.VideoFrame.from_image(fr)):
                    c.mux(p)
        for p in s.encode():
            c.mux(p)
        c.close()
        # 질문: 화면 캡처처럼 검은 여백 + 상태바
        q = Image.new("RGB", (900, 1800), (0, 0, 0))
        q.paste(t.resize((900, 600)), (0, 600))
        ImageDraw.Draw(q).rectangle([0, 0, 900, 90], fill=(30, 30, 30))
        opts = SearchOptions(roots=[drive], use_cache=False)
        res = Searcher(media.open_query_image(q), opts).run()
        names = {os.path.basename(r.path): r for r in res}
        log.append("결과: " + ", ".join(f"{n}={r.category}/{r.score}" for n, r in names.items()))
        for need in ("사진_05.jpg", "축소.jpg", "잘라냄.png", "아이폰.heic", "영상.mp4"):
            r = names.get(need)
            if r is None or r.category != SAME:
                ok = False
                log.append(f"실패: {need} 를 같은 사진으로 찾지 못함")
        wrong = [n for n, r in names.items() if r.category == SAME and n.startswith("사진_") and n != "사진_05.jpg"]
        if wrong:
            ok = False
            log.append(f"실패: 다른 사진을 같은 사진으로 판정 {wrong}")

        # ---- 정리 기능 점검: 얼굴 모델, 글 AI, 지역 이름, 분석·묶기
        from . import faces as F
        from .analyzer import Analyzer
        from .library import Library
        from .organize import Organizer, default_categories
        from .places import place_name
        from .textclip import TextEmbedder

        F.detect(t)
        te = TextEmbedder().embed(["a photo of surfing", "a receipt"])
        log.append(f"글 AI: {te.shape}")
        pn = place_name(35.1785, 129.2003)
        log.append(f"지역 이름: {pn}")
        if pn != "부산 해운대구 송정동":
            ok = False
            log.append("실패: 지역 이름")
        lib = Library(os.path.join(tmp, "lib.sqlite"))
        st = Analyzer(drive, lib).run()
        log.append(f"분석: {st}")
        org = Organizer(lib)
        n = org.load(drive)
        org.people()
        cats, none = org.categories(default_categories())
        ev = org.events(3, True)
        log.append(f"정리: 사진 {n}, 분류 {sum(len(c.pids) for c in cats)}, 이벤트 {len(ev)}")
        if n < 15 or st.get("errors"):
            ok = False
            log.append("실패: 분석")
    except Exception:
        ok = False
        log.append(traceback.format_exc())
    log.append("SELFTEST " + ("OK" if ok else "FAIL"))
    with open(out_path, "w", encoding="utf-8") as f:
        f.write("\n".join(log))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(run(sys.argv[1] if len(sys.argv) > 1 else "selftest.txt"))
