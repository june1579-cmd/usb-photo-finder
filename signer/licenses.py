"""도우미에 들어 있는 공개 소프트웨어의 저작권 글을 모은다. 부품을 바꾸면 다시 부른다.
    python3 signer/licenses.py LICENSES.txt   (파일의 '도우미' 아래를 새로 쓴다)"""
import glob, json, os, re, subprocess, sys
from collections import defaultdict

HEAD = "도우미(signer)에 들어 있는 것. 아이폰 앱의 사용 허가를 새로 받을 때만 불린다"
LINE = "=" * 78
here = os.path.dirname(os.path.abspath(__file__))
meta = json.loads(subprocess.run(["cargo", "metadata", "--format-version", "1", "--locked", "--filter-platform", "x86_64-pc-windows-msvc"], cwd=here, capture_output=True, text=True, check=True).stdout)
packages, nodes, root = {p["id"]: p for p in meta["packages"]}, {n["id"]: n for n in meta["resolve"]["nodes"]}, meta["resolve"]["root"]
macro = lambda i: any("proc-macro" in t["kind"] for t in packages[i]["targets"])
seen, todo = set(), [root]
while todo:
    i = todo.pop()
    if i in seen or macro(i): continue  # 매크로는 만들 때만 돌고 도우미에 들어가지 않는다
    seen.add(i)
    todo += [d["pkg"] for d in nodes[i]["deps"] if any(k["kind"] is None for k in d["dep_kinds"])]

COMMON = {  # 저작권 글을 함께 싣지 않은 것은 표준 글을 싣는다
    "MIT": """Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE."""}

groups, bare = defaultdict(list), []
for p in sorted((packages[i] for i in seen if i != root), key=lambda p: (p["name"], p["version"])):
    kind, folder = p["license"] or "", os.path.dirname(p["manifest_path"])
    files = [f for f in sorted(glob.glob(folder + "/*")) if os.path.isfile(f) and re.match(r"(LICEN[SC]E|COPYING|UNLICENSE|COPYRIGHT|NOTICE)", os.path.basename(f), re.I)]
    if len(files) > 1 and re.search(r"\bOR\b|/", kind) and " AND " not in kind and "MIT" in kind:  # 여럿 가운데 고를 수 있으면 MIT
        files = [f for f in files if "MIT" in os.path.basename(f).upper()] or files
    name = f"{p['name']} {p['version']}"
    if "MPL-2.0" in kind: name += f"  (고치지 않고 썼다. 소스는 https://crates.io/crates/{p['name']}/{p['version']} 에, 라이선스 글은 https://mozilla.org/MPL/2.0/ 에 있다)"
    texts = [open(f, encoding="utf-8", errors="replace").read().replace("\r\n", "\n").strip() for f in files]
    if texts:
        for t in texts: groups[re.sub(r"\s+", " ", t)].append((name, t))
    else: bare.append((name, kind, ", ".join(p["authors"])))

out = [LINE, HEAD, LINE, ""]
for g in sorted(groups.values(), key=lambda g: g[0][0].lower()):
    names = sorted({n for n, _ in g}, key=str.lower)
    out += [LINE, *names, LINE, "", g[0][1], ""]
if bare:
    out += [LINE, "아래 것들은 저작권 글을 따로 싣지 않았고, 이름 옆의 라이선스로 나누어 준다. 여럿 가운데 고를 수 있으면 MIT 로 받았다.", LINE, ""]
    out += [f"{n} · {k}" + (f" · {a}" if a else "") for n, k, a in bare] + ["", COMMON["MIT"], ""]
text = "\n".join(out)
name = sys.argv[1]
old = open(name, encoding="utf-8-sig").read()
i = old.find(LINE + "\n" + HEAD)
open(name, "w", encoding="utf-8-sig", newline="\r\n").write((old if i < 0 else old[:i]).rstrip() + "\n\n" + text)
print(f"부품 {len(seen) - 1}개, 글 {len(groups)}가지, 글이 없는 것 {len(bare)}개: {', '.join(n + ' ' + k for n, k, _ in bare)}")
