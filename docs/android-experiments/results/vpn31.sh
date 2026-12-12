#!/bin/bash
A="$HOME/Library/Android/sdk/platform-tools/adb -s emulator-5556"
run() { $A shell am force-stop io.hermesh.netlab; $A logcat -c; $A shell am start -n io.hermesh.netlab/.MainActivity --es run vpn >/dev/null; sleep 13; $A logcat -d -s NETLAB:I vpnlab:I | sed -E 's/^.*(NETLAB|vpnlab)  *: //' | grep -v 'device api\|beginning of' | cut -c1-900; }
$A shell appops set io.hermesh.vpnlab ACTIVATE_VPN allow
for mode in full bypass off; do echo "===== VPN mode=$mode"; $A shell am start -n io.hermesh.vpnlab/.MainActivity --es mode $mode >/dev/null; sleep 4; run; done
