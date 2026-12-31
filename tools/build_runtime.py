"""설치 없이 여는 데 필요한 실행 파일 묶음을 만든다: 공식 Python(NuGet), 쓰는 라이브러리(PyPI), AI 모델(Hugging Face).

    python tools/build_runtime.py out          # out/runtime, out/parts/<이름표>.001 …, launcher/runtime.id, launcher/app

내려받은 것은 build/downloads 에 두고 다시 쓰며, 모두 여기 적힌 SHA-256 과 맞아야 한다. 같은 재료면 언제 만들어도 이름표가 같다.
표준 라이브러리를 미리 번역해 넣으므로 같은 판(3.13)의 Python 으로 돌려야 한다."""
from __future__ import annotations

import hashlib
import importlib.util
import marshal
import os
import re
import shutil
import struct
import subprocess
import sys
import urllib.request
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PYTHON = "3.13.17"
TAG = "313"
PART = 24_000_000
WHEELS = {
    "numpy==2.5.3": "71cad2b2a7451ab79d8f5e71b453485b6775963d5cf794179144a7463fe6e8ec",
    "pillow==13.0.0": "9dda0788a9932776a75d8bcc020076edc308ce2508b51f6739a45e3158b3fc42",
    "pillow-heif==1.9.0": "82ac7e36788841a933b63ce5621d6cb20631b3e6d82df8a7f934f5271f3a1610",
    "rawpy==0.28.0": "5dddd07b8c126402962f75562a66f94b30ee554405d5b4ae4d4ca2dbad8c5aca",
    "av==19.1.0": "08f65c244f6101d295d0562d7fccec842322c6835559054408d5a07a47b85bd7",
    "onnxruntime==1.29.0": "2945e1f82f81f27e88decea88c7861f45baea23818950d467bf3909aa303119e",
    "opencv-python-headless==5.0.0.93": "829717b6a95554f273e49e357cee3b3a2a26b6f4842fbc1bed2b45bdd8f87e0e",
    "tokenizers==1.0.1": "5cd2d899126eb8d1beca378da8d8788ab77b8a1e30d7a00034e987a5aa7066c9",
}
HF = "https://huggingface.co/"
MODELS = {
    HF + "Xenova/clip-vit-base-patch32/resolve/main/onnx/vision_model_quantized.onnx": "583fd1110a514667812fee7d684952aaf82a99b959760c8d7dca7e0ab9839299",
    HF + "Xenova/clip-vit-base-patch32/resolve/main/onnx/text_model_quantized.onnx": "73baab855d406190da9faa498cfedf65f15cf309f4cc7385b7b032e6d08e5c3a",
    HF + "Xenova/clip-vit-base-patch32/resolve/main/tokenizer.json": "f7f3b7af117d467b58374797691a6438d3e6b9e9cef800dfd5dced7f697a90cd",
    HF + "opencv/face_detection_yunet/resolve/main/face_detection_yunet_2023mar.onnx": "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4",
    HF + "opencv/face_recognition_sface/resolve/main/face_recognition_sface_2021dec.onnx": "0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79",
}
SKIP_LIB = {"test", "tests", "idlelib", "tkinter", "turtledemo", "ensurepip", "venv", "pydoc_data", "site-packages", "__pycache__", "turtle.py"}
SKIP_DLL = ("_test", "_tkinter", "winsound", "python.cat", "_ctypes_test", "xx", "tcl", "tk")
# 라이브러리에서 쓰지 않는 것
SKIP = re.compile(r"(^|/)(tests?|testing/tests|include|__pycache__)/|\.(pyi|pyx|pxd|pxi|h|c|cpp|lib|a|typed)$|^cv2/opencv_videoio_ffmpeg|^cv2/(data|gapi|typing)/|^numpy/(f2py|_pyinstaller|doc)/"
                  r"|^onnxruntime/(transformers|quantization|tools|datasets|backend)/|^PIL/_imagingtk|^bin/|^onnxruntime/(ThirdPartyNotices|Privacy)|\.dist-info/(?!licenses/|LICENSE|COPYING)")
# 어느 Windows 10·11 에나 있는 것
SYSTEM = re.compile(r"^(api-ms-win-.*|ext-ms-.*|kernel32|kernelbase|user32|gdi32|advapi32|shell32|ole32|oleaut32|ws2_32|wsock32|crypt32|bcrypt|bcryptprimitives|ncrypt|secur32|rpcrt4|shlwapi|version|winmm|imm32|setupapi"
                    r"|cfgmgr32|dbghelp|psapi|msvcrt|ucrtbase|ntdll|iphlpapi|dxgi|d3d11|d3d12|d3d9|dxva2|mfplat|mf|mfreadwrite|mfuuid|dwmapi|uxtheme|comdlg32|comctl32|userenv|powrprof|propsys|winhttp|wininet|dnsapi|netapi32|normaliz"
                    r"|avicap32|avrt|ksuser|strmiids|cabinet|msi|opengl32|gdiplus|windowscodecs|usp10|dwrite|d2d1|pathcch|wldap32|dcomp|mswsock)\.(dll|drv)$", re.I)


