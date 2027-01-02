"""화면을 실제로 눌러 가며 처음부터 끝까지 해 본다.

  리눅스: python e2e.py <시험 드라이브 폴더> <그림 넣을 폴더>            서버를 직접 켜고 크롬으로 연다
  윈도우: python e2e.py --exe sort.exe D: E: <그림 넣을 폴더>           sort.exe 창에 붙는다

가장 중요한 약속은 '어떤 일을 시켜도 파일이 사라지지 않는다'라서, 일을 하나 마칠 때마다 모든 파일의 내용을 다시 세어 본다.
"""
from __future__ import annotations

import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import time
from collections import Counter

from playwright.sync_api import sync_playwright

HERE = os.path.dirname(os.path.abspath(__file__))
WIN = "--exe" in sys.argv
args = [a for a in sys.argv[1:] if a != "--exe"]
if WIN:
    EXE, D, E, OUT = os.path.abspath(args[0]), args[1] + "\\", args[2] + "\\", args[3]
else:
    LIB, OUT = args[0], args[1]
    D, E = os.path.join(LIB, "D"), os.path.join(LIB, "E")
os.makedirs(OUT, exist_ok=True)
fails: list[str] = []
BIG = 50 << 20


def content(root: str) -> Counter:
    """폴더 안 모든 파일의 내용. 큰 파일은 앞뒤만 본다."""
    c: Counter = Counter()
    for d, _, fs in os.walk(root):
        if "$RECYCLE" in d or "System Volume" in d:
            continue
        for n in fs:
            p = os.path.join(d, n)
            size = os.path.getsize(p)
            h = hashlib.sha256()
            with open(p, "rb") as f:
                h.update(f.read(BIG))
                if size > BIG:
                    f.seek(-(1 << 20), 2)
                    h.update(f.read())
            c[(size, h.hexdigest())] += 1
    return c


def names(root: str) -> set[str]:
    return {os.path.relpath(os.path.join(d, n), root).replace("\\", "/") for d, _, fs in os.walk(root) if "$RECYCLE" not in d and "System Volume" not in d for n in fs}


def ok(what: str, good, extra=""):
    print(("  맞음  " if good else "  틀림  ") + what + (f"  [{extra}]" if extra != "" else ""), flush=True)
    if not good:
        fails.append(f"{what} {extra}")


class Screen:
    def __init__(self, page):
        self.g, self.err, self.no = page, [], 0
        page.on("pageerror", lambda e: self.err.append(str(e)))
        page.on("response", lambda r: self.err.append(f"{r.status} {r.url}") if r.status >= 400 and "/t/" not in r.url else None)

    def shot(self, name: str):
        self.no += 1
        self.g.screenshot(path=os.path.join(OUT, f"{self.no:02d}_{name}.png"))

    def js(self, s: str, *a):
        return self.g.evaluate(s, *a)

    def wait(self, ms=300):
        self.g.wait_for_timeout(ms)

    def go(self, to: str, ms=700):
        self.js("h => go(h)", to)
        self.wait(ms)

    def tap(self, sel: str, ms=350):
        self.g.click(sel, timeout=8000)
        self.wait(ms)

    def until(self, js: str, sec=120):
        t = time.time()
        while time.time() - t < sec:
            if self.js(js):
                return True
            self.wait(150)
        return False

    def job(self, sec=300) -> str:
        """하던 일이 끝날 때까지 기다렸다가 결과 글을 돌려준다"""
        self.until("!document.querySelector('#job').hidden && !!document.querySelector('[data-do=jobEnd]')", sec)
        t = self.g.inner_text("#job")
        return re.sub(r"\s+", " ", t)

    def rest(self):
        """분석이 다 끝나고 화면에도 반영될 때까지"""
        self.until("App.s.look.total && App.s.look.done >= App.s.look.total && !App.s.scan.phase", 400)
        self.wait(2500)

    def tabs(self) -> list[str]:
        return [x.strip() for x in self.g.locator("#tabs strong").all_inner_texts()]


