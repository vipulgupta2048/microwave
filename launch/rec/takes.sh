#!/bin/bash
# Records every take for the launch video, in order, on the real VM. Usage: ./takes.sh
set -uo pipefail
S="$(cd "$(dirname "$0")" && pwd -P)"; M="$S/../../bin/microwave"
take() { echo "== $1 $(date +%T)"; "$S/run-take.sh" "$S/takes/$1" "$1" > "$S/takes/$1.log" 2>&1; tail -1 "$S/takes/$1.log"; }
mkdir -p "$S/takes"
"$M" -q down
take warm;  "$M" -q down
take cold;  "$M" -q down
"$M" -q up
take shells
take term
# status: three agents hold the VM while it is filmed (two long execs, one desktop window).
"$M" -q exec --shell gitbash -- 'sleep 25' & "$M" -q exec --shell wsl -- 'sleep 25' &
"$M" -q term open --host wt --shell cmd -- 'echo agent 3' ; ( sleep 20; "$M" -q term close ) &
sleep 2; take status; wait
take down
"$M" -q down; pgrep -fl "qemu.*microwave" && echo "LEFTOVER" || echo "clean"
