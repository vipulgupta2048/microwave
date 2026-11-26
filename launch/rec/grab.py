#!/usr/bin/env python3
"""Load-proof camera: polls the tmux pane (ANSI + cursor) and logs every change with epoch ms.
Usage: grab.py <outdir>   (stops when <outdir>/STOP exists). Writes <outdir>/screens.jsonl."""
import json, os, subprocess, sys, time
OUT = sys.argv[1]; HERE = os.path.dirname(os.path.abspath(__file__)); TX = [os.path.join(HERE, 'tx')]
f = open(f'{OUT}/screens.jsonl', 'w'); last = None
while not os.path.exists(f'{OUT}/STOP'):
    t = time.time()
    a = subprocess.run(TX + ['capture-pane', '-e', '-p', '-N', '-t', 'demo'], capture_output=True, text=True).stdout
    c = subprocess.run(TX + ['display', '-p', '-t', 'demo', '#{cursor_x} #{cursor_y} #{cursor_flag} #{alternate_on}'], capture_output=True, text=True).stdout.split()
    key = (a, tuple(c))
    if key != last:
        f.write(json.dumps({'ms': round(t * 1000), 'cur': c, 'ansi': a}) + '\n'); f.flush(); last = key
    time.sleep(max(0, 1 / 30 - (time.time() - t)))