def run(s: Screen):
    g = s.g
    all0 = content(D) + content(E)
    d0, e0 = names(D), names(E)

    print("처음 열었을 때")
    s.until("document.body.dataset.view === 'setup' && !!document.querySelector('[name=p]')")
    s.shot("처음")
    letter, spare = (args[1], args[2]) if WIN else ("D:", "E:")
    ok("드라이브 두 개가 보인다", all(g.locator(".pickers label", has_text=x).count() for x in (letter, spare)), g.locator(".pickers label").count())
    g.locator(".pickers label", has_text=letter).first.locator("input").check()
    s.tap("[data-do=begin]", 600)
    s.shot("훑는중")
    s.rest()
    s.shot("분류")
    t = s.tabs()
    ok("52개를 찾았다", t[0] == "52", t)
    ok("제자리 밖 18개", t[1] == "18", t)
    ok("지울 후보 18개", t[3] == "18", t)

    print("분류")
    g.click(".faces .name.link")
    s.wait()
    g.fill("[name=name]", "아일린")
    g.keyboard.press("Enter")
    s.wait(900)
    ok("이름이 붙었다", g.inner_text(".faces .name") == "아일린")
    s.tap(".faces .pic", 700)
    ok("그 사람 사진 4장", s.js("Views.list.d.n") == 4, s.js("Views.list.d.n"))
    s.go("list/find:" + "%ED%99%94%EB%A9%B4")
    n = s.js("Views.list.d.n")
    ok("'화면' 으로 찾으면 캡처가 나온다", n >= 4, n)
    s.go("list/all")
    s.shot("시간순")
    first = s.js("Views.list.d.ids[1]")
    g.hover(".cell >> nth=1")
    g.click(".cell >> nth=1 >> .dot")
    g.click(".cell >> nth=4", modifiers=["Shift"])
    s.wait()
    ok("Shift 로 네 장을 골랐다", s.js("Views.list.grid.on.size") == 4)
    s.shot("고름")
    s.tap("[data-do=markPick]", 600)
    ok("표시한 것이 늘었다", s.js("App.s.marks.n") == 7, s.js("App.s.marks.n"))
    g.keyboard.press("Control+a")
    s.wait()
    g.click("[data-do=pickMore]")
    g.click("#menu button >> nth=0")
    s.wait(700)
    ok("모두 풀면 0개", s.js("App.s.marks.n") == 0, s.js("App.s.marks.n"))
    s.tap(".cell >> nth=0", 900)
    s.shot("크게")
    g.keyboard.press("ArrowRight")
    s.wait(500)
    ok("오른쪽 글쇠로 다음 사진", s.js("Viewer.x.id") == first)
    i = s.js("Viewer.d.d.findIndex(x => x > 0)")
    s.js("i => { Viewer.i = i; return Viewer.draw() }", i)
    play = s.until("(() => { const v = document.querySelector('#view video'); return !v || (v.readyState >= 2 && v.duration > 1) })()", 25)
    note = s.js("(() => { const v = document.querySelector('#view video'); return v ? [v.readyState, v.duration, v.error && v.error.message] : document.querySelector('#toast').textContent })()")
    ok("영상이 재생되거나, 못 여는 형식이면 그렇다고 알린다", play, note)
    s.shot("영상")
    g.keyboard.press("Escape")
    s.wait()

    print("정렬")
    s.go("sort")
    s.shot("정렬")
    s.go("sort/doubt")
    s.shot("날짜확인")
    ok("날짜 모르는 파일 3개", g.locator("[data-do=accept]").count() == 3)
    g.locator("tr", has_text="DSC_0419").locator("[data-do=accept]").click()
    s.wait(900)
    ok("하나를 정하면 2개 남는다", g.locator("[data-do=accept]").count() == 2)
    s.go("sort")
    s.tap("[data-do=sortRun]")
    s.shot("정렬확인")
    s.tap("dialog button.main:visible")
    r = s.job()
    s.shot("정렬끝")
    ok("14개를 옮겼다", "14개를 옮겼습니다" in r, r)
    ok("파일이 하나도 사라지지 않았다", content(D) + content(E) == all0)
    d1 = names(D)
    ok("날짜 폴더에 들어갔다", {"사진 정리/2025-10/IMG_1188.HEIC", "사진 정리/2025-10/IMG_1188.MOV", "사진 정리/2025-10/IMG_1188.AAE", "사진 정리/2021-05/DSC_0419.JPG", "사진 정리/2019-08/00012.MTS"} <= d1, sorted(d1 - d0)[:4])
    ok("이름 지은 폴더는 그대로", "제주 여행/IMG_0777.JPG" in d1)
    s.tap("[data-do=jobEnd]", 1200)
    s.tap("[data-do=undo]")
    s.tap("dialog button.main:visible")
    r = s.job()
    ok("14개를 되돌렸다", "14개를 원래 자리로" in r, r)
    s.tap("[data-do=jobEnd]", 1200)
    ok("모든 이름이 처음과 같다", names(D) == d0, sorted(names(D) ^ d0)[:4])
    ok("파일이 하나도 사라지지 않았다", content(D) + content(E) == all0)

    print("보관")
    s.go("keep")
    s.tap("#tools [data-do=backup]")
    g.locator("dialog label", has_text=spare).first.click()
    s.shot("백업고르기")
    s.tap("dialog button.main:visible")
    r = s.job()
    ok("백업에 없는 21개를 찾았다", "21개" in r, r)
    s.tap("[data-do=jobEnd]", 1200)
    s.shot("보관")
    s.tap("[data-do=keepRun]", 400)
    s.shot("복사중")
    r = s.job(600)
    ok("21개를 복사하고 대조했다", "21개를 복사" in r, r)
    s.shot("복사끝")
    s.tap("[data-do=jobEnd]", 1500)
    ok("이제 빠진 것이 없다", s.tabs()[2] == "0", s.tabs())
    now = content(D) + content(E)
    ok("원본은 그대로, 백업만 늘었다", names(D) == d0 and not all0 - now and e0 <= names(E), len(names(E) - e0))
    e1 = content(E)
    left = [k[0] for k in content(D) if k not in e1]
    ok("사진과 영상은 모두 백업에 있다(사진이 아닌 메모만 남음)", left == [16], left)
    all0 = now
    e0 = names(E)

    print("제거: 똑같은 파일")
    s.go("cut/exact")
    s.rest()
    s.go("cut/exact")
    marks = lambda: s.js("App.s.marks.n")  # noqa: E731
    toast = lambda: g.inner_text("#toast")  # noqa: E731
    one = g.locator(".group").first
    keep, dele = one.locator(".card.keep"), one.locator(".card.del")
    ok("모두 풀었던 표시는 풀린 채로", dele.count() == 0, dele.count())
    s.tap("[data-do=restAll]", 500)
    ok("직접 고르지 않은 묶음이 있으면 몇 개인지 먼저 보여 준다", "3묶음" in g.inner_text("#box") and "3개" in g.inner_text("#box") and marks() == 0, g.inner_text("#box"))
    s.tap("#box .main", 700)
    ok("남길 것 이외 모두 표시하면 3개", marks() == 3 and "3묶음에서 3개를" in toast(), [marks(), toast()])
    s.shot("똑같은파일")
    dele.locator(".shot").click()
    s.wait(400)
    ok("지울 것을 누르면 남길 것이 둘이 된다", marks() == 2 and keep.count() == 2, [marks(), keep.count()])
    keep.nth(1).locator(".shot").click()
    s.wait(400)
    ok("다시 누르면 누르기 전으로 돌아간다", marks() == 3 and keep.count() == 1, [marks(), keep.count()])
    keep.locator("[data-v=del]").click()
    s.wait(400)
    ok("마지막 하나까지 지울 것으로 하면 다른 하나가 남는다", marks() == 3 and keep.count() == 1 and "하나는 남아야" in toast(), [marks(), toast()])

    print("제거: 연속 촬영")
    s.go("cut/burst")
    s.shot("연속촬영")
    cards = one.locator(".card")
    best = cards.nth(0)
    ok("연속 촬영도 추천한 사진이 미리 골라져 있다", (cards.count(), keep.count(), dele.count()) == (5, 1, 0) and best.get_attribute("class").split() == ["card", "keep"] and best.locator(".chip").inner_text() == "추천", [cards.count(), keep.count(), dele.count()])
    ok("추천한 한 장만 남기는 기능은 없다", "추천한 한 장만" not in s.js("document.body.innerText") and g.locator("[data-do=cutMore]").count() == 0)
    s.tap("[data-do=restAll]", 500)
    s.shot("몇묶음인지")
    ok("직접 고르지 않고 누르면 몇 장인지 먼저 보여 준다", "추천한 사진만" in g.inner_text("#box") and "4장" in g.inner_text("#box") and g.locator("#box [value=mine]").count() == 0, g.inner_text("#box"))
    s.tap("#box button:has-text('닫기')", 400)
    ok("닫으면 아무것도 표시하지 않는다", marks() == 3 and dele.count() == 0, [marks(), dele.count()])
    cards.nth(1).locator(".shot").click()
    cards.nth(3).locator("[data-v=keep]").click()
    s.wait(400)
    ok("두 장을 더 골라 셋이 남길 것이다", keep.count() == 3 and marks() == 3, [keep.count(), marks()])
    cards.nth(2).locator("[data-do=see]").click()
    s.wait(800)
    s.tap("[data-do=vKeep]", 700)
    s.shot("크게보며고르기")
    g.keyboard.press("Escape")
    s.wait()
    ok("크게 보면서 한 장 더 골라 넷이 된다", keep.count() == 4, keep.count())
    cards.nth(2).locator(".shot").click()
    best.locator(".shot").click()
    s.wait(400)
    ok("추천한 사진도 눌러서 풀 수 있고, 추천 글자는 남는다", keep.count() == 2 and best.locator(".chip").is_visible(), keep.count())
    s.tap("[data-do=restAll]", 700)
    s.shot("나머지표시")
    ok("고른 두 장 말고 세 장이 모두 지울 것이 된다", (keep.count(), dele.count(), marks()) == (2, 3, 6) and "1묶음에서 3장을" in toast() and best.locator(".chip").is_visible(), [keep.count(), dele.count(), marks(), toast()])
    s.go("cut/dark")
    s.go("cut/burst")
    ok("다시 열어도 그대로다", (keep.count(), dele.count()) == (2, 3), [keep.count(), dele.count()])
    s.tap("[data-do=unrest]", 500)
    ok("표시만 풀면 고른 두 장은 남는다", (keep.count(), dele.count(), marks()) == (2, 0, 3), [keep.count(), dele.count(), marks()])
    s.tap("[data-do=rest]", 500)
    ok("묶음의 단추로도 나머지를 표시한다", (keep.count(), dele.count(), marks()) == (2, 3, 6), [keep.count(), dele.count(), marks()])
    s.tap("[data-do=cutFree]")
    s.tap("#menu button >> nth=1", 700)
    ok("처음 상태로 되돌리면 추천한 사진이 다시 골라져 있다", (keep.count(), dele.count(), marks()) == (1, 0, 3) and "keep" in best.get_attribute("class"), [keep.count(), dele.count(), marks()])
    s.go("review/burst")
    s.wait(600)
    g.keyboard.press("ArrowRight")
    s.wait(400)
    g.keyboard.press("ArrowRight")
    s.wait(400)
    s.shot("한장씩_연속")
    g.keyboard.press("Enter")
    s.wait(600)
    g.keyboard.press("Escape")
    s.wait(700)
    ok("한 장씩 보며 세 장을 남기고 나머지 두 장을 한 번에", (keep.count(), dele.count(), marks()) == (3, 2, 5), [keep.count(), dele.count(), marks()])
    s.tap("[data-do=cutFree]")
    s.tap("#menu button >> nth=1", 700)

    print("제거: 나머지")
    s.go("cut/near")
    ok("똑같은 파일에서 남긴 쪽이 여기에도 남길 것으로 나온다", keep.count() == 1 and keep.locator(".txt b").inner_text() == "IMG_2231 (1).HEIC", keep.locator(".txt b").all_inner_texts())
    keep.locator(".shot").click()
    s.wait(400)
    ok("미리 골라 둔 것을 누르면 풀리기만 한다", (keep.count(), dele.count(), marks()) == (0, 0, 3), [keep.count(), dele.count(), marks()])
    cards.nth(0).locator(".shot").click()
    s.wait(400)
    for k in ("near", "dark", "big", "old"):
        s.go("cut/" + k)
        s.shot("제거_" + k)
    s.go("cut/dark")
    s.tap("[data-do=cutMore]")
    s.tap("#menu button >> nth=0", 700)
    ok("흐린 사진을 모두 표시한다", marks() == 6 and g.locator(".card.del").count() == 3, [marks(), g.locator(".card.del").count()])
    g.locator(".card .shot").first.click()
    s.wait(400)
    ok("하나를 눌러 푼다", marks() == 5 and g.locator(".card.del").count() == 2, marks())
    s.tap("[data-do=cutMore]")
    s.tap("#menu button >> nth=1", 700)
    ok("모두 푼다", marks() == 3, marks())
    s.go("review/near")
    s.wait(700)
    s.shot("한장씩")
    g.keyboard.press("ArrowLeft")
    s.wait(500)
    g.keyboard.press("ArrowRight")
    s.wait(500)
    g.keyboard.press("ArrowUp")
    s.wait(500)
    s.shot("한장씩_바꿈")
    g.keyboard.press("ArrowUp")
    s.wait(500)
    g.keyboard.press("ArrowLeft")
    s.wait(600)
    s.shot("한장씩_끝")
    g.keyboard.press("Escape")
    s.wait(700)
    ok("한 장씩 고르기로 두 개 더", marks() == 5, marks())
    ok("같은 사진도 둘을 남겼다", (keep.count(), dele.count()) == (2, 1), [keep.count(), dele.count()])
    s.go("cut/big")
    g.locator("[data-do=mark]").first.click()
    s.wait(500)
    ok("큰 영상도 표시된다", s.js("App.s.marks.n") == 6)
    s.tap("[data-do=folders]", 700)
    s.shot("폴더목록")
    ok("지울 것이 든 폴더 목록", g.locator("dialog tbody tr").count() >= 3, g.locator("dialog tbody tr").count())
    s.tap("dialog button[value=gather]", 300)
    r = s.job()
    s.shot("모음")
    ok("6개를 한 폴더로 모았다", "6개를 모았습니다" in r, r)
    ok("모으기만 하고 지우지 않았다", content(D) + content(E) == all0)
    box = "지울 것 모음 (sort)"
    ok("모은 폴더에 들어 있다", sum(1 for x in names(D) if x.startswith(box + "/")) >= 6, sorted(x for x in names(D) if x.startswith(box))[:3])
    s.tap("[data-do=jobEnd]", 1500)
    s.go("cut/exact")
    s.tap("[data-do=undo][data-kind=gather]")
    s.tap("dialog button.main:visible")
    r = s.job()
    ok("모으기를 되돌렸다", "6개를 원래" in r, r)
    s.tap("[data-do=jobEnd]", 1500)
    ok("이름과 내용이 모두 처음과 같다", names(D) == d0 and names(E) == e0 and content(D) + content(E) == all0, sorted(names(D) ^ d0)[:3])

    print("사진 한 장으로 찾기")
    s.go("all")
    s.tap("[data-do=photo]")
    g.set_input_files("#file", os.path.join(HERE, "pics", "food1.jpg"))
    s.wait(600)
    s.until("Views.search.s && !Views.search.s.run", 60)
    s.wait(400)
    n = s.js("Views.search.s.same.length")
    ok("음식 사진과 그 사본을 찾았다", n >= 2, n)
    s.shot("찾기")

    print("설정")
    s.tap("[data-do=settings]", 500)
    s.shot("설정")
    s.tap("[data-theme-pick=night]")
    ok("색상이 바뀐다", s.js("document.documentElement.dataset.theme") == "night")
    s.tap("[data-theme-pick=sea]")
    g.keyboard.press("Escape")
    s.wait()


