# USB 사진 찾기 (USB Photo Finder)

스크린샷이나 사진 한 장을 넣으면 USB 외장하드에서 **같은 사진 전부**와 **비슷한 사진 전부**를 찾아 주는 Windows 프로그램.

- 미리 분석(색인)하지 않고, [찾기] 를 누를 때 드라이브를 훑으며 검색
- 한 번 본 사진의 '지문'은 PC에 기억해 다음 검색을 빠르게 (끌 수 있음)
- 같은 사진: 사본, 축소, 압축, 스크린샷(상태바·검은 여백 포함), 잘라낸 사진, 좌우반전, 회전, 보정, HEIC/RAW, 동영상 속 장면
- 비슷한 사진: CLIP 이미지 AI로 내용이 비슷한 사진
- 결과: 열기, 폴더에서 보기, 복사, 이동, 휴지통, CSV 저장

사용법은 [사용법.txt](사용법.txt) 참고.

## 어떻게 찾나

| 단계 | 하는 일 | 쓰는 기술 |
|---|---|---|
| 1. 빠르게 훑기 | JPEG 는 파일 앞 128KB 의 EXIF 썸네일만 읽어 USB 읽기량을 줄임. HEIC·RAW(내장 미리보기)·동영상(장면 8개) | Pillow, pillow-heif, rawpy(LibRaw), PyAV(FFmpeg) |
| 2. 같은 사진 후보 | 지각 해시(pHash·dHash). 질문 사진은 회전·반전·여백 제거·스크린샷 사진영역 버전까지 비교 | 자체 구현(numpy DCT) |
| 3. 비슷한 사진 | CLIP ViT-B/32 이미지 임베딩 코사인 유사도 | ONNX Runtime + Xenova/clip-vit-base-patch32 (양자화 89MB) |
| 4. 원본으로 확인 | 후보만 원본을 읽어 ORB 특징점 + RANSAC 호모그래피로 정렬 후 겹친 부분 상관계수로 판정 → 잘린 사진·화면 속 사진도 '같은 사진'으로 | OpenCV |

참고한 오픈소스: [czkawka](https://github.com/qarmin/czkawka) (해시 캐시 방식), [imagededup](https://github.com/idealo/imagededup) (해시/CNN 중복 탐지), [imgdupes](https://github.com/knjcode/imgdupes) (질문 사진 기준 탐색).

## 빌드

`main` 에 push 하면 GitHub Actions(windows-latest)가 PyInstaller 로 실행 파일을 만들고, 빌드된 exe 로 자체 점검(`--selftest`)까지 통과하면 Releases 에 `USBPhotoFinder-windows.zip` 을 올립니다.

로컬 실행:

```
pip install -r requirements.txt
curl -L -o models/vision_model_quantized.onnx https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/main/onnx/vision_model_quantized.onnx
python run.py
```

## 다음 단계: 사진 정리 기능 (계획)

검색 엔진이 이미 만드는 CLIP 임베딩·EXIF 를 그대로 써서 '미리보기 후 정리' 화면을 붙일 예정.

- **얼굴**: OpenCV 내장 YuNet(얼굴 찾기) + SFace(얼굴 비교) ONNX 모델 → 같은 사람끼리 묶기 (모델 수십 MB, CPU로 동작)
- **지역**: EXIF GPS → 오프라인 역지오코딩(시/군/구) + 날짜 → "2024-08 부산 해운대구" 식 폴더 제안
- **활동/종류**: CLIP 텍스트 모델로 "서핑", "바다", "음식", "단체사진", "문서/영수증", "스크린샷" 등 분류
- **정리 방식**: 분류 결과를 먼저 보여 주고 확인한 것만 복사/이동, 되돌리기 기록 남김