def sha(p: Path) -> str:
    h = hashlib.sha256()
    with open(p, "rb") as f:
        while b := f.read(1 << 20):
            h.update(b)
    return h.hexdigest()


def fetch(url: str, folder: Path, want: str = "") -> Path:
    out = folder / url.rsplit("/", 1)[1]
    if not out.is_file():
        folder.mkdir(parents=True, exist_ok=True)
        print("내려받는 중:", url, flush=True)
        tmp = out.with_suffix(".part")
        for k in range(4):
            try:
                with urllib.request.urlopen(urllib.request.Request(url, headers={"User-Agent": "SortBox"}), timeout=120) as r, open(tmp, "wb") as f:
                    shutil.copyfileobj(r, f, 1 << 20)
                break
            except OSError:
                if k == 3:
                    raise
        tmp.replace(out)
    if want and sha(out) != want:
        raise SystemExit(f"내용이 다릅니다: {out.name} {sha(out)}")
    return out


def wheels(folder: Path) -> list[Path]:
    subprocess.run([sys.executable, "-m", "pip", "download", "-q", "--no-deps", "--only-binary=:all:", "--platform", "win_amd64", "--python-version", "3.13", "-d", str(folder), *WHEELS], check=True)
    have = {sha(w): w for w in folder.glob("*.whl")}
    miss = [n for n, h in WHEELS.items() if h not in have]
    if miss:
        raise SystemExit(f"내용이 다른 꾸러미: {miss}")
    return [have[h] for h in WHEELS.values()]


def pyc(source: bytes, name: str, check=True) -> bytes:
    """소스 내용으로 맞는지 확인하는 .pyc. 파일 날짜가 바뀌는 복사에도 쓸 수 있다."""
    code = compile(source, name, "exec", dont_inherit=True)
    return importlib.util.MAGIC_NUMBER + struct.pack("<I", 0b11 if check else 1) + importlib.util.source_hash(source) + marshal.dumps(code)


def put(dest: Path, data: bytes, shown: str) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    dest.write_bytes(data)
    if dest.suffix == ".py":
        c = dest.parent / "__pycache__" / f"{dest.stem}.cpython-{TAG}.pyc"
        c.parent.mkdir(exist_ok=True)
        try:
            c.write_bytes(pyc(data, shown))
        except SyntaxError:
            pass


def add_python(pkg: Path, run: Path) -> None:
    with zipfile.ZipFile(pkg) as z:
        for i in z.infolist():
            p = i.filename.split("/")
            if i.is_dir() or p[0] != "tools":
                continue
            if len(p) == 2:
                (run / p[1]).write_bytes(z.read(i))
            elif p[1] == "DLLs" and not p[2].startswith(SKIP_DLL):
                (run / "DLLs").mkdir(exist_ok=True)
                (run / "DLLs" / p[2]).write_bytes(z.read(i))
        with zipfile.ZipFile(run / f"python{TAG}.zip", "w", zipfile.ZIP_STORED) as lib:      # 바깥 묶음에서 한 번에 줄인다
            for i in sorted(z.infolist(), key=lambda i: i.filename):
                p = i.filename.split("/")
                if p[:2] != ["tools", "Lib"] or not i.filename.endswith(".py") or SKIP_LIB & set(p[2:]):
                    continue
                name = "/".join(p[2:])
                lib.writestr(zipfile.ZipInfo(name + "c", (2026, 1, 1, 0, 0, 0)), pyc(z.read(i), name, check=False))
    # 이 파일이 있으면 Python 은 PC 의 다른 Python, 환경 변수, 레지스트리를 보지 않고 여기 적힌 곳만 쓴다.
    (run / f"python{TAG}._pth").write_text(f"python{TAG}.zip\nDLLs\nsite-packages\n", encoding="utf-8")


def add_wheel(w: Path, site: Path) -> None:
    with zipfile.ZipFile(w) as z:
        for i in z.infolist():
            name = re.sub(r"^[^/]+\.data/(platlib|purelib)/", "", i.filename)
            if i.is_dir() or SKIP.search(name) or ".data/" in name:
                continue
            put(site / name, z.read(i), name)


