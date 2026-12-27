#!/bin/bash
# Runs in a Terminal window of its own: types commands by itself and runs them. $LAB holds the start and takes the marks.
LAB="$(cd "$(dirname "$0")" && pwd)"; cd /usr/share; clear; printf '\e]0;lab\a\e[3;0;40t\e[8;46;140t'
T0=$(cat "$LAB/t0")
at() { perl -MTime::HiRes=time,sleep -e '$d=$ARGV[0]+$ARGV[1]-time; sleep $d if $d>0' "$T0" "$1"; }
mark() { perl -MTime::HiRes=time -e 'printf "{\"name\":\"%s\",\"at\":%.4f}\n",$ARGV[0],time' "$1" >> "$LAB/marks"; }
type_() { local s="$1" from="$2" i c; for ((i = 0; i < ${#s}; i++)); do c="${s:i:1}"; at "$(echo "$from+$i*0.15" | bc)"; [ "$c" = " " ] && mark space || mark key; printf %s "$c"; done; }
printf '$ ls -l /usr/bin\n'; ls -l /usr/bin | head -24; printf '$ '
at 0; mark open
type_ "ls -l /usr/share" 4
at 8; mark answer; echo; ls -l /usr/share | head -16; printf '$ '
type_ "go test -v strings" 10.5
at 14; mark moving; echo
(cd /; GOFLAGS= go test -count=1 -v strings strconv sort 2>&1) | perl -MTime::HiRes=sleep -ne '$|=1; print; sleep 0.04; last if ++$n>130'
mark "log end"; printf '$ '
at 22; mark page; printf '\e[?1049h\e[H'; man ls 2>/dev/null | col -b | head -45
at 25; mark "page gone"; printf '\e[?1049l'
at 27; mark end; sleep 2
