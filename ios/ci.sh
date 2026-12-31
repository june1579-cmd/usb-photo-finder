#!/bin/bash
# 맥에서 아이폰 앱을 만들고 시험한다. 사용: ios/ci.sh ipa | app | build-tests | test
set -euo pipefail
cd "$(dirname "$0")"
OUT="$PWD/build/out"; DD="$PWD/build/dd"; mkdir -p "$OUT/shots" "$OUT/logs"
BUNDLE=app.movebox.personal

build() { # 이름, 나머지는 xcodebuild 에 넘길 것
  local name=$1; shift
  if ! xcodebuild -project MoveBox.xcodeproj -scheme MoveBox -derivedDataPath "$DD" "$@" > "$OUT/logs/$name.log" 2>&1; then
    echo "::group::$name 실패"; grep -E "error:|\*\* .* \*\*|XCTAssert|failed:|Fatal|fatal|없음:|안 됨:" "$OUT/logs/$name.log" | sed "s#$PWD/##g" | sort -u | head -90; echo "::endgroup::"
    return 1
  fi
  grep -E "warning:" "$OUT/logs/$name.log" | grep "/ios/" | sed "s#$PWD/##g" | sort -u | head -40 || true
}

case "${1:-}" in
ipa)
  build device -configuration Release -sdk iphoneos -destination "generic/platform=iOS" MARKETING_VERSION="$(TZ=Asia/Seoul date +%Y.%-m.%-d)" CURRENT_PROJECT_VERSION="${GITHUB_RUN_NUMBER:-1}" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="" build
  APP="$DD/Build/Products/Release-iphoneos/MoveBox.app"
  rm -rf "$OUT/Payload" "$OUT/MoveBox.ipa"; mkdir "$OUT/Payload"; cp -R "$APP" "$OUT/Payload/"
  (cd "$OUT" && zip -qry MoveBox.ipa Payload && rm -rf Payload)
  /usr/libexec/PlistBuddy -c "Print CFBundleIdentifier" -c "Print CFBundleShortVersionString" -c "Print CFBundleVersion" -c "Print MinimumOSVersion" -c "Print BGTaskSchedulerPermittedIdentifiers" "$APP/Info.plist"
  lipo -archs "$APP/MoveBox"; ls -lh "$OUT/MoveBox.ipa"; shasum -a 256 "$OUT/MoveBox.ipa"
  ;;
app) # build-tests 가 만든 가상 아이폰용 앱을 묶는다. 다른 iOS 가 있는 맥에 넘겨 GIVEN 으로 시험한다
  tar -cf "$OUT/app.tar" -C "$DD/Build/Products/Debug-iphonesimulator" MoveBox.app; ls -lh "$OUT/app.tar"
  ;;
build-tests)
  build build-tests -configuration Debug -sdk iphonesimulator -destination "generic/platform=iOS Simulator" OTHER_SWIFT_FLAGS='$(inherited) -Xfrontend -warn-long-expression-type-checking=1500 -Xfrontend -warn-long-function-bodies=3000' build-for-testing
  ;;
