#!/bin/bash
# 시험장에서 쓸 휴대폰 속을 채운다: tests/lab/fill.sh <폴더>
set -e
r="$1"; in="$r/내부 저장공간"; sd="$r/SD 카드"
mkdir -p "$in/DCIM/Camera" "$in/DCIM/Screenshots" "$in/Pictures/KakaoTalk" "$in/Movies" "$in/Download" "$in/Android/data/app" "$sd/DCIM/Camera"
begin=$(date -u -d "2026-11-01 08:00:00" +%s)
for i in $(seq 1 400); do
  t=$((begin + i * 97 * 60 + i))
  f="$in/DCIM/Camera/$(date -u -d "@$t" +%Y%m%d_%H%M%S).jpg"
  head -c $((30000 + i * 700)) /dev/urandom > "$f"
  touch -d "@$t" "$f"
done
head -c 512 /dev/urandom > "$in/DCIM/Camera/boundary_512.jpg"     # 꾸러미 끝이 딱 떨어지는 크기들
head -c 500 /dev/urandom > "$in/DCIM/Camera/boundary_500.jpg"
head -c 1048564 /dev/urandom > "$in/DCIM/Camera/boundary_1M.jpg"
: > "$in/DCIM/Camera/empty.jpg"
head -c 180000000 /dev/urandom > "$in/DCIM/Camera/20261205_120000.mp4"
head -c 50000 /dev/urandom > "$in/DCIM/Screenshots/Screenshot_20261206_101500_KakaoTalk.jpg"
head -c 60000 /dev/urandom > "$in/Pictures/KakaoTalk/1733450000000.jpg"
head -c 70000 /dev/urandom > "$sd/DCIM/Camera/20250101_000000.jpg"
printf 'x' > "$in/Android/data/app/x.txt"
head -c 40000 /dev/urandom > "$in/DCIM/Camera/delete_me.jpg"
du -sh "$r"
