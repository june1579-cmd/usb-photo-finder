"""제거에서 남길 것과 지울 것을 정하는 규칙만 따로 시험한다. 그림 없이 번호만으로 해서 금방 끝난다.

    python tests/marks.py
"""
import os
import shutil
import sqlite3
import sys
import tempfile
import time

HOME = tempfile.mkdtemp()
os.environ["SORTBOX_DATA"] = HOME
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "app"))
from sortbox import brain as B, server  # noqa: E402
from sortbox.db import DB  # noqa: E402

fails = []


def ok(what, good, extra=""):
    print(("  맞음  " if good else "  틀림  ") + what + (f"  [{extra}]" if not good or isinstance(extra, str) and extra else ""), flush=True)
    if not good:
        fails.append(what)


def file(i, vol="D"):
    f = B.F()
    for c in B.COLS:
        setattr(f, c, None)
    f.id, f.vol, f.name, f.rel, f.dir, f.size, f.subs, f.nside, f.k = i, vol, f"{i}.jpg", f"{i}.jpg", "", 1000 + i, [], 0, 0
    return f


def make(db, exact=(), near=(), burst=()):
    """이 묶음들만 있는 프로그램"""
    a = server.App.__new__(server.App)
    a.db, b = db, B.Brain(db)
    a.brain = b
    for g in (*exact, *near, *burst):
        for i in g:
            b.by.setdefault(abs(i), file(abs(i), "E" if i < 0 else "D"))         # 음수는 다른 드라이브에 있다는 뜻
    b.files = list(b.by.values())
    b.exact, b.near, b.bursts = ([[b.by[abs(i)] for i in g] for g in v] for v in (exact, near, burst))
    b._light()
    return a


def look(a, kind):
    """묶음마다 '남길 것 / 지울 것' 번호"""
    b = a.brain
    return [(sorted(b.chosen(kind, g)), sorted(f.id for f in g if b.state(f.id) == "del")) for g in b.groups(kind)]


SETS = {"exact": [[1, 2, 3], [4, -5]], "near": [[10, 11, 12], [13, 14]], "burst": [[20, 21, 22, 23, 24], [25, 26, 27], [10, 30]]}
db = DB()
a = make(db, **SETS)
b, mark = a.brain, a.post_mark

print("처음")
ok("똑같은 파일은 하나만 남기고 표시되어 있다. 다른 드라이브의 것은 빼고", look(a, "exact") == [([1], [2, 3]), ([4], [])], look(a, "exact"))
ok("같은 사진은 하나를 남길 것으로 골라 두었을 뿐 표시는 없다", look(a, "near") == [([10], []), ([13], [])], look(a, "near"))
ok("연속 촬영도 추천한 하나를 남길 것으로 골라 두었다", look(a, "burst") == [([20], []), ([25], []), ([10], [])], look(a, "burst"))
r = mark({"kind": "burst", "rest": 1, "dry": 1})
ok("세어 보기만 하면 아무것도 표시하지 않는다", (r["n"], r["mine"], r["auto"]) == (7, [0, 0], [3, 7]) and look(a, "burst") == [([20], []), ([25], []), ([10], [])], r)

