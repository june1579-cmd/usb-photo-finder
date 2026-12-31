"""CLIP(ViT-B/32) 이미지 AI — 내용이 비슷한 사진을 찾는 데 사용. ONNX Runtime 으로 CPU 에서 실행."""
from __future__ import annotations

import os
import sys
import threading

import numpy as np
from PIL import Image

MEAN = np.array([0.48145466, 0.4578275, 0.40821073], dtype=np.float32)
STD = np.array([0.26862954, 0.26130258, 0.27577711], dtype=np.float32)
MODEL_NAME = "vision_model_quantized.onnx"


def model_dir() -> str:
    """모델 파일이 있는 곳: runtime/models(내보낸 프로그램), 저장소의 models(만드는 중)"""
    here = os.path.dirname(os.path.abspath(__file__))
    for c in (os.environ.get("SORTBOX_MODELS", ""), os.path.join(os.path.dirname(sys.executable), "models"), os.path.join(here, "..", "..", "models"),
              os.path.join(here, "..", "..", "runtime", "models")):
        if c and os.path.exists(os.path.join(c, MODEL_NAME)):
            return os.path.abspath(c)
    return os.path.join(os.path.dirname(sys.executable), "models")


def preprocess(img: Image.Image) -> np.ndarray:
    """짧은 변 224 로 맞추고 가운데 224x224. (긴 사진은 가운데만 보게 되므로 패딩 버전도 함께 씀)"""
    w, h = img.size
    s = 224 / min(w, h)
    im = img.resize((max(224, round(w * s)), max(224, round(h * s))), Image.BICUBIC)
    l = (im.width - 224) // 2
    t = (im.height - 224) // 2
    im = im.crop((l, t, l + 224, t + 224))
    a = (np.asarray(im, dtype=np.float32) / 255.0 - MEAN) / STD
    return a.transpose(2, 0, 1)


def preprocess_pad(img: Image.Image) -> np.ndarray:
    """사진 전체가 보이도록 정사각형 여백을 붙여 224x224."""
    w, h = img.size
    side = max(w, h)
    bg = Image.new("RGB", (side, side), (124, 116, 104))
    bg.paste(img, ((side - w) // 2, (side - h) // 2))
    im = bg.resize((224, 224), Image.BICUBIC)
    a = (np.asarray(im, dtype=np.float32) / 255.0 - MEAN) / STD
    return a.transpose(2, 0, 1)


class ClipEmbedder:
    _lock = threading.Lock()
    _session = None

    def __init__(self):
        with ClipEmbedder._lock:
            if ClipEmbedder._session is None:
                import onnxruntime as ort

                path = os.path.join(model_dir(), MODEL_NAME)
                if not os.path.exists(path):
                    raise FileNotFoundError(f"AI 모델 파일이 없습니다: {path}")
                so = ort.SessionOptions()
                so.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
                so.intra_op_num_threads = max(1, (os.cpu_count() or 4) - 1)
                ClipEmbedder._session = ort.InferenceSession(path, so, providers=["CPUExecutionProvider"])
        self.sess = ClipEmbedder._session
        self.run_lock = threading.Lock()

    def embed(self, tensors: list[np.ndarray] | np.ndarray, batch: int = 32) -> np.ndarray:
        x = np.stack(tensors) if isinstance(tensors, list) else tensors
        outs = []
        with self.run_lock:
            for i in range(0, len(x), batch):
                o = self.sess.run(None, {"pixel_values": x[i:i + batch].astype(np.float32)})[0]
                outs.append(o)
        e = np.concatenate(outs, axis=0)
        e /= np.linalg.norm(e, axis=1, keepdims=True) + 1e-8
        return e.astype(np.float32)
