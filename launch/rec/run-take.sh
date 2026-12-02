#!/bin/bash
# One load-proof microwave take: the CLI runs in tmux (own socket), drive.py types, grab.py logs every screen
# change, render.py redraws it frame-exact in the house look. Usage: ./run-take.sh <outdir> <take>
# Env: MICROWAVE_HOME (cache), REC_COLS/REC_ROWS (default 96x22), REC_W/REC_H (1920x1080), REC_PT (32).
set -euo pipefail
S="$(cd "$(dirname "$0")" && pwd -P)"
OUT="$(mkdir -p "$1" && cd "$1" && pwd -P)"; rm -f "$OUT/STOP"
export REC_COLS="${REC_COLS:-96}" REC_ROWS="${REC_ROWS:-22}" REC_W="${REC_W:-1920}" REC_H="${REC_H:-1080}" REC_PT="${REC_PT:-34}"
. "$S/lv-env.sh"
BIN="$(cd "$S/../../bin" && pwd -P)"
"$S/tx" kill-server 2>/dev/null || true
"$S/tx" new-session -d -s demo -x "$REC_COLS" -y "$REC_ROWS" -c /tmp \
	"env -i HOME=$HOME MICROWAVE_HOME=${MICROWAVE_HOME:-$HOME/.cache/microwave} TERM=tmux-256color COLORTERM=truecolor LANG=en_US.UTF-8 BASH_SILENCE_DEPRECATION_WARNING=1 PATH=$BIN:/opt/homebrew/bin:/usr/bin:/bin PS1='❯ ' bash --noprofile --norc +m"
"$S/tx" set -g window-size manual; "$S/tx" resize-window -t demo -x "$REC_COLS" -y "$REC_ROWS"
sleep 0.5; "$S/tx" send-keys -t demo "clear" Enter; sleep 0.5
python3 "$S/grab.py" "$OUT" & G=$!
# The term take also films the real Windows desktop: QMP screendumps through the CLI, ~2/s, timestamped.
C=""
if [ "$2" = term ]; then
	mkdir -p "$OUT/desktop"
	( i=0; while [ ! -f "$OUT/STOP" ]; do f=$(printf '%05d.png' $i); ms=$(python3 -c 'import time;print(round(time.time()*1000))')
	  "$BIN/microwave" -q screenshot -o "$OUT/desktop/$f" >/dev/null 2>&1 && echo "{\"file\":\"$f\",\"ms\":$ms}" >> "$OUT/desktop/frames.jsonl"
	  i=$((i+1)); sleep 0.4; done ) & C=$!
fi
python3 "$S/drive.py" "$OUT" "$2" > "$OUT/drive.log" 2>&1 || echo "WARN: drive.py failed (see drive.log)" >&2
touch "$OUT/STOP"; wait $G || true; [ -n "$C" ] && wait $C || true
"$S/tx" kill-server 2>/dev/null || true
python3 "$S/render.py" "$OUT"
echo "done: $OUT"
