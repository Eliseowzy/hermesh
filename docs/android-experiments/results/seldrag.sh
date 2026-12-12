#!/bin/bash
# R7: press, hold, drag down across messages, then Copy. Usage: seldrag.sh [serial] [suffix]
A=~/Library/Android/sdk/platform-tools/adb; [ -n "$1" ] && A="$A -s $1"
X=/private/tmp/claude-501/s/185724419311/scratchpad/exp; O=$X/out/sel$2; mkdir -p $O
for m in compose composeitem textview; do
  $A shell am force-stop io.hermesh.uilab; $A logcat -c; $A shell am start -n io.hermesh.uilab/.MainActivity --es mode sel_$m >/dev/null; sleep 3
  $A shell input motionevent DOWN 300 700; sleep 1; for y in 800 950 1100 1300 1500 1700; do $A shell input motionevent MOVE 500 $y; sleep 0.15; done; $A shell input motionevent UP 500 1700; sleep 1.2
  $A exec-out screencap -p > $O/$m-5-pressdrag.png; sips -Z 800 $O/$m-5-pressdrag.png >/dev/null 2>&1
  $A shell uiautomator dump --windows /sdcard/ui.xml >/dev/null 2>&1
  b=$($A shell cat /sdcard/ui.xml | perl -pe 's/>/>\n/g' | grep 'text="Copy"' | head -1 | sed -E 's/.*bounds="\[([0-9]+),([0-9]+)\]\[([0-9]+),([0-9]+)\]".*/\1 \2 \3 \4/'); set -- $b
  [ -n "$1" ] && $A shell input tap $(( ($1+$3)/2 )) $(( ($2+$4)/2 )); sleep 0.7; $A shell am broadcast -a io.hermesh.uilab.COPY >/dev/null; sleep 0.7
  echo "== $m press-and-drag about 1000 px down, then Copy (menu had Copy: $([ -n "$1" ] && echo yes || echo no)): $($A logcat -d -s uilab:I | grep 'SELECTION clipboard' | sed -E 's/^.*uilab  *: //' | tr '\n' ' ' | cut -c1-500)"
done
