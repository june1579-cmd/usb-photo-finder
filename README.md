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

## 정리 기능 (v1.1)

[정리] 탭: 폴더를 한 번 분석(이어하기 가능)한 뒤 묶어 보고, 복사·이동·휴지통·폴더로 내보내기·이동 되돌리기.

| 묶음 | 방법 | 참고한 프로그램 |
|---|---|---|
| 인물 | YuNet 얼굴 찾기 + SFace 128차원 얼굴 지문 → 좋은 얼굴부터 평균 얼굴과 비교해 묶고(0.45) 비슷한 묶음 합치기(0.55). 이름 붙이기·합치기·빼기·옮기기, 기준 사진 등록 | Immich·PhotoPrism(자동 묶기 후 이름), digiKam(기준 얼굴·YuNet/SFace) |
| 사람 수 | 사진 높이 3.5% 이상·가장 큰 얼굴의 35% 이상인 얼굴 수 (멀리 있는 군중 제외) | Excire(단체 사진 찾기) |
| 상황·장르 | CLIP 글-사진 비교 + 비교용 일반 설명보다 더 맞을 때만 분류, 예시 사진 분류, 스크린샷 규칙 | Google 포토(스크린샷·문서 분리), Apple(장면) |
| 시간 | 연/월, 촬영 끊김 기준 이벤트, 30km 이상 이동 시 이벤트 나눔 + 장소 이름 | Apple 순간, LibrePhotos 이벤트 앨범 |
| 장소 | GPS → GeoNames 오프라인 역지오코딩(국내 읍·면·동 한글, 해외 도시), 먼 바다 등은 이름 없음 | LibrePhotos Places |
| 연속 촬영 | 30초 안·AI 유사도 0.92 이상, 가장 선명한 사진 대표 | Google Photo Stacks |

모델 라이선스: CLIP(MIT), YuNet(MIT), SFace(Apache-2.0). 지역 자료: GeoNames(CC-BY 4.0) — `tools/build_places.py`.