print("남길 것 여러 장")
r = mark({"kind": "burst", "set": [[21, "keep"]]})
r = mark({"kind": "burst", "set": [[23, "keep"]]})
ok("두 장을 더 고르면 추천한 것까지 셋이 남길 것이다", look(a, "burst")[0] == ([20, 21, 23], []), look(a, "burst")[0])
ok("바뀐 묶음의 상태를 돌려준다", r["states"] == [[20, "keep"], [21, "keep"], [22, ""], [23, "keep"], [24, ""]], r["states"])
mark({"kind": "burst", "set": [[20, ""]]})
ok("추천한 것도 풀 수 있다", look(a, "burst")[0] == ([21, 23], []))
r = mark({"kind": "burst", "rest": 1, "dry": 1})
ok("직접 고른 묶음과 추천만 골라져 있는 묶음을 따로 센다", (r["mine"], r["auto"]) == ([1, 3], [2, 3]), r)
r = mark({"kind": "burst", "rest": 1, "mine": 1})
ok("직접 고른 묶음에서만 나머지를 모두 표시한다", look(a, "burst") == [([21, 23], [20, 22, 24]), ([25], []), ([10], [])] and (r["n"], r["used"], r["left"]) == (3, 1, 0), [r, look(a, "burst")])
r = mark({"kind": "burst", "rest": 1})
ok("모두 표시하면 다른 묶음은 추천한 것이 남는다", look(a, "burst") == [([21, 23], [20, 22, 24]), ([25], [26, 27]), ([10], [30])] and (r["n"], r["used"]) == (3, 2), [r, look(a, "burst")])
mark({"kind": "burst", "set": [[i, ""] for i in (26, 27, 30)]})
mark({"kind": "burst", "set": [[22, "keep"]]})
ok("지울 것을 다시 남길 것으로 바꿀 수 있다", look(a, "burst")[0] == ([21, 22, 23], [20, 24]))
mark({"kind": "burst", "set": [[i, "keep"] for i in (20, 24)]})
ok("모두 남길 수도 있다", look(a, "burst")[0] == ([20, 21, 22, 23, 24], []))
mark({"kind": "burst", "set": [[i, "del"] for i in (20, 21, 22, 23, 24)]})
ok("연속 촬영은 모두 지울 것으로 할 수 있다", look(a, "burst")[0] == ([], [20, 21, 22, 23, 24]))
mark({"kind": "near", "set": [[11, "keep"]]})
ok("같은 사진도 미리 고른 것에 더해 고른다", look(a, "near")[0] == ([10, 11], []))
r = mark({"kind": "near", "rest": 1, "group": 10})
ok("한 묶음만 표시한다", look(a, "near") == [([10, 11], [12]), ([13], [])] and r["n"] == 1, look(a, "near"))
mark({"kind": "near", "set": [[13, ""]]})
ok("미리 골라 둔 것을 풀 수 있다", look(a, "near")[1] == ([], []))
r = mark({"kind": "near", "rest": 1})
ok("남길 것이 없는 묶음은 그대로 둔다", look(a, "near")[1] == ([], []) and (r["n"], r["left"]) == (0, 1), r)
mark({"kind": "near", "set": [[14, "keep"]]})
mark({"kind": "near", "rest": 1})
ok("추천한 것이 아니라 고른 것을 남긴다", look(a, "near")[1] == ([14], [13]))
mark({"kind": "burst", "set": [[26, "keep"]]})
mark({"ids": [26], "on": False})
ok("표시를 풀어도 고른 것은 그대로다", look(a, "burst")[1] == ([25, 26], []), look(a, "burst")[1])
mark({"kind": "burst", "set": [[26, ""]]})

print("똑같은 파일")
mark({"kind": "exact", "set": [[2, "keep"]]})
ok("미리 표시한 것을 남길 것으로 바꾼다", look(a, "exact")[0] == ([1, 2], [3]))
mark({"kind": "exact", "set": [[2, "del"]]})
ok("다시 지울 것으로", look(a, "exact")[0] == ([1], [2, 3]) and 2 not in b.marks)
r = mark({"kind": "exact", "set": [[1, "del"]]})
ok("마지막 하나까지 표시하면 다른 하나가 남길 것이 된다", look(a, "exact")[0] == ([2], [1, 3]) and r["swapped"] == 2, [r, look(a, "exact")[0]])
try:
    mark({"kind": "exact", "set": [[1, "del"], [2, "del"], [3, "del"]]})
    ok("셋을 모두 표시할 수는 없다", False)
except server.Bad:
    ok("셋을 모두 표시할 수는 없다", look(a, "exact")[0] == ([2], [1, 3]))
r = mark({"kind": "exact", "rest": 1})
ok("다른 드라이브에 있는 것이 들면 알려 준다", look(a, "exact")[1] == ([4], [5]) and r["far"] == 1, r)

