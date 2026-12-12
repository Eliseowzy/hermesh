#!/usr/bin/env bash
# Fetch AndroidMath, the Kotlin port of iosMath (SwiftMath, which iOS uses, is the Swift one), at a pinned commit,
# and patch it where it parts from iosMath:
#   apps/android/scripts/fetch-androidmath.sh   →   apps/android/build/androidmath/{java,cpp,fonts}
# The app compiles java/ and builds cpp/ (FreeType and its JNI); fonts/ has Latin Modern Math, the face iOS sets
# math in. It does nothing when the folder is there and newer than this script.
#
# The patch: iosMath and SwiftMath raise a script by its base's box only when the base is not a plain run of glyphs
# (MTCTLineDisplay); AndroidMath always does, which sets a^2 and \mathbb{R}^n higher than iOS (docs/android-plan.md
# §15.2b).
set -euo pipefail
cd "$(dirname "$0")/.."
OUT=build/androidmath
COMMIT=170d8e373f3a345727ef1ada2ec34907de1fa1c8
SHA256=eeaa8f7763e45134a0aed2f62190d392f667d04a65c0adc9593bdca197a98df5
if [[ -f "$OUT/.done" && ! scripts/fetch-androidmath.sh -nt "$OUT/.done" ]]; then
  echo "› AndroidMath is up to date"
  exit 0
fi
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
curl -fsSL -o "$TMP/am.tar.gz" "https://github.com/gregcockroft/AndroidMath/archive/$COMMIT.tar.gz"
echo "$SHA256  $TMP/am.tar.gz" | shasum -a 256 -c - >/dev/null
tar xzf "$TMP/am.tar.gz" -C "$TMP"
SRC="$TMP/AndroidMath-$COMMIT/mathdisplaylib/src/main"
rm -rf "$OUT"
mkdir -p "$OUT/fonts/fonts"
cp -R "$SRC/java" "$OUT/java"
cp -R "$SRC/cpp" "$OUT/cpp"
cp "$SRC/assets/fonts/latinmodern-math.otf" "$SRC/assets/fonts/GUST-FONT-LICENSE.txt" "$SRC/assets/fonts/README-Latin-Modern-Math.txt" "$OUT/fonts/fonts/"
cp "$TMP/AndroidMath-$COMMIT/LICENSE" "$OUT/LICENSE"
T="$OUT/java/com/agog/mathdisplay/render/MTTypesetter.kt"
sed -i.orig \
  -e 's/^\( *\)var superScriptShiftUp = display.ascent - scriptFontMetrics.superscriptBaselineDropMax$/\1var superScriptShiftUp = if (display is MTCTLineDisplay) 0f else display.ascent - scriptFontMetrics.superscriptBaselineDropMax/' \
  -e 's/^\( *\)var subscriptShiftDown = display.descent + scriptFontMetrics.subscriptBaselineDropMin$/\1var subscriptShiftDown = if (display is MTCTLineDisplay) 0f else display.descent + scriptFontMetrics.subscriptBaselineDropMin/' \
  "$T"
rm "$T.orig"
[[ "$(grep -c 'if (display is MTCTLineDisplay) 0f else' "$T")" == 2 ]] || { echo "AndroidMath's makeScripts changed: the patch no longer applies" >&2; exit 1; }
touch "$OUT/.done"
echo "› fetched AndroidMath $COMMIT"