def more(s: Screen):
    """덜 쓰는 길: 이벤트·인물 폴더, 분류 만들기, 날짜 고치기, 복사만 하기, 탐색기에서 지우고 돌아왔을 때"""
    g = s.g
    print("다른 길")
    d0, all0 = names(D), content(D)
    s.go("sort")
    s.tap("[data-do=by][data-v=event]", 900)
    s.shot("이벤트폴더")
    goals = s.js("Views.sort.d.rows.map(r => r.goal)")
    ok("이벤트 이름에 날짜와 장소가 있다", any(re.fullmatch(r"2025-10-03 기장읍", x) for x in goals), goals[:4])
    s.tap("[data-do=by][data-v=person]", 900)
    ok("이름 붙인 사람 폴더로 나눈다", s.js("Views.sort.d.rows.length") == 4 and set(s.js("Views.sort.d.rows.map(r => r.goal)")) == {"아일린"}, s.js("Views.sort.d.rows.length"))
    s.shot("인물폴더")
    g.check("[data-do=copyOnly]")
    s.wait(900)
    s.tap("[data-do=sortRun]")
    s.tap("dialog button.main:visible")
    r = s.job()
    ok("인물 폴더로 4개 복사", "4개를 복사" in r, r)
    s.tap("[data-do=jobEnd]", 1200)
    s.rest()
    ok("원본은 그대로 있다", d0 < names(D) and not all0 - content(D), sorted(names(D) - d0)[:2])
    for x in names(D) - d0:                                  # 시험에서 만든 사본은 시험이 치운다(탐색기에서 직접 지운 것처럼)
        os.remove(os.path.join(D, x))
    s.wait(4200)
    s.js("dispatchEvent(new Event('focus'))")
    s.wait(2500)
    s.go("sort")
    g.uncheck("[data-do=copyOnly]")
    s.wait(700)
    s.tap("[data-do=by][data-v=month]", 900)

    s.go("list/all")
    for i in (1, 2):
        g.hover(f".cell >> nth={i}")
        g.click(f".cell >> nth={i} >> .dot")
    s.tap("[data-do=pickMore]")
    s.tap("#menu button:has-text('분류에 넣기')")
    g.fill("[name=cat]", "시험 분류")
    g.keyboard.press("Enter")
    s.wait(1200)
    s.go("list/cat:" + "%EC%8B%9C%ED%97%98%20%EB%B6%84%EB%A5%98")
    n = s.js("Views.list.d.n")
    ok("고른 두 장으로 새 분류를 만들었다", n >= 2, n)
    s.go("all")
    s.tap("[data-do=catEdit]", 600)
    g.fill("[name=make]", "바닷가 개")
    g.fill("[name=prompt]", "a photo of a dog on the beach")
    g.keyboard.press("Enter")
    s.wait(4000)
    row = g.locator("dialog tr", has_text="바닷가 개")
    ok("영어 설명으로 새 분류를 만들었다", row.count() == 1 and int(row.locator(".num").first.inner_text()) >= 1, row.first.inner_text() if row.count() else "")
    s.shot("분류목록")
    g.locator("dialog tr", has_text="바닷가 개").locator("button", has_text="빼기").click()
    s.wait(900)
    g.locator("dialog tr", has_text="시험 분류").locator("button", has_text="빼기").click()
    s.wait(900)
    ok("뺀 분류가 사라졌다", g.locator("dialog tr", has_text="시험 분류").count() == 0)
    g.keyboard.press("Escape")
    s.wait(700)

    s.go("list/all")
    s.tap(".cell >> nth=0", 700)
    s.tap("[data-do=vWhen]")
    g.fill("dialog [name=d]", "2020-02-03")
    g.fill("dialog [name=h]", "09:30")
    g.keyboard.press("Enter")
    s.wait(900)
    ok("날짜를 고쳤다", "2020년 2월 3일 오전 9시 30분" in g.inner_text("#view .side"), g.inner_text("#view .side")[:40])
    g.keyboard.press("Escape")
    s.wait()
    ok("파일은 하나도 바뀌지 않았다", names(D) == d0 and content(D) == all0)

    victim = "바탕화면/IMG_391.JPG"
    s.js("ids => post('mark', { ids, on: true })", [s.js("n => get('list', { view: 'find', q: n }).then(d => d.ids[0])", "IMG_391.JPG 바탕화면")])
    was = s.js("App.s.tabs.all")
    os.remove(os.path.join(D, victim))                       # 탐색기에서 직접 지웠다고 치고
    s.wait(4200)
    s.js("dispatchEvent(new Event('focus'))")
    ok("직접 지운 파일은 목록에서 바로 빠진다", s.until(f"App.s.tabs.all === {was - 1}", 12), s.js("App.s.tabs.all"))

    if not WIN:                                              # 외장하드를 뽑았다가 다시 꽂기
        os.rename(D, D + "_뽑음")
        ok("뽑으면 연결 안 됨으로 보인다", s.until("App.s.roots[0].on === false && App.s.tabs.all === 0", 25))
        s.shot("뽑음")
        os.rename(D + "_뽑음", D)
        ok("다시 꽂으면 그대로 돌아온다", s.until(f"App.s.roots[0].on && App.s.tabs.all === {was - 1}", 40), s.js("App.s.tabs.all"))
        s.rest()


