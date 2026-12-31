# 무브박스 (MoveBox)

아이폰과 갤럭시의 사진과 동영상을 케이블로 원하는 드라이브에 빠르게 옮기는 Windows 프로그램입니다.
실행 파일 하나이고 설치가 없습니다. 쓰는 법은 [사용법.txt](사용법.txt), [Guide.txt](Guide.txt)에 있습니다.

함께 쓰는 **아이폰 앱**(`ios`)은 고른 드라이브나 웹하드를 나만의 iCloud 처럼 씁니다. 사진과 동영상, 파일, 연락처와 일정, 아이폰 전체 백업까지 다룹니다.
설치하는 법은 [아이폰 앱 설치.txt](아이폰%20앱%20설치.txt)에 있습니다.

이 갈래(`movebox`)는 `main` 의 USB 사진 찾기와 파일을 나누지 않습니다. 빌드도 따로 돕니다.

## 하는 일

- 아직 옮기지 않은 것만 골라 `아이폰 사진\2026-12\20261229_113000_IMG_0001.HEIC` 처럼 찍은 달 폴더에 넣습니다.
- 기간, 사진·동영상, 미리보기로 고를 수 있습니다.
- 외장하드, USB 메모리, PC 안의 디스크, 네트워크 드라이브 어디에나 넣습니다.
- 파일마다 값을 견줍니다. 받은 내용, 드라이브에서 다시 읽은 내용, 그리고 아이폰은 스스로 계산한 원본의 값(SHA-1)까지.
- 값이 같은 것만, 사용자가 단추를 눌렀을 때만 휴대폰에서 지웁니다.
- 케이블이나 드라이브가 빠지면 기다렸다가 이어서 옮깁니다.
- 한국어와 영어, 다섯 가지 색상을 고를 수 있습니다.
- 고른 드라이브를 아이폰 앱의 서버로 엽니다. 같은 Wi-Fi 에서는 바로, 밖에서는 Tailscale 로 연결합니다.

## 짜임새

| 자리 | 하는 일 |
| --- | --- |
| `internal/phone` | 아이폰과 안드로이드가 함께 쓰는 모양(파일 창구, 오류의 까닭)을 정합니다. |
| `internal/apple` | Apple 서비스(127.0.0.1:27015)를 거쳐 아이폰의 사진 폴더를 읽습니다. 여러 조각을 한꺼번에 청해 케이블을 놀리지 않습니다. |
| `internal/android` | Windows 의 휴대용 장치 기능(MTP)으로 갤럭시와 다른 안드로이드의 사진을 읽고 지웁니다. |
| `internal/library` | 아이폰의 사진 목록을 만듭니다. 찍은 때, 라이브 포토의 짝, 편집본, 숨김, 휴지통을 가립니다. |
| `internal/preview` | 원본의 앞부분만 읽어 HEIC, JPEG 와 동영상의 작은 사진을 만듭니다. |
| `internal/mover` | 옮기고, 다시 읽어 견주고, 넣은 폴더의 `.movebox/moved.jsonl` 에 적습니다. 아이폰은 가장 빠른 갈래 수를 재어 가며 받습니다. |
| `internal/drive` | 넣을 수 있는 드라이브를 찾고, 디스크에 정말 적혔는지 다시 읽습니다. |
| `internal/wpd`, `internal/erase` | 옮긴 것을 지웁니다. 같은 파일인지 확실하지 않으면 지우지 않습니다. |
| `internal/cloud` | 아이폰 앱의 서버입니다. 드라이브의 폴더를 S3 방식으로 열고, 케이블로 옮겨 둔 사진의 목록도 만듭니다. 약속은 [docs/store.md](docs/store.md)에 있습니다. |
| `internal/outside` | 밖에서 쓰는 길(Tailscale Funnel)입니다. |
| `internal/apple/backup.go` | 아이폰 전체 백업을 받습니다. Apple 의 프로그램이 복원할 수 있는 모양 그대로입니다. |
| `signer`, `internal/signer` | 아이폰 앱의 사용 허가(무료 계정이면 7일)를 Apple 에서 새로 받는 도우미와, 그것을 부르는 부분입니다. 아래에 적었습니다. |
| `internal/app` | 연결 상태를 살피고 화면과 이야기합니다. |
| `frontend` | 화면입니다. 말은 `text.js`, 색상은 `themes.css` 에 있습니다. |
| `internal/fakephone`, `internal/fakegalaxy`, `tests` | 시험용 가짜 휴대폰입니다. 실행 파일에는 들어가지 않습니다. |

## 아이폰이 케이블로 사진을 지우는 규칙

iOS 17 부터 26 까지에서 알아낸 것입니다. `internal/erase` 와 시험용 `internal/fakephone/explorer.go` 가 이 규칙을 따릅니다.

- 사진 한 장은 여러 부분으로 보입니다: 원본, 편집한 모습, 편집 기록(.AAE), 라이브 포토의 동영상.
- 부분을 하나 지우면 표시만 남고 목록에서 사라집니다. 모든 부분에 표시가 되어야 사진이 정말로 지워집니다. 케이블을 다시 꽂으면 남은 사진의 부분이 모두 다시 보입니다.
- 이 아이폰으로 찍은 것은 `IMG_0001`, `IMG_E0001`, `IMG_O0001` 로 보이지만, 받은 것은 부분마다 새로 지은 이름과 파일이 만들어진 시각으로 보입니다.
  그래서 이름 대신 파일 정보의 Keywords 에 든 고유 번호(`RUUID^…`, 사진 앱 목록의 `ZUUID`)로 짝을 짓습니다.
