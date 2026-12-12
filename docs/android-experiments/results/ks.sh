#!/bin/bash
# Keystore option B checks on one device. Usage: ks.sh <serial>
A="$HOME/Library/Android/sdk/platform-tools/adb -s $1"
lab3() { $A shell am start -n io.hermesh.lab3/.MainActivity "$@" >/dev/null 2>&1; }
show() { $A logcat -d -s lab3:I | grep ' KS \| ERR ' | sed -E 's/.* T=[0-9]+ //; s/b64=[^ ]+/b64=…/; s/spki=[^ ]+/spki=…/' | grep -v 'KS sig' ; $A logcat -c; }
$A shell locksettings set-pin 1234 >/dev/null; $A shell input keyevent 224; $A shell input keyevent 82; sleep 1; $A shell input text 1234; $A shell input keyevent 66; sleep 1; $A logcat -c
echo "== create"; lab3 --es cmd ks_create --ei auth_secs 5; sleep 3; show
sleep 7; echo "== sign with no verification"; lab3 --es cmd ks_sign --ei n 1 --es tag noauth; sleep 2; show
echo "== one verification, 20 signatures, hold until refused"; lab3 --es cmd ks_auth --es tag hold --ei n 20 --ez hold true; sleep 2.5; $A shell input text 1234; $A shell input keyevent 66; sleep 12; show
echo "== locked"; $A shell input keyevent 26; sleep 2; lab3 --es cmd ks_sign --ei n 1 --es tag locked; sleep 2; show
echo "== just unlocked, no prompt"; $A shell input keyevent 224; sleep 1; $A shell input keyevent 82; sleep 1; $A shell input text 1234; $A shell input keyevent 66; sleep 1.5; lab3 --es cmd ks_sign --ei n 2 --es tag afterunlock; sleep 2; show
echo "== per-use key"; lab3 --es cmd ks_peruse; sleep 2.5; $A shell input text 1234; $A shell input keyevent 66; sleep 3; show
echo "== screen lock removed"; $A shell locksettings clear --old 1234 >/dev/null; sleep 2; lab3 --es cmd ks_sign --ei n 1 --es tag nolock; sleep 2; show
$A shell locksettings set-pin 1234 >/dev/null
