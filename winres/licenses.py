# 실행 파일에 든 공개 소프트웨어의 라이선스를 LICENSES.txt 에 모은다. 사용: python3 winres/licenses.py
import glob, os, re, subprocess

root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
os.chdir(root)
tags = "desktop,production,noasm," + open("winres/tags.txt").read().strip()
env = {**os.environ, "GOOS": "windows", "GOARCH": "amd64"}
out = subprocess.run(["go", "list", "-deps", "-tags", tags, "-f", "{{with .Module}}{{.Path}} {{.Version}} {{.Dir}}{{end}}", "."], env=env, capture_output=True, text=True, check=True).stdout
line = "=" * 78
old = open("LICENSES.txt", encoding="utf-8-sig").read().replace("\r\n", "\n")
head, *parts = re.split(rf"\n?{line}\n(.+)\n{line}\n", old)
kept = {parts[i]: parts[i + 1].strip("\n") for i in range(0, len(parts), 2)}
mods = {}
for l in sorted(set(out.splitlines())):
    p = l.split()
    if len(p) != 3:
        continue  # 이 프로그램 자신
    texts = sorted(f for f in glob.glob(p[2] + "/*") if re.match(r"(?i)(un)?licen[cs]e|copying|patents|notice", os.path.basename(f)) and os.path.isfile(f))
    body = "\n\n".join(open(f, encoding="utf-8", errors="replace").read().replace("\r\n", "\n").strip("\n") for f in texts)
    name = f"{p[0]} {p[1]}"
    if not body:
        body = next((v for k, v in kept.items() if k.split()[0] == p[0]), "")
    assert body, "라이선스를 찾지 못함: " + name
    mods[name] = body
others = {k: v for k, v in kept.items() if not re.search(r" v\d", k)}  # 글꼴, Go 처럼 모듈이 아닌 것
with open("LICENSES.txt", "w", encoding="utf-8-sig", newline="\r\n") as f:
    f.write(head.strip("\n") + "\n")
    for k, v in [*mods.items(), *others.items()]:
        f.write(f"\n{line}\n{k}\n{line}\n\n{v}\n")
print(len(mods), "개와", list(others))
