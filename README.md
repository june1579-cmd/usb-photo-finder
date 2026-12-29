# 무브박스 (MoveBox)

아이폰의 사진과 동영상을 케이블로 외장하드에 빠르게 옮기는 Windows 프로그램입니다.
실행 파일 하나이고 설치가 없습니다. 쓰는 법은 [사용법.txt](사용법.txt)에 있습니다.

이 갈래(`movebox`)는 `main` 의 USB 사진 찾기와 파일을 나누지 않습니다. 빌드도 따로 돕니다.

## 하는 일

- 아직 옮기지 않은 것만 골라 `아이폰 사진\2026-12\20261229_113000_IMG_0001.HEIC` 처럼 찍은 달 폴더에 넣습니다.
- 기간, 사진·동영상, 미리보기로 고를 수 있습니다.
- 파일마다 세 값을 견줍니다. 받은 내용, 외장하드에서 다시 읽은 내용, 아이폰이 스스로 계산한 원본의 값(SHA-1).
- 세 값이 같은 것만, 사용자가 단추를 눌렀을 때만 아이폰에서 지웁니다.
- 케이블이나 외장하드가 빠지면 기다렸다가 이어서 옮깁니다.

## 짜임새

| 자리 | 하는 일 |
| --- | --- |
| `internal/apple` | Apple 서비스(127.0.0.1:27015)를 거쳐 아이폰의 사진 폴더를 읽습니다. 여러 조각을 한꺼번에 청해 케이블을 놀리지 않습니다. |
| `internal/library` | 사진 목록을 만듭니다. 찍은 때, 라이브 포토의 짝, 편집본, 숨김, 휴지통을 가립니다. |
| `internal/preview` | 사진 앱의 작은 사진을 볼 수 없을 때, 원본의 앞부분만 읽어 HEIC 와 동영상의 작은 사진을 만듭니다. |
| `internal/mover` | 옮기고, 다시 읽어 견주고, 외장하드의 `.movebox/moved.jsonl` 에 적습니다. |
| `internal/wpd`, `internal/erase` | Windows 의 휴대용 장치 기능으로 지웁니다. 같은 파일인지 확실하지 않으면 지우지 않습니다. |
| `internal/app` | 연결 상태를 살피고 화면과 이야기합니다. |
| `frontend` | 화면입니다. |
| `internal/fakephone`, `tests/fake_wpd` | 시험용 가짜 아이폰입니다. 실행 파일에는 들어가지 않습니다. |

## 빌드와 시험

이 갈래에 올리면 GitHub Actions(`.github/workflows/movebox.yml`)가 Windows 에서 시험하고 실행 파일을 만들어
[Releases 의 movebox-latest](https://github.com/june1579-cmd/usb-photo-finder/releases/tag/movebox-latest)에 올립니다.

```
go test ./internal/...
go build -o devserver ./cmd/devserver && node tests/ui.cjs ./devserver shots   # 화면을 처음부터 끝까지 눌러 보기
GOOS=windows go build -tags desktop,production,noasm -ldflags "-H windowsgui" -o MoveBox.exe .
```
