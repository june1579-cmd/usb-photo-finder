"""얼굴 찾기(YuNet) + 얼굴 지문(SFace, 128차원). OpenCV Zoo 모델 (YuNet: MIT, SFace: Apache-2.0)."""
from __future__ import annotations

import io
import os
import threading
from dataclasses import dataclass

import cv2
import numpy as np
from PIL import Image

from .clipmodel import model_dir

try:
    cv2.utils.logging.setLogLevel(cv2.utils.logging.LOG_LEVEL_ERROR)
except Exception:
    pass

DET_MODEL = "face_detection_yunet_2023mar.onnx"
REC_MODEL = "face_recognition_sface_2021dec.onnx"
DETECT_MAX = 1280          # 단체사진의 작은 얼굴도 찾도록
MIN_FACE_PX = 22           # 이보다 작으면 무시
MIN_REC_PX = 40            # 이보다 작은 얼굴은 인물 묶기에 쓰지 않음(인원수 세기만)


@dataclass
class Face:
    box: tuple[float, float, float, float]   # 원본 비율 0~1 (x, y, w, h)
    score: float
    size_px: float                           # 검출 이미지에서 얼굴 크기(px)
    emb: np.ndarray | None                   # 128, 정규화됨 (작은 얼굴은 None)
    crop: bytes                              # 96px 얼굴 썸네일 JPEG
    sharp: float                             # 선명도


_tls = threading.local()


def _models():
    if not hasattr(_tls, "det"):
        d = model_dir()
        _tls.det = cv2.FaceDetectorYN.create(os.path.join(d, DET_MODEL), "", (320, 320), 0.82, 0.3, 5000)
        _tls.rec = cv2.FaceRecognizerSF.create(os.path.join(d, REC_MODEL), "")
    return _tls.det, _tls.rec


def available() -> bool:
    d = model_dir()
    return os.path.exists(os.path.join(d, DET_MODEL)) and os.path.exists(os.path.join(d, REC_MODEL))


def _crop_jpeg(rgb: np.ndarray, x, y, w, h) -> bytes:
    H, W = rgb.shape[:2]
    cx, cy, s = x + w / 2, y + h / 2, max(w, h) * 1.5
    x0, y0 = int(max(0, cx - s / 2)), int(max(0, cy - s / 2))
    x1, y1 = int(min(W, cx + s / 2)), int(min(H, cy + s / 2))
    im = Image.fromarray(rgb[y0:y1, x0:x1])
    im.thumbnail((112, 112))
    b = io.BytesIO()
    im.save(b, "JPEG", quality=82)
    return b.getvalue()


def detect(img: Image.Image, with_embedding: bool = True) -> list[Face]:
    det, rec = _models()
    rgb = np.asarray(img.convert("RGB"))
    H, W = rgb.shape[:2]
    s = min(1.0, DETECT_MAX / max(H, W))
    if s < 1:
        rgb = cv2.resize(rgb, (int(W * s), int(H * s)), interpolation=cv2.INTER_AREA)
    H, W = rgb.shape[:2]
    bgr = cv2.cvtColor(rgb, cv2.COLOR_RGB2BGR)
    det.setInputSize((W, H))
    _, found = det.detect(bgr)
    out: list[Face] = []
    if found is None:
        return out
    for f in found:
        x, y, w, h = [float(v) for v in f[:4]]
        score = float(f[14])
        size = min(w, h)
        if size < MIN_FACE_PX:
            continue
        emb = None
        sharp = 0.0
        if with_embedding and size >= MIN_REC_PX:
            aligned = rec.alignCrop(bgr, f)
            sharp = float(cv2.Laplacian(cv2.cvtColor(aligned, cv2.COLOR_BGR2GRAY), cv2.CV_32F).var())
            e = rec.feature(aligned).flatten().astype(np.float32)
            emb = e / (np.linalg.norm(e) + 1e-8)
        out.append(Face((x / W, y / H, w / W, h / H), score, size, emb, _crop_jpeg(rgb, x, y, w, h), sharp))
    return out


def count_people(faces: list[Face]) -> int:
    """배경의 아주 작은 얼굴(지나가는 사람)은 빼고 사진의 '주인공' 수를 센다."""
    if not faces:
        return 0
    big = max(f.size_px for f in faces)
    # 사진 높이의 3.5% 이상이고, 가장 큰 얼굴의 35% 이상인 얼굴만 (멀리 있는 군중 제외)
    return sum(1 for f in faces if f.size_px >= max(MIN_FACE_PX, big * 0.35) and f.box[3] >= 0.035)