# ---------------------------------------------------------------- 윈도우에서만: 폴더 고르기 창, 닫기, 갑자기 꺼짐
def windows_only(s: Screen, proc):
    import ctypes
    from ctypes import wintypes

    u = ctypes.windll.user32
    u.FindWindowW.restype = u.FindWindowExW.restype = u.GetDlgItem.restype = wintypes.HWND
    u.FindWindowExW.argtypes = [wintypes.HWND, wintypes.HWND, ctypes.c_wchar_p, ctypes.c_wchar_p]
    u.GetDlgItem.argtypes = [wintypes.HWND, ctypes.c_int]
    u.SendMessageW.argtypes = [wintypes.HWND, ctypes.c_uint, ctypes.c_size_t, ctypes.c_wchar_p]
    u.PostMessageW.argtypes = [wintypes.HWND, ctypes.c_uint, ctypes.c_size_t, ctypes.c_size_t]

    def window(title, sec=20):
        t = time.time()
        while time.time() - t < sec:
            h = u.FindWindowW(None, title)
            if h:
                return h
            time.sleep(0.2)
        return None

    def engines():
        r = subprocess.run(["powershell", "-NoProfile", "-Command", "(Get-CimInstance Win32_Process -Filter \"Name='pythonw.exe'\").CommandLine"], capture_output=True, text=True, errors="replace").stdout
        return [x for x in r.splitlines() if "run.py" in x]

    def shot(name):
        s.no += 1
        subprocess.run(["powershell", "-NoProfile", "-Command", "Add-Type -AssemblyName System.Windows.Forms,System.Drawing; $b=[System.Windows.Forms.Screen]::PrimaryScreen.Bounds; "
                        "$i=New-Object System.Drawing.Bitmap $b.Width,$b.Height; [System.Drawing.Graphics]::FromImage($i).CopyFromScreen(0,0,0,0,$i.Size); $i.Save('" + os.path.join(OUT, f"{s.no:02d}_{name}.png") + "')"])

    def picked(folder):
        """그 폴더를 연 탐색기 창마다 골라진 파일 이름"""
        r = subprocess.run(["powershell", "-NoProfile", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; (New-Object -ComObject Shell.Application).Windows() | % { \"$($_.Document.Folder.Self.Path)|\" + "
                            "(@($_.Document.SelectedItems() | % { Split-Path $_.Path -Leaf }) -join '|') }"], capture_output=True, encoding="utf-8", errors="replace").stdout
        return [sorted(x for x in line.split("|")[1:] if x) for line in r.splitlines() if line.split("|")[0].lower() == folder.lower()]

    print("윈도우 창")
    g = s.g
    s.go("all")
    s.tap("[data-do=addRoot]", 600)
    g.click("dialog button[value=pick]", no_wait_after=True)
    h = window("정리할 폴더를 골라 주세요")
    ok("폴더 고르기 창이 열린다", bool(h))
    if h:
        time.sleep(1.5)
        shot("폴더창")
        edit = u.GetDlgItem(h, 1152) or u.FindWindowExW(h, None, "Edit", None)
        u.SendMessageW(edit, 0x000C, 0, E + "사진 백업\\2026-08")
        time.sleep(0.3)
        u.PostMessageW(u.GetDlgItem(h, 1), 0x00F5, 0, 0)
        got = s.until("App.s.roots.length === 2", 25)
        ok("고른 폴더가 들어간다", got, s.js("App.s.roots.map(r => r.path)"))
        if not got:
            shot("폴더창_뒤")
            u.PostMessageW(h, 0x0010, 0, 0)
    s.rest()
    s.shot("두곳")
    g.click("#head .root >> nth=1 >> button")
    s.wait()
    g.click("#menu button >> nth=0")
    time.sleep(3)
    shot("탐색기")
    ok("탐색기로 그 폴더가 열린다", bool(window("2026-08", 10) or window("2026-08 - 파일 탐색기", 1) or window("2026-08 - File Explorer", 1)))
    s.go("cut/exact")
    g.click("[data-do=see] >> nth=0")
    s.wait(700)
    path = s.js("Viewer.x.path")
    g.click("[data-do=vShow]")
    time.sleep(4)
    shot("탐색기에서보기")
    got = picked(os.path.dirname(path))
    ok("그 파일이 골라진 채로 열린다", got == [[os.path.basename(path)]], [path, got])
    name = ctypes.create_unicode_buffer(256)
    u.GetForegroundWindow.restype = wintypes.HWND
    u.GetClassNameW(wintypes.HWND(u.GetForegroundWindow()), name, 256)
    ok("탐색기가 맨 앞에 열린다", name.value == "CabinetWClass", name.value)

    g.keyboard.press("Escape")
    s.wait()
    s.go("cut/exact")
    s.tap("[data-do=gather]")
    s.tap("dialog button.main:visible")
    r = s.job()
    n = sum(1 for x in names(D) if x.startswith("지울 것 모음"))
    g.click("[data-do=jobSpot]")
    time.sleep(4)
    shot("모은폴더")
    got = picked(os.path.join(D, "지울 것 모음 (sort)"))
    ok("모은 파일이 모두 골라져 있어 Delete 만 누르면 된다", len(got) == 1 and len(got[0]) == n > 0, [n, got])
    s.go("cut/exact")
    s.tap("[data-do=undo][data-kind=gather]")
    s.tap("dialog button.main:visible")
    s.job()
    s.tap("[data-do=jobEnd]", 1200)

    log = open(os.path.join(os.environ["LOCALAPPDATA"], "sort", "log.txt"), encoding="utf-8").read()
    ok("기록에 오류 없음", "Traceback" not in log, log[-1500:] if "Traceback" in log else "")
    ok("엔진이 켜져 있다", len(engines()) >= 1, engines())
    u.PostMessageW(window("sort", 5), 0x0010, 0, 0)
    try:
        code = proc.wait(20)
    except subprocess.TimeoutExpired:
        code = "닫히지 않음"
    ok("창을 닫으면 끝난다", code == 0, code)
    time.sleep(2)
    ok("엔진도 함께 끝난다", not engines(), engines())


def main() -> int:
    with sync_playwright() as p:
        if WIN:
            shutil.rmtree(os.path.join(os.environ["LOCALAPPDATA"], "sort"), ignore_errors=True)
            env = {**os.environ, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS": "--remote-debugging-port=9334"}
            t = time.time()
            proc = subprocess.Popen([EXE], env=env)
            b = None
            while time.time() - t < 300:
                try:
                    b = p.chromium.connect_over_cdp("http://127.0.0.1:9334")
                    page = next((x for c in b.contexts for x in c.pages if "/?k=" in x.url or "127.0.0.1" in x.url), None)
                    if page:
                        break
                    b.close()
                except Exception:
                    pass
                time.sleep(1)
            else:
                print("창이 열리지 않았습니다")
                return 1
            print(f"창이 열리기까지 {time.time() - t:.1f}초")
        else:
            data = os.path.join(OUT, "data")
            shutil.rmtree(data, ignore_errors=True)
            drives = [{"letter": "C:", "root": LIB + "/C", "system": True}, {"letter": "D:", "root": D, "external": True}, {"letter": "E:", "root": E, "external": True}]
            env = {**os.environ, "SORTBOX_DATA": data, "SORTBOX_DRIVES": json.dumps(drives), "SORTBOX_DESKTOP": OUT}
            proc = subprocess.Popen([sys.executable, os.path.join(HERE, "..", "app", "run.py")], env=env, stdout=subprocess.PIPE, text=True)
            url = proc.stdout.readline().strip()
            b = p.chromium.launch(executable_path=os.environ.get("CHROME", "/usr/bin/google-chrome"), args=["--no-sandbox"])
            page = b.new_page(viewport={"width": 1280, "height": 800})
        s = Screen(page)
        if not WIN:
            page.goto(url)
        try:
            run(s)
            more(s)
            ok("화면 오류 없음", not s.err, s.err[:4])
            if WIN:
                windows_only(s, proc)
        except Exception as e:
            s.shot("멈춘곳")
            fails.append(f"중간에 멈춤: {e}")
            print("  틀림  중간에 멈춤:", str(e)[:600])
        finally:
            if not WIN:
                b.close()
                proc.terminate()
    print(f"\n틀린 것 {len(fails)}개" if fails else "\n모두 맞음")
    for f in fails:
        print(" -", f)
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
