"""어떤 파일이 사진이고 영상인지."""
from __future__ import annotations

import os

JPEG_EXT = {".jpg", ".jpeg", ".jpe", ".jfif"}
IMAGE_EXT = JPEG_EXT | {".png", ".bmp", ".gif", ".webp", ".tif", ".tiff", ".avif"}
HEIF_EXT = {".heic", ".heif", ".hif"}
RAW_EXT = {".cr2", ".cr3", ".crw", ".nef", ".nrw", ".arw", ".srf", ".sr2", ".dng", ".orf",
           ".rw2", ".raf", ".pef", ".srw", ".x3f", ".3fr", ".kdc", ".mrw", ".erf", ".rwl", ".iiq"}
VIDEO_EXT = {".mp4", ".mov", ".m4v", ".avi", ".mkv", ".wmv", ".mts", ".m2ts", ".3gp", ".webm",
             ".mpg", ".mpeg", ".flv", ".insv", ".mxf", ".vob", ".asf"}


def kind_of(path: str) -> str | None:
    ext = os.path.splitext(path)[1].lower()
    if ext in IMAGE_EXT:
        return "image"
    if ext in HEIF_EXT:
        return "heif"
    if ext in RAW_EXT:
        return "raw"
    if ext in VIDEO_EXT:
        return "video"
    return None
