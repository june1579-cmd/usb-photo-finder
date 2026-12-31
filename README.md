# 소트박스 (SortBox)

외장하드와 PC 에 흩어진 사진과 동영상을 나누어 보고, 날짜 폴더로 정리하고, 백업에 빠진 것을 찾고, 지울 것을 고르는 Windows 프로그램입니다.
사진과 동영상을 지우지 않습니다. 표시하거나 한 폴더로 모아 줄 뿐이고, 지우는 일은 탐색기에서 직접 합니다.

| 자리 | 하는 일 |
| --- | --- |
| `app/sortbox` | 엔진(Python 3.13)과 화면(HTML). 훑기 `scan` `meta`, 분석 `worker` `faces` `clipmodel` `quality`, 묶기 `brain`, 파일 다루기 `ops`, 서버 `server` |
| `launcher` | `SortBox.exe`. 처음 한 번 `parts` 를 `runtime` 으로 풀고, 엔진을 켜서 그 화면을 보여 주는 창(Go, Wails) |
| `tools/build_runtime.py` | 공식 Python 과 라이브러리, AI 모델을 모아 `parts` 를 만든다 |
| `tests/library.py` | 시험용 드라이브(그림을 그려 만든 사진)를 만든다 |
| `tests/e2e.py` | 화면을 눌러 가며 처음부터 끝까지 해 보고, 일을 하나 마칠 때마다 파일이 사라지지 않았는지 모두 세어 본다 |

만들면서 돌려 보기(리눅스, 맥):

    python tests/library.py /tmp/lib
    python tests/e2e.py /tmp/lib /tmp/result

쓰는 법은 `사용법.txt`, 함께 쓴 공개 소프트웨어는 `라이선스.txt` 에 있습니다.
