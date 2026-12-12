#!/bin/bash
# N5: send the app to the background, freeze it for a while, bring it back, and see how
# long each relay connection takes to answer again. Arguments: log file, then freeze lengths in seconds.
ADB=$HOME/Library/Android/sdk/platform-tools/adb
OUT=$1; shift
nap() { perl -e "select(undef,undef,undef,$1)"; }
$ADB install -r "$(dirname "$0")/app/build/outputs/apk/debug/app-debug.apk" > /dev/null
$ADB shell svc wifi enable; $ADB shell cmd connectivity airplane-mode disable; nap 10
$ADB logcat -c
$ADB shell am force-stop io.hermesh.netlab
$ADB logcat -s NETLAB:I -v epoch > "$OUT" &
LOG=$!
$ADB shell am start -n io.hermesh.netlab/.MainActivity --es run relay --es freeze http://10.0.2.2:18080 > /dev/null
nap 6
for D in "$@"; do
  $ADB shell input keyevent KEYCODE_HOME; nap 3
  $ADB shell "log -t NETLAB 'DRV freeze $D'; am freeze --sticky io.hermesh.netlab"; nap $D
  $ADB shell "log -t NETLAB 'DRV thaw $D'; am unfreeze --sticky io.hermesh.netlab; am start -n io.hermesh.netlab/.MainActivity" > /dev/null; nap 20
done
$ADB shell "log -t NETLAB 'DRV end'"; nap 1
kill $LOG
