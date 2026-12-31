"""상황 분류 목록. 영어 설명과 사진이 얼마나 맞는지로 나눈다(CLIP)."""
from __future__ import annotations

import os

import numpy as np

DEFAULT = [
    {"name": "바다·서핑", "prompts": ["a photo of a person surfing on a wave", "a photo of the beach and the ocean", "a surfboard on the sand", "people swimming in the sea"]},
    {"name": "풍경", "prompts": ["a scenic landscape photo of mountains", "a photo of the sky and clouds", "a sunset landscape", "a scenic nature photo"]},
    {"name": "음식", "prompts": ["a photo of food on a plate", "a photo of a meal at a restaurant", "a photo of coffee and dessert"]},
    {"name": "아이", "strict": 0.01, "prompts": ["a photo of a baby", "a photo of young children playing"]},
    {"name": "반려동물", "prompts": ["a photo of a dog", "a photo of a cat"]},
    {"name": "행사·공연", "prompts": ["a photo of a concert or stage performance", "a photo of a festival crowd", "a photo of a ceremony or party"]},
    {"name": "작업·제품", "prompts": ["a product photo on a table", "a photo of handmade crafts in a workshop", "a photo of a painted surfboard"]},
    {"name": "화면 캡처", "strict": 0.01, "prompts": ["a screenshot of a smartphone app", "a screenshot of a website", "a screenshot of a chat conversation"]},
    {"name": "문서·영수증", "strict": 0.005, "prompts": ["a photo of a printed document with text", "a photo of a receipt", "a scanned paper form"]},
]
NEGATIVES = ["a photo", "a photo of an object", "a close-up photo of an object", "a photo of a car", "a photo of a building", "a photo of a city street",
             "an abstract blurry photo", "a photo of a room interior", "a photo of a wall", "a photo of a person", "a portrait of a man",
             "a portrait of a woman", "a group of people"]
SHOT, DOC = "화면 캡처", "문서·영수증"
READY = os.path.join(os.path.dirname(os.path.abspath(__file__)), "data", "prompts.npz")
_known: dict[str, np.ndarray] = {}


def vectors(db, texts: list[str]) -> np.ndarray:
    """설명 → 512 차원. 처음 보는 설명일 때만 모델을 부른다."""
    if not _known and os.path.exists(READY):
        z = np.load(READY)
        _known.update(zip(z["texts"].tolist(), z["vec"].astype(np.float32)))
    need = [t for t in dict.fromkeys(texts) if t not in _known]
    if need:
        from .textclip import TextEmbedder

        for t, e in zip(need, TextEmbedder().embed(need)):
            _known[t] = e
    return np.stack([_known[t] for t in texts])


def sort_in(E: np.ndarray, cats: list[dict], vec, examples, loose: float = 0.0) -> np.ndarray:
    """사진(행) × 분류(열) 표. E: 사진들의 특징, examples(분류) → 예시 사진들의 특징"""
    n = len(E)
    out = np.zeros((n, len(cats)), bool)
    which = [(j, p) for j, c in enumerate(cats) for p in c.get("prompts", []) if p.strip()]
    if which and n:
        neg = (E @ vec(NEGATIVES).T).max(axis=1)
        S = E @ vec([p for _, p in which]).T
        best = np.full((n, len(cats)), -1.0, np.float32)
        for k, (j, _) in enumerate(which):
            best[:, j] = np.maximum(best[:, j], S[:, k])
        strict = np.array([c.get("strict", 0.0) for c in cats], np.float32)
        out = (best - neg[:, None] >= loose + strict[None, :]) & (best >= best.max(axis=1, keepdims=True) - 0.008)
    for j, c in enumerate(cats):
        X = examples(c)
        if X is not None and len(X) and n:
            m = X.mean(0)
            out[:, j] |= E @ (m / (np.linalg.norm(m) + 1e-8)) >= c.get("near", 0.80)
    return out


if __name__ == "__main__":                                  # 미리 계산해 넣기: python -m sortbox.cats
    from .textclip import TextEmbedder

    every = NEGATIVES + [p for c in DEFAULT for p in c["prompts"]]
    np.savez_compressed(READY, texts=np.array(every), vec=TextEmbedder().embed(every).astype(np.float16))
    print(len(every), os.path.getsize(READY))
