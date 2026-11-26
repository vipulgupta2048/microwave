#!/usr/bin/env python3
"""Renders screens.jsonl (grab.py) to a 2560x1440 30 fps rec.mp4 in the house terminal look: 170x46 cells,
JetBrainsMonoNL Nerd Font, Shades Of Purple (the same palette and geometry as the VHS harness).
Usage: render.py <outdir>  -> rec.mp4 + rec.t0.json (epoch ms of source t=0)."""
import json, os, re, subprocess, sys
from PIL import Image, ImageDraw, ImageFont
OUT = sys.argv[1]
W, H = int(os.environ.get('REC_W', 2560)), int(os.environ.get('REC_H', 1440))
COLS, ROWS, FPS = int(os.environ.get('REC_COLS', 170)), int(os.environ.get('REC_ROWS', 46)), 30
CW, CH = W / COLS, H / ROWS
FD = os.path.expanduser('~/Library/Fonts/JetBrainsMonoNLNerdFontMono-')
FONTS = {(b, i): ImageFont.truetype(FD + {(0, 0): 'Regular', (1, 0): 'Bold', (0, 1): 'Italic', (1, 1): 'BoldItalic'}[(b, i)] + '.ttf', int(os.environ.get('REC_PT', 25))) for b in (0, 1) for i in (0, 1)}
FALLBACK = [ImageFont.truetype(p, int(os.environ.get('REC_PT', 25))) for p in ('/System/Library/Fonts/Menlo.ttc', '/System/Library/Fonts/Apple Symbols.ttf',
            '/System/Library/Fonts/Supplemental/Arial Unicode.ttf') if os.path.exists(p)]
def _ink(font, ch):
    im = Image.new('L', (40, 40)); ImageDraw.Draw(im).text((5, 5), ch, font=font, fill=255); return im.tobytes()
_TOFU, _HAS = {}, {}
def pick(font, ch):
    """The Nerd Font if it has the glyph, else the first fallback that does (✻ ✔ ✘ ⟳ CJK)."""
    if ord(ch) < 128: return font
    if ch not in _HAS:
        t = _TOFU.setdefault('t', _ink(FONTS[(0, 0)], '\U000F0000'))
        _HAS[ch] = _ink(FONTS[(0, 0)], ch) != t
        _HAS[(ch, 'fb')] = next((f for f in FALLBACK if _ink(f, ch) != _ink(f, '\U000F0000')), None)
    return font if _HAS[ch] else (_HAS[(ch, 'fb')] or font)
BG, FG = (0x1E, 0x1E, 0x3F), (255, 255, 255)
ANSI16 = ['#000000', '#EC3A37', '#3AD900', '#FAD000', '#7857FE', '#FF2C70', '#80FCFF', '#FFFFFF',
          '#5C5C61', '#EC3A37', '#3AD900', '#FAD000', '#6943FF', '#FB94FF', '#80FCFF', '#FFFFFF']