test) # tools 폴더에 cloudserver, versitygw, media, gifts 가 있어야 한다
  T="$PWD/../tools"; W=/tmp/mb; rm -rf $W; mkdir -p "$W/pc/무브박스/파일/강습 자료" "$W/pc/여행/제주 2025" "$W/pc/음악" $W/gw/movebox $W/ctl
  for N in 2001 2004 2007 2010 2013 2016; do cp "$T/media/IMG_$N.JPG" "$W/pc/여행/제주 2025/바다 $N.jpg"; done; cp "$T/media/IMG_2202.MOV" "$W/pc/여행/제주 2025/파도.mov"
  printf 'x' > "$W/pc/음악/파도 소리.mp3"; printf 'x' > "$W/pc/음악/노래 10.mp3"; printf 'xx' > "$W/pc/음악/노래 2.mp3"; printf 'x' > "$W/pc/설치 파일.exe"
  printf '송정 서핑 강습 계약서\n\n1. 강습은 두 시간입니다.\n2. 보드와 웨트슈트를 빌려 드립니다.\n' > "$W/pc/무브박스/파일/계약서.txt"; cp "$T/media/IMG_2003.JPG" "$W/pc/무브박스/파일/강습 자료/사진.jpg"; cp "$T/media/IMG_2005.JPG" "$W/pc/무브박스/파일/해변 안내도.jpg"
  printf '다른 앱에서 넘겨받았습니다.\n' > "$W/넘겨받은 파일.txt"
  A=arm64; [ "$(uname -m)" = x86_64 ] && A=amd64; mv "$T/$A"/* "$T/"; chmod +x "$T/cloudserver" "$T/versitygw"
  "$T/cloudserver" -dir $W/pc -link $W/link.txt -ctl $W/ctl > "$OUT/logs/pc.log" 2>&1 & PC=$!
  "$T/versitygw" --access TESTKEY --secret TESTSECRET --port 127.0.0.1:7070 posix $W/gw > "$OUT/logs/gw.log" 2>&1 & GW=$!
  sleep 3; cat "$OUT/logs/pc.log" | cut -c1-80
  TYPE=${DEVICE:-iPhone-13-Pro} # 이 기종이 쓸 수 있는 것 가운데 가장 새 iOS. 다른 기종에만 맞는 iOS 도 목록에 있다
  RUNTIME=$(xcrun simctl list runtimes -j | python3 -c "import json,sys; r=[x for x in json.load(sys.stdin)['runtimes'] if x['isAvailable'] and x['platform']=='iOS' and any(d['identifier'].endswith('.'+sys.argv[1]) for d in x.get('supportedDeviceTypes',[]))]; print(sorted(r,key=lambda x:[int(n) for n in x['version'].split('.')])[-1]['identifier'])" "$TYPE")
  sudo systemsetup -settimezone Asia/Seoul > /dev/null 2>&1 || true
  ID=$(xcrun simctl create "movebox" "com.apple.CoreSimulator.SimDeviceType.$TYPE" "$RUNTIME")
  G="$HOME/Library/Developer/CoreSimulator/Devices/$ID/data/Library/Preferences"; mkdir -p "$G" # 켜기 전에 한국어로 정해 둔다
  python3 -c "import os,plistlib,sys; p=sys.argv[1]; d=plistlib.load(open(p,'rb')) if os.path.exists(p) else {}; d.update(AppleLanguages=['ko-KR','en-US'],AppleLocale='ko_KR'); plistlib.dump(d,open(p,'wb'))" "$G/.GlobalPreferences.plist"
  xcrun simctl bootstatus "$ID" -b > /dev/null; echo "$TYPE $RUNTIME 켜짐 $(date +%T)"
  APP="$DD/Build/Products/Debug-iphonesimulator/MoveBox.app"
  for N in 1 2 3 4 5 6; do if xcrun simctl install "$ID" "$APP"; then break; fi; [ $N = 6 ] && exit 1; sleep 15; done
  for S in contacts calendar reminders; do xcrun simctl privacy "$ID" grant $S $BUNDLE || true; done # 사진은 첫 시험이 사람처럼 허용한다
  xcrun simctl addmedia "$ID" "$T"/media/*; echo "사진 넣음 $(date +%T)"
  # 상태 막대를 보기 좋게
  xcrun simctl status_bar "$ID" override --time 9:41 --batteryState charged --batteryLevel 100 --cellularBars 4 --wifiBars 3 || true
  export TEST_RUNNER_MB_S3=http://127.0.0.1:7070 TEST_RUNNER_SHOTS="$OUT/shots" TEST_RUNNER_MB_DROP="$W/넘겨받은 파일.txt" TEST_RUNNER_MB_STOP="$W/stop" TEST_RUNNER_MB_CTL="$W/ctl" TEST_RUNNER_MB_GIFTS="$T/gifts"
  FAILED=0
  fresh() { # 빈 드라이브와 새 열쇠로 PC 를 다시 켠다
    kill $PC 2>/dev/null || true; sleep 1; rm -rf "$W/pc/아이폰 사진" "$W/pc/무브박스/.movebox" "$W/pc/무브박스/연락처와 캘린더" "$W/pc/home/outbox.json" $W/ctl/*
    "$T/cloudserver" -dir $W/pc -link $W/link.txt -ctl $W/ctl >> "$OUT/logs/pc.log" 2>&1 & PC=$!
    sleep 2; export TEST_RUNNER_MB_LINK="$(cat $W/link.txt)"
    ( while kill -0 $PC 2>/dev/null; do if [ -f "$W/stop" ]; then rm -f "$W/stop"; kill $PC; echo "시험이 PC 를 끔 $(date +%T)" >> "$OUT/logs/pc.log"; fi; sleep 1; done ) > /dev/null 2>&1 & # 시험이 끄라고 하면 끈다
  }
  spent() { ps -o time= -p "$1" | awk -F: '{n=0; for (i=1;i<=NF;i++) n=n*60+$i; print n}'; } # 켜진 뒤로 쓴 CPU(초)
  running() { ps -Ao pid=,command= | awk '/MoveBox\.app\/MoveBox/ && !p {p=$1} END {print p}'; }
  watch() { # 앱이 멈춰 서면 그때 무엇을 하고 있었는지 적어 둔다: CPU 를 30초 넘게 다 쓰거나, 시험이 80초 동안 한 걸음도 나아가지 않을 때
    local hot=0 still=0 size=0 made=0 now pid f
    while sleep 10; do
      pid=$(running) || true; [ -n "$pid" ] || continue
      if ps -o pcpu= -p "$pid" | awk '{exit !($1 > 85)}'; then hot=$((hot+1)); else hot=0; fi
      now=$(stat -f %z "$OUT/logs/$1.log" 2>/dev/null || echo 0); if [ "$now" = "$size" ]; then still=$((still+1)); else still=0; size=$now; fi
      if { [ $hot = 3 ] || [ $still = 8 ]; } && [ $made -lt 6 ]; then
        made=$((made+1)); f="$OUT/logs/hang-$1-$made.txt"; ps -Aro pcpu=,time=,comm= | head -12 > "$f.busy" || true; sudo sample "$pid" 2 -file "$f" > /dev/null 2>&1 || true
        # 2초 동안 2,000번 남짓 들여다본다. 그보다 훨씬 적으면 앱이 아니라 맥이 바쁜 것이고, 쉬고 있던 몫이 크면 앱은 멈춘 것이 아니다
        echo "멈춘 듯함: $1 $(date +%T) CPU $hot 그대로 $still · 들여다본 것 $(awk '/com\.apple\.main-thread/ && !n {n=$1} END {print n+0}' "$f")번 · 맥 $(uptime | sed 's/.*averages*: //')"; sudo tee -a "$f" < "$f.busy" > /dev/null || true; rm -f "$f.busy"
      fi
    done
  }
  calm() { # 시험이 물으면, 앱이 가만히 있는 8초 동안 CPU 를 몇 초나 쓰는지 재어 알려 준다. 화면이 끝없이 다시 그려지면 8에 가깝다
    local pid a b
    while sleep 1; do
      [ -f $W/ctl/calm ] || continue
      pid=$(running); a=$(spent "${pid:-0}" || true); sleep 8; b=$(spent "${pid:-0}" || true); rm -f $W/ctl/calm
      echo "$a $b" | awk 'NF == 2 {printf "%.2f\n", $2-$1; exit} {print 99}' > $W/ctl/calmed
    done
  }
  run() { # 이름, 시험
    local name=$1; shift; echo "$name $(date +%T)"
    xcrun simctl terminate "$ID" $BUNDLE > /dev/null 2>&1 || true; sleep 3 # 앞의 시험이 앱을 끄는 중이면 켜지지 않는다
    watch "$name" & local W8=$!
    calm & local C8=$!
    build "$name" -configuration Debug -destination "id=$ID" -test-timeouts-enabled YES -default-test-execution-time-allowance 600 -maximum-test-execution-time-allowance 900 "$@" test-without-building || FAILED=1
    kill $W8 $C8 2>/dev/null || true
    grep -hE "\[측정\]|Test Case .*(passed|failed|skipped)|Test skipped" "$OUT/logs/$name.log" | sed 's/^.*\(Test Case\|\[측정\)/\1/' | sort -u | head -60 || true
  }
  W1="-only-testing:MoveBoxUITests/WalkTests"
  fresh; run first $W1/test0First
  [ $FAILED = 0 ] || xcrun simctl privacy "$ID" grant photos $BUNDLE || true
  fresh; run unit -only-testing:MoveBoxTests
  if [ -n "${GIVEN:-}" ]; then # 앱 안의 시험은 여기서 만든 앱으로 끝났다. 화면 시험은 넘겨받은 앱으로 한다
    rm -rf "$APP"; tar -xf "$GIVEN" -C "$(dirname "$APP")"; xcrun simctl install "$ID" "$APP"
    echo "넘겨받은 앱: Xcode $(/usr/libexec/PlistBuddy -c "Print DTXcode" "$APP/Info.plist") · $(/usr/libexec/PlistBuddy -c "Print DTSDKName" "$APP/Info.plist")"
  fi
  fresh; run ui $W1/test1Everything $W1/test2Photos $W1/test3Files $W1/test7Drive $W1/test8Receive $W1/test4Keep
  xcrun simctl ui "$ID" appearance dark; TEST_RUNNER_MB_KIND=어두움 run dark $W1/test6Around
  xcrun simctl ui "$ID" appearance light; xcrun simctl ui "$ID" content_size extra-extra-extra-large; TEST_RUNNER_MB_KIND=큰글자 run large $W1/test6Around
  xcrun simctl ui "$ID" content_size large; run looks $W1/test5Looks
  # 보관된 파일이 넣은 원본과 바이트까지 같은지 밖에서 센다
  python3 - "$T/media" "$W/pc" "$W/gw/movebox" <<'P' | tee "$OUT/logs/compare.txt" || FAILED=1
import hashlib, os, sys
def sums(d):
    out = {}
    for r, _, fs in os.walk(d):
        for f in fs: out.setdefault(hashlib.sha256(open(os.path.join(r, f), "rb").read()).hexdigest(), []).append(os.path.relpath(os.path.join(r, f), d))
    return out
want = sums(sys.argv[1]); bad = 0
for name, d in (("PC", sys.argv[2]), ("S3", sys.argv[3])):
    have = sums(d) if os.path.isdir(d) else {}
    miss = [v[0] for k, v in want.items() if k not in have]
    print(f"{name}: 넣은 {len(want)}개 가운데 그대로 있는 것 {len(want) - len(miss)}개", "빠진 것 " + ", ".join(miss) if miss else "")
    bad += len(miss)
    for v in sorted(sum(have.values(), []))[:12]: print("   ", v)
sys.exit(1 if bad else 0)
P
  xcrun simctl ui "$ID" content_size large; fresh; run cable $W1/test9Cable $W1/testCalm $W1/testSigned # 처음부터 케이블로 보관하고, 뽑고, 기다린다. 가만히 있을 때. 앱의 기한
  (cd $W && find pc -type f | sort | head -120) > "$OUT/logs/files.txt" || true
  kill $PC $GW 2>/dev/null || true
  xcrun simctl shutdown "$ID" || true
  exit $FAILED
  ;;
*) echo "사용: $0 ipa | app | build-tests | test"; exit 2 ;;
esac
