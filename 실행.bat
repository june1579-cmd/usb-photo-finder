@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0"
title USB 사진 찾기

if exist ".venv\Scripts\pythonw.exe" if exist "models\vision_model_quantized.onnx" goto run

echo ============================================
echo  USB 사진 찾기 - 처음 한 번만 설치합니다 (5~10분)
echo ============================================
set PY=
where py >nul 2>nul && set PY=py -3
if not defined PY where python >nul 2>nul && set PY=python
if not defined PY (
  echo 파이썬이 없어 설치합니다. 설치 창이 뜨면 허용해 주세요.
  winget install -e --id Python.Python.3.12 --accept-package-agreements --accept-source-agreements
  set PY=py -3
)
%PY% -m venv .venv || (echo 파이썬 설치 후 이 파일을 다시 실행해 주세요. & pause & exit /b 1)
".venv\Scripts\python.exe" -m pip install --upgrade pip
".venv\Scripts\python.exe" -m pip install -r requirements.txt || (echo 패키지 설치 실패 & pause & exit /b 1)
if not exist "models\vision_model_quantized.onnx" (
  echo AI 모델 내려받는 중 ^(89MB^)...
  curl -L --retry 3 -o "models\vision_model_quantized.onnx" "https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/main/onnx/vision_model_quantized.onnx"
)
".venv\Scripts\python.exe" tools\make_icon.py
echo 설치 완료!

:run
start "" ".venv\Scripts\pythonw.exe" run.py %*
endlocal