c = make(DB(os.path.join(HOME, "swap.sqlite")), exact=[[1, 2, 3]], near=[[1, 40, 41]], burst=[[1, 50]])
c.post_mark({"kind": "exact", "set": [[2, "keep"], [1, "del"]]})
ok("똑같은 파일에서 다른 것을 남기면 다른 종류에도 그것이 나온다", [f.id for f in c.brain.groups("near")[0]] == [2, 40, 41] and look(c, "near")[0] == ([2], []) and [f.id for f in c.brain.groups("burst")[0]] == [2, 50], look(c, "near"))
c.post_mark({"kind": "near", "rest": 1})
ok("그때도 남길 것 이외만 표시한다", look(c, "near")[0] == ([2], [40, 41]) and look(c, "exact")[0] == ([2], [1, 3]), [look(c, "near"), look(c, "exact")])
for k in ("near", "burst"):
    c.post_mark({"kind": k, "clear": "all"})
ok("다른 종류에서 처음 상태로 되돌려도 똑같은 파일에서 남긴 것은 남는다", look(c, "near")[0] == ([2], []) and look(c, "exact")[0] == ([2], [1, 3]), [look(c, "near"), look(c, "exact")])

print("적어 둔 것과 풀기")
was = {k: look(a, k) for k in SETS}
ok("껐다 켜도 그대로다", {k: look(make(db, **SETS), k) for k in SETS} == was, was)
r = mark({"kind": "near", "clear": "del"})
ok("지울 것 표시만 풀면 고른 것은 남는다", look(a, "near") == [([10, 11], []), ([14], [])], look(a, "near"))
mark({"ids": [11], "on": True})
ok("사진 목록에서 지울 것으로 하면 남길 것에서 빠진다", look(a, "near")[0] == ([10], [11]))
mark({"ids": [11], "on": False})
ok("풀면 아직 안 정한 것이 된다", look(a, "near")[0] == ([10], []))
mark({"kind": "exact", "clear": "del"})
ok("똑같은 파일도 표시를 모두 풀 수 있다", [d for _, d in look(a, "exact")] == [[], []], look(a, "exact"))
for k in SETS:
    mark({"kind": k, "clear": "all"})
ok("처음 상태로 되돌린다", look(a, "exact") == [([1], [2, 3]), ([4], [])] and look(a, "near") == [([10], []), ([13], [])] and look(a, "burst") == [([20], []), ([25], []), ([10], [])], [look(a, k) for k in SETS])
ok("남은 기록이 없다", not db.q("SELECT * FROM marks") and not db.q("SELECT * FROM picks"), [db.q("SELECT * FROM marks"), db.q("SELECT * FROM picks")])

print("예전 기록")
db.many("INSERT INTO marks VALUES (?,?,0)", [(2, "keep"), (12, "del")])
c = make(DB(), **SETS)
ok("예전에 푼 표시는 풀린 채로, 표시한 것은 표시된 채로", look(c, "exact")[0] == ([1], [3]) and look(c, "near")[0] == ([10], [12]), [look(c, "exact"), look(c, "near")])

print("사진이 많을 때")
db = DB(os.path.join(HOME, "many.sqlite"))
c = make(db, burst=[list(range(k * 4 + 1, k * 4 + 5)) for k in range(15000)])
t = time.time()
c.post_mark({"kind": "burst", "set": [[59997, "keep"]]})
one = time.time() - t
c.post_mark({"kind": "burst", "set": [[k * 4 + 1, ""] for k in range(14000, 14999)]})
t = time.time()
r = c.post_mark({"kind": "burst", "rest": 1, "dry": 1})
r = c.post_mark({"kind": "burst", "rest": 1})
al = time.time() - t
ok("6만 장에서 한 장 고르기", one < 0.15, f"{one * 1000:.0f}ms")
ok("6만 장에서 나머지 모두 표시하기", r["n"] == 42003 and r["left"] == 999 and al < 4, f"{al:.1f}초 {r['n']}장")

print(f"\n틀린 것 {len(fails)}개" if fails else "\n모두 맞음")
shutil.rmtree(HOME, ignore_errors=True)
sys.exit(1 if fails else 0)