def dll_names(data: bytes) -> list[str]:
    """PE 파일이 필요로 하는 DLL 이름(늦게 불러오는 것은 뺀다)."""
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    count, opt_size = struct.unpack_from("<H", data, pe + 6)[0], struct.unpack_from("<H", data, pe + 20)[0]
    opt = pe + 24
    sections = [struct.unpack_from("<IIII", data, opt + opt_size + 40 * k + 8) for k in range(count)]

    def at(rva: int) -> int:
        for vsize, va, rsize, raw in sections:
            if va <= rva < va + max(vsize, rsize):
                return rva - va + raw
        raise ValueError(hex(rva))

    rva = struct.unpack_from("<I", data, opt + 112 + 8)[0]
    if not rva:
        return []
    o, names = at(rva), []
    while struct.unpack_from("<I", data, o + 12)[0]:
        n = at(struct.unpack_from("<I", data, o + 12)[0])
        names.append(data[n:data.index(b"\0", n)].decode())
        o += 20
    return names


def add_crt(run: Path) -> None:
    """C++ 실행 부품. PC 에 없을 수 있어 함께 넣는다(Visual Studio 의 재배포 폴더)."""
    vs = Path(os.environ.get("ProgramFiles", "C:/Program Files")) / "Microsoft Visual Studio"
    found = sorted(vs.glob("*/*/VC/Redist/MSVC/*/x64/Microsoft.VC*.CRT/msvcp140.dll"))
    if not found:
        print("! 재배포 폴더가 없어 msvcp140 을 넣지 못함(Windows 가 아니면 괜찮음)")
        return
    d = found[-1].parent
    for n in ("msvcp140.dll", "msvcp140_1.dll", "vcruntime140.dll", "vcruntime140_1.dll"):
        shutil.copyfile(d / n, run / n)
    print("C++ 실행 부품:", d)


def check_dlls(run: Path) -> None:
    have = {p.name.lower() for p in run.rglob("*") if p.suffix.lower() in (".dll", ".pyd")}
    miss = {}
    for p in run.rglob("*"):
        if p.suffix.lower() in (".dll", ".pyd", ".exe"):
            for n in dll_names(p.read_bytes()):
                if n.lower() not in have and not SYSTEM.match(n):
                    miss.setdefault(n, p.name)
    if miss:
        text = f"함께 넣지 않은 DLL: {miss}"
        if os.name == "nt":
            raise SystemExit(text)
        print("!", text)


def stage_app() -> None:
    to = ROOT / "launcher" / "app"
    shutil.rmtree(to, ignore_errors=True)
    shutil.copytree(ROOT / "app", to, ignore=shutil.ignore_patterns("__pycache__"))


def main() -> None:
    if f"{sys.version_info[0]}{sys.version_info[1]}" != TAG:
        raise SystemExit("Python 3.13 으로 실행해 주세요")
    out = Path(sys.argv[1] if len(sys.argv) > 1 else ROOT / "out").resolve()
    down = ROOT / "build" / "downloads"
    run, parts = out / "runtime", out / "parts"
    for d in (run, parts):
        shutil.rmtree(d, ignore_errors=True)
        d.mkdir(parents=True)
    add_python(fetch(f"https://api.nuget.org/v3-flatcontainer/python/{PYTHON}/python.{PYTHON}.nupkg", down), run)
    for w in wheels(down):
        add_wheel(w, run / "site-packages")
    (run / "models").mkdir()
    for url, h in MODELS.items():
        shutil.copyfile(fetch(url, down / "models", h), run / "models" / url.rsplit("/", 1)[1])
    add_crt(run)
    check_dlls(run)

    files = sorted(p for p in run.rglob("*") if p.is_file())
    h = hashlib.sha256()
    for p in files:
        h.update(f"{p.relative_to(run).as_posix()} {sha(p)}\n".encode())
    name = "rt-" + h.hexdigest()[:10]
    (run / "id.txt").write_text(name)
    files.append(run / "id.txt")

    whole = out / "whole.zip"
    with zipfile.ZipFile(whole, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
        for p in files:
            i = zipfile.ZipInfo(p.relative_to(run).as_posix(), (2026, 1, 1, 0, 0, 0))
            i.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(i, p.read_bytes(), compresslevel=9)
    k = 0
    with open(whole, "rb") as f:
        while b := f.read(PART):
            k += 1
            (parts / f"{name}.{k:03d}").write_bytes(b)
    size = whole.stat().st_size
    whole.unlink()
    (ROOT / "launcher" / "runtime.id").write_text(name)
    stage_app()
    print(f"{name}: 파일 {len(files)}개 {sum(p.stat().st_size for p in files) / 1e6:.0f}MB, 묶음 {size / 1e6:.0f}MB, 조각 {k}개")
    for d in sorted({p.relative_to(run).parts[0] if len(p.relative_to(run).parts) < 3 else "/".join(p.relative_to(run).parts[:2]) for p in files if len(p.relative_to(run).parts) > 1}):
        print(f"  {d}: {sum(p.stat().st_size for p in files if p.relative_to(run).as_posix().startswith(d + '/')) / 1e6:.0f}MB")


if __name__ == "__main__":
    main()