ANSI16 = [tuple(int(h[i:i + 2], 16) for i in (1, 3, 5)) for h in ANSI16]
def c256(n):
    if n < 16: return ANSI16[n]
    if n < 232:
        n -= 16; v = [0, 95, 135, 175, 215, 255]; return (v[n // 36], v[n // 6 % 6], v[n % 6])
    g = 8 + (n - 232) * 10; return (g, g, g)
SGR = re.compile(r'\x1b\[([0-9;:]*)m')
def parse(ansi):
    grid = []
    for line in ansi.split('\n')[:ROWS]:
        st = dict(fg=None, bg=None, b=0, i=0, dim=0, u=0, rev=0); row = []; pos = 0
        for m in list(SGR.finditer(line)) + [None]:
            end = m.start() if m else len(line)
            for ch in line[pos:end]:
                if ch >= ' ': row.append((' ' if ch == '\u2007' else ch, dict(st)))
            if not m: break
            pos = m.end(); p = [int(x) if x else 0 for x in re.split('[;:]', m.group(1) or '0')]; k = 0
            while k < len(p):
                v = p[k]
                if v == 0: st.update(fg=None, bg=None, b=0, i=0, dim=0, u=0, rev=0)
                elif v == 1: st['b'] = 1
                elif v == 2: st['dim'] = 1
                elif v == 3: st['i'] = 1
                elif v == 4: st['u'] = 1
                elif v == 7: st['rev'] = 1
                elif v == 22: st['b'] = st['dim'] = 0
                elif v == 23: st['i'] = 0
                elif v == 24: st['u'] = 0
                elif v == 27: st['rev'] = 0
                elif v in (38, 48):
                    key = 'fg' if v == 38 else 'bg'
                    if k + 1 < len(p) and p[k + 1] == 2: st[key] = tuple(p[k + 2:k + 5]); k += 4
                    elif k + 1 < len(p) and p[k + 1] == 5: st[key] = c256(p[k + 2]); k += 2
                elif v == 39: st['fg'] = None
                elif v == 49: st['bg'] = None
                elif 30 <= v <= 37: st['fg'] = ANSI16[v - 30]
                elif 90 <= v <= 97: st['fg'] = ANSI16[v - 90 + 8]
                elif 40 <= v <= 47: st['bg'] = ANSI16[v - 40]
                elif 100 <= v <= 107: st['bg'] = ANSI16[v - 100 + 8]
                k += 1
        grid.append(row)
    return grid
BLOCKS = {'█': (0, 1), '▀': (0, .5), '▄': (.5, 1)}
SQUARES = {'◼': .55, '■': .6, '▪': .4}  # not in the Nerd Font: drawn as squares
def draw(grid, cur):
    img = Image.new('RGB', (W, H), BG); d = ImageDraw.Draw(img)
    for r, row in enumerate(grid):
        y0, y1 = round(r * CH), round((r + 1) * CH)
        for c, (ch, st) in enumerate(row[:COLS]):
            x0, x1 = round(c * CW), round((c + 1) * CW)
            fg, bg = st['fg'] or FG, st['bg']
            if st['rev']: fg, bg = (bg or BG), (st['fg'] or FG)
            if st['dim']: fg = tuple(round(a * .5 + b * .5) for a, b in zip(fg, BG))
            if bg: d.rectangle([x0, y0, x1, y1], fill=bg)
            if ch in BLOCKS:
                a, b = BLOCKS[ch]; d.rectangle([x0, round(r * CH + a * CH), x1, round(r * CH + b * CH)], fill=fg); continue
            if ch in SQUARES:
                k = SQUARES[ch] * CW; cx, cy = (x0 + x1) / 2, (y0 + y1) / 2
                d.rectangle([cx - k / 2, cy - k / 2, cx + k / 2, cy + k / 2], fill=fg); continue
            if ch == '─':
                yc = round((y0 + y1) / 2); d.rectangle([x0, yc - 1, x1 - 1, yc], fill=fg); continue
            if ch == '│':
                xc = round((x0 + x1) / 2); d.rectangle([xc - 1, y0, xc, y1 - 1], fill=fg); continue
            if ch != ' ':
                d.text(((x0 + x1) / 2, (y0 + y1) / 2), ch, font=pick(FONTS[(st['b'], st['i'])], ch), fill=fg, anchor='mm')
            if st['u']: d.rectangle([x0, y1 - 4, x1 - 1, y1 - 3], fill=fg)
    if cur and cur[2] == '1':
        cx, cy = int(cur[0]), int(cur[1])
        x0, y0 = round(cx * CW), round(cy * CH)
        d.rectangle([x0, y0, round((cx + 1) * CW) - 1, round((cy + 1) * CH) - 1], fill=(0xFA, 0xD0, 0x00))
        if cy < len(grid) and cx < len(grid[cy]) and grid[cy][cx][0] != ' ':
            d.text((x0 + CW / 2, y0 + CH / 2), grid[cy][cx][0], font=FONTS[(0, 0)], fill=BG, anchor='mm')
    return img
recs = [json.loads(l) for l in open(f'{OUT}/screens.jsonl')]
t0 = recs[0]['ms']; json.dump({'t0_ms': t0}, open(f'{OUT}/rec.t0.json', 'w'))
end_ms = recs[-1]['ms'] + 1000
nfr = int((end_ms - t0) / 1000 * FPS)
ff = subprocess.Popen(['ffmpeg', '-loglevel', 'error', '-y', '-f', 'rawvideo', '-pix_fmt', 'rgb24', '-s', f'{W}x{H}', '-r', str(FPS), '-i', '-',
                       '-c:v', 'libx264', '-preset', 'medium', '-crf', '16', '-pix_fmt', 'yuv420p', f'{OUT}/rec.mp4'], stdin=subprocess.PIPE)
j, cache = 0, None
for n in range(nfr):
    t = t0 + n * 1000 / FPS
    while j + 1 < len(recs) and recs[j + 1]['ms'] <= t: j += 1
    if cache is None or cache[0] != j:
        cache = (j, draw(parse(recs[j]['ansi']), recs[j]['cur']).tobytes())
    ff.stdin.write(cache[1])
ff.stdin.close(); ff.wait(); print('frames', nfr, 'screens', len(recs))
