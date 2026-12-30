#!/bin/bash
# 맥에서 아이폰 앱을 만들고 시험한다. 사용: ios/ci.sh ipa | build-tests
set -euo pipefail
cd "$(dirname "$0")"
OUT="$PWD/build/out"; DD="$PWD/build/dd"; mkdir -p "$OUT/shots" "$OUT/logs"

build() { # 이름, 나머지는 xcodebuild 에 넘길 것
  local name=$1; shift
  if ! xcodebuild -project MoveBox.xcodeproj -scheme MoveBox -derivedDataPath "$DD" "$@" > "$OUT/logs/$name.log" 2>&1; then
    echo "::group::$name 실패"; grep -E "error:|\*\* .* \*\*|XCTAssert|failed:|Fatal|fatal" "$OUT/logs/$name.log" | sed "s#$PWD/##g" | sort -u | head -90; echo "::endgroup::"
    return 1
  fi
  grep -E "warning:" "$OUT/logs/$name.log" | grep "/ios/" | sed "s#$PWD/##g" | sort -u | head -40 || true
}

case "${1:-}" in
ipa)
  build device -configuration Release -sdk iphoneos -destination "generic/platform=iOS" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="" build
  APP="$DD/Build/Products/Release-iphoneos/MoveBox.app"
  rm -rf "$OUT/Payload" "$OUT/MoveBox.ipa"; mkdir "$OUT/Payload"; cp -R "$APP" "$OUT/Payload/"
  (cd "$OUT" && zip -qry MoveBox.ipa Payload && rm -rf Payload)
  /usr/libexec/PlistBuddy -c "Print CFBundleIdentifier" -c "Print CFBundleShortVersionString" -c "Print MinimumOSVersion" -c "Print BGTaskSchedulerPermittedIdentifiers" "$APP/Info.plist"
  lipo -archs "$APP/MoveBox"; ls -lh "$OUT/MoveBox.ipa"; shasum -a 256 "$OUT/MoveBox.ipa"
  ;;
build-tests)
  build build-tests -configuration Debug -sdk iphonesimulator -destination "generic/platform=iOS Simulator" build-for-testing
  ;;
*) echo "사용: $0 ipa | build-tests"; exit 2 ;;
esac
