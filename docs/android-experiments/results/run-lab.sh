#!/bin/bash
# Drives the 2026-12-08 emulator experiments. Usage: run-lab.sh <step> [serial]
A=~/Library/Android/sdk/platform-tools/adb
[ -n "$2" ] && A="$A -s $2"
X=/private/tmp/claude-501/s/185724419311/scratchpad/exp
OUT=$X/out; mkdir -p $OUT
wait_log() { # tag pattern timeout_s
  for i in $(seq 1 $(( $3 * 5 ))); do $A logcat -d -s $1:I | grep -q "$2" && return 0; perl -e 'select(undef,undef,undef,0.2)'; done; echo "TIMEOUT waiting for $2"; return 1; }
lab3() { $A shell am start -n io.hermesh.lab3/.MainActivity "$@" >/dev/null; }
case $1 in
install)
  for apk in lab3/app/build/outputs/apk/debug/app-debug.apk uilab/app/build/outputs/apk/release/app-release.apk vpnlab/app/build/outputs/apk/debug/app-debug.apk netlab/app/build/outputs/apk/debug/app-debug.apk corelab/app/build/outputs/apk/debug/app-debug.apk; do $A install -r $X/$apk 2>&1 | tail -1; done;;
ffi)
  $A logcat -c; lab3 --es cmd ffi --es hows "thread,callback,any,poll5,poll16" --es cases "'${CASES:-1,100;20,30;20,200}'" --ei secs 8
  wait_log lab3 "DID ffi" 200; $A logcat -d -s lab3:I | grep ' FFI ' | sed 's/.*FFI /FFI /' | tee $OUT/ffi-$3.log;;
md)
  $A logcat -c; lab3 --es cmd md; wait_log lab3 "DID md" 240; $A logcat -d -s lab3:I | grep ' MD ' | sed 's/.* MD /MD /' | tee $OUT/md-$3.log;;
diagram)
  $A logcat -c; lab3 --es cmd diagram; wait_log lab3 "DID diagram" 120; $A logcat -d -s lab3:I | grep 'DIAGRAM' | sed 's/.*DIAGRAM /DIAGRAM /' | tee $OUT/diagram-$3.log
  mkdir -p $OUT/diagram-$3; for f in $($A shell ls /sdcard/Android/data/io.hermesh.lab3/files/ | tr -d '\r'); do $A pull /sdcard/Android/data/io.hermesh.lab3/files/$f $OUT/diagram-$3/ >/dev/null; done; ls -la $OUT/diagram-$3 | head -30
  $A shell dumpsys meminfo io.hermesh.lab3 | grep -i 'TOTAL PSS' ; $A shell "dumpsys meminfo | grep -i sandboxed" | head -3;;
video)
  $A shell "run-as io.hermesh.lab3 mkdir -p files"
  $A shell "run-as io.hermesh.lab3 sh -c 'cat > files/screen.h264'" < $X/corelab/logs/screen.h264
  $A shell "run-as io.hermesh.lab3 sh -c 'cat > files/screen-frames.txt'" < $X/corelab/logs/screen-frames.txt
  $A logcat -c; lab3 --es cmd video; wait_log lab3 "DID video" 120; $A logcat -d -s lab3:I | grep 'VIDEO' | sed 's/.*VIDEO /VIDEO /' | tee $OUT/video-$3.log;;
ui)
  shift; serial=$1; shift
  for mode in "$@"; do
    $A shell am force-stop io.hermesh.uilab; $A logcat -c
    $A shell am start -n io.hermesh.uilab/.MainActivity --es mode $mode >/dev/null
    wait_log uilab " DID" 90; $A logcat -d -s uilab:I | grep 'RESULT' | sed 's/.*RESULT /RESULT /'
  done;;
esac
