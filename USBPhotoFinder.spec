# -*- mode: python ; coding: utf-8 -*-
from PyInstaller.utils.hooks import collect_all

datas = [("models/vision_model_quantized.onnx", "models"), ("models/text_model_quantized.onnx", "models"),
         ("models/tokenizer.json", "models"), ("models/face_detection_yunet_2023mar.onnx", "models"),
         ("models/face_recognition_sface_2021dec.onnx", "models"), ("photofinder/data", "photofinder/data"),
         ("app.ico", ".")]
binaries, hiddenimports = [], ["send2trash"]
for pkg in ("pillow_heif", "rawpy", "av", "onnxruntime", "tokenizers"):
    d, b, h = collect_all(pkg)
    datas += d; binaries += b; hiddenimports += h

a = Analysis(["run.py"], pathex=["."], binaries=binaries, datas=datas, hiddenimports=hiddenimports,
             excludes=["tkinter", "matplotlib", "scipy", "pandas", "torch", "IPython",
                       "PySide6.QtWebEngineCore", "PySide6.QtQml", "PySide6.QtQuick", "PySide6.Qt3DCore",
                       "onnxruntime.training", "onnxruntime.transformers", "onnxruntime.quantization"],
             noarchive=False)
pyz = PYZ(a.pure)
exe = EXE(pyz, a.scripts, [], exclude_binaries=True, name="USBPhotoFinder", console=False,
          icon="app.ico", upx=False)
coll = COLLECT(exe, a.binaries, a.datas, strip=False, upx=False, name="USBPhotoFinder")
