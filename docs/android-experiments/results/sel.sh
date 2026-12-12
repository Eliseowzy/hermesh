#!/bin/bash
# R7: one selection mode driven by adb. Usage: sel.sh <mode> [serial] [suffix]
A=~/Library/Android/sdk/platform-tools/adb; [ -n "$2" ] && A="$A -s $2"
X=/private/tmp/claude-501/s/185724419311/scratchpad/exp; m=$1; O=$X/out/sel${3}
mkdir -p $O
shot() { $A exec-out screencap -p > $O/$m-$1.png; sips -Z 800 $O/$m-$1.png >/dev/null 2>&1; }
logs() { $A logcat -d -s uilab:I | grep 'SELECT' | sed -E 's/^.*uilab  *: //' | cut -c1-260; $A logcat -c; }
# taps the menu item with this label, in whichever window it is
tap() { $A shell uiautomator dump --windows /sdcard/ui.xml >/dev/null 2>&1 || $A shell uiautomator dump /sdcard/ui.xml >/dev/null 2>&1
  b=$($A shell cat /sdcard/ui.xml | perl -pe 's/>/>\n/g' | grep "text=\"$1\"" | head -1 | sed -E 's/.*bounds="\[([0-9]+),([0-9]+)\]\[([0-9]+),([0-9]+)\]".*/\1 \2 \3 \4/')
  if [ -z "$b" ]; then echo "(menu has no item \"$1\"; items: $($A shell cat /sdcard/ui.xml | perl -pe 's/>/>\n/g' | grep -o 'text="[^"]\{1,12\}"' | sort -u | tr '\n' ' ' | cut -c1-200))"; return 1; fi
  set -- $b; $A shell input tap $(( ($1+$3)/2 )) $(( ($2+$4)/2 )); sleep 0.7; }
clip() { $A shell am broadcast -a io.hermesh.uilab.COPY >/dev/null; sleep 0.7; logs; }
$A shell am force-stop io.hermesh.uilab; $A logcat -c
$A shell am start -n io.hermesh.uilab/.MainActivity --es mode sel_$m >/dev/null; sleep 3
echo "-- long press on a word, then 引用"; $A shell input swipe 300 700 300 700 900; sleep 1.2; shot 1-longpress; tap 引用; logs
echo "-- long press again, then Copy"; $A shell input swipe 300 700 300 700 900; sleep 1.2; tap Copy; clip
echo "-- long press and move down across the next messages"; $A shell input tap 900 300; sleep 0.5
$A shell input swipe 300 700 600 1700 2500; sleep 1.2; shot 2-drag; tap Copy; clip
echo "-- select, scroll three screens away and back"; $A shell input swipe 300 700 300 700 900; sleep 1
for i in 1 2 3; do $A shell input swipe 900 1900 900 500 300; sleep 0.6; done; shot 3-away; for i in 1 2 3; do $A shell input swipe 900 500 900 1900 300; sleep 0.6; done; sleep 1; shot 4-back; clip
