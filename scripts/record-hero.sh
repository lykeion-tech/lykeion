#!/bin/sh
# Records the landing page's hero video from the real dashboard and encodes it
# for apps/web. The demo lab and the dashboard start and stop with the run.
set -eu
cd "$(dirname "$0")/.."
out=apps/web/public/demo-videos
rm -rf test-results/demo
npx playwright test --config playwright.demo.config.ts
take=test-results/demo/raw/take.json
raw=$(node -p "require('./$take').video")
start=$(node -p "require('./$take').start")
mkdir -p "$out"
# Start on the loaded board; no audio track.
ffmpeg -v error -y -ss "$start" -i "$raw" -an -c:v libvpx-vp9 -b:v 0 -crf 40 -row-mt 1 -deadline good -pix_fmt yuv420p "$out/hero-study.webm"
ffmpeg -v error -y -ss "$start" -i "$raw" -an -c:v libx264 -preset slow -crf 26 -pix_fmt yuv420p -movflags +faststart "$out/hero-study.mp4"
ffmpeg -v error -y -ss "$start" -i "$raw" -frames:v 1 test-results/demo/poster.png
cwebp -quiet -q 82 test-results/demo/poster.png -o "$out/hero-study.webp"
size=$(wc -c < "$out/hero-study.webm")
echo "hero-study.webm: $size bytes, $(ffprobe -v error -show_entries format=duration -of csv=p=0 "$out/hero-study.webm") s"
if [ "$size" -gt 3145728 ]; then
  echo "hero-study.webm is over 3 MB" >&2
  exit 1
fi
