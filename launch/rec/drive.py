#!/usr/bin/env python3
"""Drives one microwave take inside tmux (this harness's socket via ./tx, session `demo`).
Types like a person, waits on the real screen, logs events with epoch ms to <out>/events.jsonl.
Usage: drive.py <outdir> <take>"""
import json, os, random, re, subprocess, sys, time

OUT, TAKE = sys.argv[1], sys.argv[2]
HERE = os.path.dirname(os.path.abspath(__file__))
TX = [os.path.join(HERE, 'tx')]
rng = random.Random(7)
log = open(f'{OUT}/events.jsonl', 'w')
PROMPT = r'^❯\Z'


def ev(kind, **kw):
    log.write(json.dumps({'ms': round(time.time() * 1000), 'kind': kind, **kw}) + '\n'); log.flush()


def screen():
    return subprocess.run(TX + ['capture-pane', '-p', '-t', 'demo'], capture_output=True, text=True).stdout


def type_text(text, cps=16):
    ev('type', text=text)
    for ch in text:
        # tmux reads a lone ';' as its own command separator, even with -l.
        subprocess.run(TX + ['send-keys', '-t', 'demo', '-l', '\\;' if ch == ';' else ch], check=True)
        time.sleep(max(0.025, rng.gauss(1 / cps, 0.015)))


def enter():
    ev('enter'); subprocess.run(TX + ['send-keys', '-t', 'demo', 'Enter'], check=True)


def wait(pattern, timeout=240):
    rx = re.compile(pattern, re.M)
    t0 = time.time()
    while time.time() - t0 < timeout:
        if rx.search(screen().rstrip()):
            ev('seen', pattern=pattern); return
        time.sleep(0.1)
    ev('timeout', pattern=pattern); raise SystemExit(f'timeout waiting for {pattern!r}')


def run(cmd, until=PROMPT, timeout=240, pause=0.6):
    type_text(cmd); time.sleep(0.25); enter(); time.sleep(0.3); wait(until, timeout); time.sleep(pause)


TAKES = {
    'warm': [('microwave up', PROMPT)],
    'cold': [('microwave up --cold', PROMPT)],
    'shells': [
        ("microwave exec --shell cmd -- 'echo hi Zoë 测试 from cmd & ver'", PROMPT),
        ("microwave exec --shell powershell -- '\"hi Zoë 测试 from PowerShell \" + $PSVersionTable.PSVersion'", PROMPT),
        ("microwave exec --shell pwsh -- '\"hi Zoë 测试 from pwsh \" + $PSVersionTable.PSVersion'", PROMPT),
        ("microwave exec --shell gitbash -- 'echo hi Zoë 测试 from $(uname -s)'", PROMPT),
        ("microwave exec --shell wsl -- 'echo hi Zoë 测试 from $(. /etc/os-release; echo $PRETTY_NAME)'", PROMPT),
    ],
    'term': [
        ("microwave term open --host wt --shell pwsh -- 'Write-Host hello from your agent -ForegroundColor Cyan'", PROMPT),
        ("microwave term type 'Set-Clipboard \"made on Windows, read on the Mac\"'", PROMPT),
        ("microwave term key enter", PROMPT),
        ("microwave term clipboard", PROMPT),
    ],
    'status': [('microwave status', PROMPT)],
    'down': [('microwave down', PROMPT), ('pgrep -x qemu-system-aarch64 || echo "no QEMU left"', PROMPT)],
}

if __name__ == '__main__':
    wait(PROMPT, 10)
    time.sleep(0.8)
    for cmd, until in TAKES[TAKE]:
        run(cmd, until)
    time.sleep(1.2)
    ev('done')
