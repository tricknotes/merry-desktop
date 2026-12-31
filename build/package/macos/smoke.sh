#!/bin/sh
# Copies the app from the disk image in dist/, starts it, waits until its
# window works and takes a screenshot. For CI.
set -eu
mkdir -p smoke
hdiutil attach -quiet -nobrowse -mountpoint /tmp/merry-image dist/*.dmg
cp -R "/tmp/merry-image/Merry Desktop.app" /Applications/
hdiutil detach -quiet /tmp/merry-image
app="/Applications/Merry Desktop.app"
"$app/Contents/MacOS/merry" version
# The language of the system settings, as for an app without a locale (F-47).
language() { env -u LANG -u LC_ALL -u LC_MESSAGES -u LANGUAGE "$app/Contents/MacOS/merry" lang; }
defaults write -g AppleLanguages -array ja-JP en-US
language | grep '日本語'
defaults write -g AppleLanguages -array en-US ja-JP
language | grep 'English'
open "$app"
log="$HOME/Library/Caches/merry-desktop/logs/app.log"
i=0
while [ $i -lt 60 ] && ! grep -q 'window ready' "$log" 2>/dev/null; do
  sleep 1
  i=$((i + 1))
done
sleep 5
screencapture -x smoke/macos.png || echo "no screenshot"
cp "$log" smoke/app.log
cat "$log"
grep -q 'window ready' "$log"
pgrep -f "Merry Desktop.app/Contents/MacOS/merry-desktop"
osascript -e 'quit app "Merry Desktop"' || true
