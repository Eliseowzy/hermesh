#!/bin/bash
# N3: switch the emulator's network again and again while the app keeps its three relay connections.
ADB=$HOME/Library/Android/sdk/platform-tools/adb
OUT=$1; N=${2:-20}; M=${3:-10}
nap() { perl -e "select(undef,undef,undef,$1)"; }
$ADB install -r "$(dirname "$0")/app/build/outputs/apk/debug/app-debug.apk" > /dev/null
$ADB shell svc wifi enable; $ADB shell cmd connectivity airplane-mode disable; nap 10
$ADB logcat -c
$ADB shell am force-stop io.hermesh.netlab
$ADB logcat -s NETLAB:I -v epoch > "$OUT" &
LOG=$!
$ADB shell am start -n io.hermesh.netlab/.MainActivity --es run relay ${EXTRAS:---es url http://10.0.2.2:18080} > /dev/null
nap 6
for i in $(seq 1 $N); do
  $ADB shell "log -t NETLAB 'DRV wifi_off $i'; svc wifi disable"; nap 12
  $ADB shell "log -t NETLAB 'DRV wifi_on $i'; svc wifi enable"; nap 25
done
for i in $(seq 1 $M); do
  $ADB shell "log -t NETLAB 'DRV airplane_on $i'; cmd connectivity airplane-mode enable"; nap 22
  $ADB shell "log -t NETLAB 'DRV airplane_off $i'; cmd connectivity airplane-mode disable"; nap 25
done
$ADB shell "log -t NETLAB 'DRV end'"; nap 1
kill $LOG
