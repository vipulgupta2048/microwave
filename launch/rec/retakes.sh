#!/bin/bash
# Re-records cold, shells, status and down after the label and tmux fixes.
set -uo pipefail
S="$(cd "$(dirname "$0")" && pwd -P)"; M="$S/../../bin/microwave"
take() { echo "== $1 $(date +%T)"; rm -rf "$S/takes/$1"; "$S/run-take.sh" "$S/takes/$1" "$1" > "$S/takes/$1.log" 2>&1; tail -1 "$S/takes/$1.log"; }
"$M" -q down
take cold; "$M" -q down
"$M" -q up
take shells
# status: two agents hold exec leases for a minute, a third opens a desktop window, then film.
"$M" -q exec --shell gitbash -- 'sleep 60' & "$M" -q exec --shell wsl -- 'sleep 60' &
sleep 4; "$M" -q term type 'echo agent 3 is typing in a real window, slowly' &
sleep 1; take status; wait
take down
"$M" -q down; pgrep -fl "qemu.*microwave" && echo "LEFTOVER" || echo "clean"
