"""CLIP 글 부분 — '서핑하는 사진' 같은 설명을 사진과 견줄 수 있는 수로 바꾼다."""
from __future__ import annotations

import os
import threading

import numpy as np

from .clipmodel import model_dir

TEXT_MODEL = "text_model_quantized.onnx"
TOKENIZER = "tokenizer.json"


class TextEmbedder:
    _lock = threading.Lock()
    _sess = None
    _tok = None

    def __init__(self):
        with TextEmbedder._lock:
            if TextEmbedder._sess is None:
                import onnxruntime as ort
                from tokenizers import Tokenizer

                d = model_dir()
                so = ort.SessionOptions()
                so.intra_op_num_threads = max(1, (os.cpu_count() or 4) - 1)
                TextEmbedder._sess = ort.InferenceSession(os.path.join(d, TEXT_MODEL), so,
                                                          providers=["CPUExecutionProvider"])
                tok = Tokenizer.from_file(os.path.join(d, TOKENIZER))
                TextEmbedder._tok = tok.compile() if hasattr(tok, "compile") else tok      # 1.0 부터는 먼저 다듬어야 쓸 수 있다
        self.sess, self.tok = TextEmbedder._sess, TextEmbedder._tok
        self._cache: dict[str, np.ndarray] = {}

    def embed(self, texts: list[str]) -> np.ndarray:
        need = [t for t in dict.fromkeys(texts) if t not in self._cache]
        for t in need:  # 한 문장씩 (패딩 없이) → 정확
            ids = np.array([self.tok.encode(t).ids[:77]], dtype=np.int64)
            e = self.sess.run(None, {"input_ids": ids})[0][0]
            self._cache[t] = (e / (np.linalg.norm(e) + 1e-8)).astype(np.float32)
        return np.stack([self._cache[t] for t in texts]) if texts else np.zeros((0, 512), np.float32)


def available() -> bool:
    d = model_dir()
    return os.path.exists(os.path.join(d, TEXT_MODEL)) and os.path.exists(os.path.join(d, TOKENIZER))
