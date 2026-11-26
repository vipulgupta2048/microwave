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
	"env -i HOME=$HOME MICROWAVE_HOME=${MICROWAVE_HOME:-$HOME/.cache/microwave} TERM=tmux-256color COLORTERM=truecolor LANG=en_US.UTF-8 BASH_SILENCE_DEPRECATION_WARNING=1 PATH=$BIN:/opt/homebrew/bin:/usr/bin:/bin PS1='❯ ' bash --noprofile --norc"
"$S/tx" set -g window-size manual; "$S/tx" resize-window -t demo -x "$REC_COLS" -y "$REC_ROWS"
sleep 0.5; "$S/tx" send-keys -t demo "clear" Enter; sleep 0.5
python3 "$S/grab.py" "$OUT" & G=$!
python3 "$S/drive.py" "$OUT" "$2" > "$OUT/drive.log" 2>&1 || echo "WARN: drive.py failed (see drive.log)" >&2
touch "$OUT/STOP"; wait $G || true
"$S/tx" kill-server 2>/dev/null || true
python3 "$S/render.py" "$OUT"
echo "done: $OUT"
