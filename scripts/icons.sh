#!/usr/bin/env sh
# Generates the web icons and logos from assets/brand (requires ImageMagick 7).
# Run from the repository root: ./scripts/icons.sh
set -eu

src=assets/brand
out=web/static/img
mkdir -p "$out"

# Trim the transparent margin first so the artwork fills the icons.
trim() { magick "$1" -trim +repage -background none -gravity center -extent "%[fx:max(w,h)]x%[fx:max(w,h)]" "$2"; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trim "$src/icon-source.png" "$tmp/icon.png"
trim "$src/logo.png" "$tmp/logo.png"
magick "$src/logo-text.png" -trim +repage "$tmp/logo-text.png"

magick "$tmp/icon.png" -resize 32x32 "$out/favicon-32.png"
magick "$tmp/icon.png" -define icon:auto-resize=48,32,16 "$out/favicon.ico"
magick "$tmp/icon.png" -resize 180x180 "$out/apple-touch-icon.png"
magick "$tmp/icon.png" -resize 192x192 "$out/icon-192.png"
magick "$tmp/icon.png" -resize 512x512 "$out/icon-512.png"
magick "$tmp/logo.png" -resize 96x96 -strip "$out/logo-96.png"
magick "$tmp/logo.png" -resize 256x256 -strip "$out/logo-256.png"
magick "$tmp/logo-text.png" -resize 480x -strip "$out/logo-text-480.png"

echo "icons written to $out"