- 편집한 동영상에 첫 장면 그림(`FullSizeRender.jpg`)이 딸려 있으면, 아이폰은 그 그림까지 지워지기를 기다리면서 그림을 보여 주지 않습니다.
  그런 동영상은 케이블로 지울 수 없어, 화면에서 사진 앱으로 지우는 방법을 알려 줍니다.

지워지지 않는 사진의 까닭을 찾을 때는 `cmd/phoneprobe` 로 아이폰과 Windows 가 말하는 것을 파일에 적어 봅니다. 읽기만 합니다.

## 아이폰 앱의 7일 기한을 늘리는 법

무료 Apple 계정으로 넣은 앱은 사용 허가(provisioning profile)가 있는 7일 동안만 열립니다. 무브박스는 앱을 다시 넣지 않고 허가만 새로 넣습니다.

1. `signer`(Rust, 공개 라이브러리 [isideload](https://crates.io/crates/isideload))가 Apple 에서 그 앱의 허가를 새로 받습니다. 받을 때마다 기한이 7일로 다시 시작합니다.
2. `internal/apple/permit.go` 가 케이블이나 같은 Wi-Fi 로 아이폰의 `com.apple.misagent` 에 넣습니다. 앱을 서명한 인증서가 새 허가에 들어 있을 때만 됩니다.
3. 인증서가 바뀌었거나, 무브박스 옆의 `MoveBox.ipa` 가 더 새 판이면 케이블로 앱을 다시 넣습니다. 자료는 그대로입니다.
4. 앱은 허가만 바뀐 것을 스스로 알 수 없어서, PC 가 `/x/info` 와 `/x/news` 의 `signed` 로 알려 줍니다.

- 기한 사흘 전부터 하고, 이틀 전까지 못 했으면 PC 에 알립니다. 언제 다시 해 볼지는 까닭마다 다릅니다(`internal/app/signed.go`).
- 애플이 계정의 앱을 막았으면(0xe8008024, 0xe8008018) 되풀이하지 않습니다.
- 암호는 로그인할 때 도우미의 표준 입력으로만 지나가고 어디에도 적지 않습니다. 로그인 표는 Windows 자격 증명(`MoveBox`)에 있습니다.
- 로그인할 때 드는 확인값(anisette)은 공개 서버에서 받습니다. 서버의 목록은 `signer/src/servers.rs` 에 있습니다. 계정과 암호는 그리로 가지 않습니다.
- Apple 이 로그인 방식을 바꾸면 `signer/Cargo.toml` 의 라이브러리를 새 판으로 바꾸고 `python3 signer/licenses.py LICENSES.txt` 를 부릅니다.
- 시험은 가짜 도우미(`cmd/fakesigner`)로 합니다. Apple 에는 묻지 않습니다. `node tests/sign.cjs <devserver> <fakesigner>`

## 아이폰 앱

| 자리 | 하는 일 |
| --- | --- |
| `ios/Core` | 화면이 없는 핵심입니다: 서명, 저장소와 이야기하기, 기록장, 끊겨도 이어서 보내기. 맥이 아니어도 시험할 수 있습니다. |
| `ios/MoveBox` | 화면과, 사진 앱·연락처·캘린더와 주고받는 부분입니다. |
| `ios/MoveBoxTests`, `ios/MoveBoxUITests` | 가상 아이폰 안에서 도는 시험입니다. |
| `cmd/cloudserver` | 시험할 때 PC 노릇을 하는 서버입니다. 진짜 무브박스와 같은 `internal/cloud` 를 씁니다. |

보관할 곳은 S3 방식으로 이야기할 수 있으면 무엇이든 더할 수 있습니다. 지금은 PC(무브박스), Hugging Face 비공개 버킷, S3 방식 저장소가 있습니다.

```
cd ios/Core && swift test                      # MB_LINK, MB_PLAIN, MB_S3 를 주면 진짜 서버와도 시험한다
cd ios && xcodegen generate && ./ci.sh ipa     # 맥에서 설치 파일 만들기(서명 없음)
```

`ios` 를 고쳐 올리면 GitHub Actions(`.github/workflows/iphone.yml`)가 맥 서버에서 앱을 만들고, 가상 아이폰에서 사람이 쓰는 순서대로 눌러 본 뒤,
보관된 파일이 넣은 사진과 바이트까지 같은지 견줍니다.

## 빌드와 시험

이 갈래에 올리면 GitHub Actions(`.github/workflows/movebox.yml`)가 Windows 에서 시험하고 실행 파일을 만들어
[Releases 의 movebox-latest](https://github.com/june1579-cmd/usb-photo-finder/releases/tag/movebox-latest)에 올립니다.

갤럭시 쪽은 [가상 갤럭시 시험장](.github/workflows/lab.yml)에서 따로 봅니다. QEMU 안에 Windows 를 깔고, 안드로이드처럼 답하는
가상 휴대폰을 USB 로 꽂아 목록부터 지우기까지 눌러 봅니다. `movebox-lab` 갈래에 올리면 돕니다.

```
go test ./internal/...
go build -o devserver ./cmd/devserver && node tests/ui.cjs ./devserver shots   # 화면을 처음부터 끝까지 눌러 보기
GOOS=windows go build -tags desktop,production,noasm -ldflags "-H windowsgui" -o MoveBox.exe .
```
