"""2차 확인: 특징점(ORB) 매칭으로 '잘린 사진', '화면 속 사진(스크린샷)' 도 같은 사진인지 판정."""
from __future__ import annotations

import cv2
import numpy as np
from PIL import Image

cv2.setNumThreads(1)
_orb = None


def _gray(img: Image.Image, max_side: int = 1000, upscale: bool = False) -> np.ndarray:
    g = np.asarray(img.convert("L"))
    h, w = g.shape
    s = max_side / max(h, w)
    if s < 1:
        g = cv2.resize(g, (int(w * s), int(h * s)), interpolation=cv2.INTER_AREA)
    elif upscale and s > 1.2:
        g = cv2.resize(g, (int(w * s), int(h * s)), interpolation=cv2.INTER_CUBIC)
    return g


def _orb():
    return cv2.ORB_create(nfeatures=4000, scaleFactor=1.2, nlevels=10, fastThreshold=8)


def _sane(H, cw, ch, qw, qh) -> bool:
    """호모그래피가 말이 되는지 (뒤집힘·찌그러짐·극단적 크기 제외)"""
    if H is None or not np.isfinite(H).all():
        return False
    c = cv2.perspectiveTransform(np.float32([[0, 0], [cw, 0], [cw, ch], [0, ch]]).reshape(-1, 1, 2), H).reshape(-1, 2)
    if not cv2.isContourConvex(c.astype(np.float32)):
        return False
    area = cv2.contourArea(c.astype(np.float32), oriented=True)
    if area <= 0:
        # 좌표계에 따라 방향이 반대일 수 있으므로 절댓값 기준으로 재확인
        area = -area
    ratio = area / float(cw * ch)
    if not (0.002 < ratio < 400):
        return False
    # 변 길이 비율이 너무 찌그러지면 제외
    sides = [np.linalg.norm(c[i] - c[(i + 1) % 4]) for i in range(4)]
    if min(sides) < 1e-3 or max(sides) / min(sides) > 12:
        return False
    return True


class QueryFeatures:
    def __init__(self, img: Image.Image, mirrored: bool = False):
        self.gray = _gray(img, 1000, upscale=True)
        self.kp, self.des = _orb().detectAndCompute(self.gray, None)
        self.mirror = QueryFeatures(img.transpose(Image.FLIP_LEFT_RIGHT), True) if not mirrored else None


def verify_any(q: QueryFeatures, cand: Image.Image, try_mirror: bool) -> dict:
    r = verify(q, cand)
    if try_mirror and q.mirror is not None and (r["inliers"] < 18 or r["ncc"] < 0.86):
        m = verify(q.mirror, cand)
        if m["inliers"] >= 18 and m["ncc"] > r["ncc"]:
            m["mirrored"] = True
            return m
    return r


def verify(q: QueryFeatures, cand: Image.Image) -> dict:
    """반환: inliers, ncc(겹친 부분 일치도 0~1), overlap(질문 사진 중 겹친 비율)"""
    res = {"inliers": 0, "ncc": 0.0, "overlap": 0.0, "cand_cover": 0.0, "mirrored": False}
    if q.des is None or len(q.kp) < 10:
        return res
    g = _gray(cand)
    kp, des = _orb().detectAndCompute(g, None)
    if des is None or len(kp) < 10:
        return res
    bf = cv2.BFMatcher(cv2.NORM_HAMMING)
    pairs = bf.knnMatch(des, q.des, k=2)
    good = []
    for p in pairs:
        if len(p) == 2 and p[0].distance < 0.78 * p[1].distance:
            good.append(p[0])
        elif len(p) == 1:
            good.append(p[0])
    if len(good) < 12:
        return res
    src = np.float32([kp[m.queryIdx].pt for m in good]).reshape(-1, 1, 2)
    dst = np.float32([q.kp[m.trainIdx].pt for m in good]).reshape(-1, 1, 2)
    H, mask = cv2.findHomography(src, dst, cv2.RANSAC, 6.0)
    qh, qw = q.gray.shape
    if not _sane(H, g.shape[1], g.shape[0], qw, qh):
        return res
    inl = int(mask.sum())
    if inl < 0.15 * len(good) and inl < 40:
        return res
    res["inliers"] = inl
    if inl < 12:
        return res
    # 후보 사진을 질문 사진 좌표로 옮겨 겹치는 부분 비교
    warped = cv2.warpPerspective(g, H, (qw, qh), flags=cv2.INTER_AREA)
    valid = cv2.warpPerspective(np.full(g.shape, 255, np.uint8), H, (qw, qh)) > 200
    valid = cv2.erode(valid.astype(np.uint8), np.ones((5, 5), np.uint8)) > 0
    overlap = float(valid.mean())
    res["overlap"] = overlap
    # 후보 사진 중 질문 사진 안에 들어오는 비율
    ch, cw = g.shape
    corners = cv2.perspectiveTransform(np.float32([[0, 0], [cw, 0], [cw, ch], [0, ch]]).reshape(-1, 1, 2), H)
    poly = corners.reshape(-1, 2).astype(np.float32)
    area = abs(cv2.contourArea(poly))
    if area > 1:
        rect = np.float32([[0, 0], [qw, 0], [qw, qh], [0, qh]])
        try:
            inter, _ = cv2.intersectConvexConvex(poly, rect)
            res["cand_cover"] = float(min(1.0, inter / area))
        except cv2.error:
            pass
    if overlap < 0.08:
        return res
    a = cv2.GaussianBlur(q.gray, (5, 5), 0).astype(np.float32)[valid]
    b = cv2.GaussianBlur(warped, (5, 5), 0).astype(np.float32)[valid]
    a -= a.mean()
    b -= b.mean()
    den = float(np.sqrt((a * a).sum() * (b * b).sum())) + 1e-6
    res["ncc"] = float((a * b).sum() / den)
    return res
