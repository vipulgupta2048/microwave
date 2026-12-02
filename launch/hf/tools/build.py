#!/usr/bin/env python3
"""Generates index.html and compositions/*.html from assets/data.json.

Adapted from the clacketier launch film's generator. Every timed element is written into the
HTML (no runtime fetch, no script-made clips); every time and every number comes from
data.json. Re-run after changing data.json:
    python3 tools/build.py
"""
import json
import os
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
D = json.load(open(os.path.join(ROOT, "assets", "data.json")))
SC = {s["id"]: s for s in D["scenes"]}
TOTAL = D["total"]
W, H = 1920, 1080

BG, INK, DIM, YEL, PINK, BLUE, LINE = "#1E1E40", "#FFFFFF", "#9696C8", "#FAD000", "#FF628C", "#4CC2FF", "#4A4A86"
WIN = ""  # Nerd Font Windows logo glyph
NUM = D["numbers"]
CELL = 30

FONT_CSS = """
@font-face { font-family: 'JBM'; src: url('assets/fonts/JetBrainsMonoNerdFont-Regular.ttf'); font-weight: 400; }
@font-face { font-family: 'JBM'; src: url('assets/fonts/JetBrainsMonoNerdFont-Bold.ttf'); font-weight: 700; }
@font-face { font-family: 'JBM'; src: url('assets/fonts/JetBrainsMonoNerdFont-ExtraBold.ttf'); font-weight: 800; }
"""

BASE_CSS = FONT_CSS + f"""
#root {{ position: absolute; inset: 0; overflow: hidden; font-family: 'JBM', monospace; color: {INK}; background: {BG}; }}
.abs {{ position: absolute; }}
.layer {{ position: absolute; inset: 0; z-index: 2; }}
.box {{ position: absolute; border: 2px solid {LINE}; }}
.chip {{ position: absolute; top: -21px; left: 22px; padding: 0 12px; background: {BG}; font-size: 28px; line-height: 40px; color: {DIM}; white-space: pre; z-index: 3; }}
.chip.r {{ left: auto; right: 22px; }}
.fx {{ position: absolute; overflow: hidden; }}
.fx video {{ position: absolute; display: block; }}
.t {{ position: absolute; white-space: pre; }}
.zero {{ opacity: 0; }}
.tcol {{ position: absolute; top: 0; width: {CELL}px; height: {CELL * 5}px; }}
.tcol i {{ position: absolute; left: 0; width: {CELL}px; height: {CELL}px; background: {INK}; box-shadow: 7px 7px 0 {PINK}; }}
"""

GLYPH = {
    "M": ["█...█", "██.██", "█.█.█", "█...█", "█...█"],
    "I": ["████", ".██.", ".██.", ".██.", "████"],
    "C": [".███", "█...", "█...", "█...", ".███"],
    "R": ["███.", "█..█", "███.", "█.█.", "█..█"],
    "O": [".██.", "█..█", "█..█", "█..█", ".██."],
    "W": ["█...█", "█...█", "█.█.█", "██.██", "█...█"],
    "A": [".██.", "█..█", "████", "█..█", "█..█"],
    "V": ["█..█", "█..█", "█..█", "█..█", ".██."],
    "E": ["████", "█...", "███.", "█...", "████"],
}

WARN = []


def r(x):
    return round(x, 4)


def esc(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


class TL:
    def __init__(self):
        self.lines = []

    def add(self, s):
        self.lines.append(s)

    def js(self):
        return "\n      ".join(self.lines)


def scene_file(cid, body, tl, extra_css="", extra_js=""):
    return f"""<template>
  <style>
{BASE_CSS}{extra_css}
  </style>
  <div id="root" data-composition-id="{cid}" data-width="{W}" data-height="{H}">
{body}
  </div>
  <script>
    (function () {{
      const tl = gsap.timeline({{ paused: true }});
      {extra_js}
      {tl.js()}
      window.__timelines["{cid}"] = tl;
    }})();
  </script>
</template>
"""


def lane(i, x, y, w, h, chip="", chip_r="", extra_style="", inner="", z=1):
    cr = f'<span class="chip r">{chip_r}</span>' if chip_r else ""
    return f"""<div id="{i}" class="box" style="left:{x}px;top:{y}px;width:{w}px;height:{h}px;z-index:{z};{extra_style}" data-layout-allow-overflow>
      <span class="chip">{chip}</span>{cr}
      {inner}
    </div>"""


def footage(p, slot, scene, x, y, w, crop=None, h=None, vstart=0.0):
    """A crop of a real terminal recording, shown at w / crop_w scale, inside a clipped window at (x, y)
    relative to its parent. The <video> carries the timing; the wrapper only clips."""
    s = D["slots"][slot]
    cx, cy, cw, ch = crop or s["crop"]
    k = w / cw
    wh = h if h is not None else round(ch * k)
    dur = SC[scene]["dur"] - vstart
    need = dur * s.get("speed", 1.0)
    if s["out"] - s["in"] < need - 0.01:
        WARN.append(f"slot {slot}: clip {s['out'] - s['in']:.2f}s is shorter than the {need:.2f}s the scene needs (placeholder)")
    return f"""<div id="{p}-fx" class="fx" style="left:{x}px;top:{y}px;width:{w}px;height:{wh}px">
        <video id="{p}-vid" class="clip" data-start="{r(vstart)}" data-duration="{r(dur)}" data-track-index="0" data-media-start="{s['in']}" data-playback-rate="{s.get('speed', 1.0)}" src="{s['src']}" style="left:{r(-cx * k)}px;top:{r(-cy * k)}px;width:{r(1920 * k)}px;height:{r(1080 * k)}px" muted playsinline></video>
      </div>"""


def pop(tl, i, t, frm=1.35, dur=0.16):
    tl.add(f'tl.fromTo("#{i}", {{ opacity: 0, scale: {frm} }}, {{ opacity: 1, scale: 1, duration: {dur}, ease: "power3.out" }}, {r(t)});')


def flash(tl, i, t, frames=2):
    """2-frame yellow underline flash on a receipt line."""
    tl.add(f'tl.set("#{i}", {{ opacity: 1 }}, {r(t)});')
    tl.add(f'tl.set("#{i}", {{ opacity: 0 }}, {r(t + frames / D["fps"])});')


def enter_lane(tl, i, t, dx=-48):
    tl.add(f'tl.fromTo("#{i}", {{ opacity: 0, x: {dx} }}, {{ opacity: 1, x: 0, duration: 0.4, ease: "power3.out" }}, {r(t)});')


def type_spans(p, text, tl, t0, rate):
    spans = "".join(f'<span id="{p}-{n}" style="opacity:0">{esc(c)}</span>' for n, c in enumerate(text))
    for n in range(len(text)):
        tl.add(f'tl.set("#{p}-{n}", {{ opacity: 1 }}, {r(t0 + n / rate)});')
    return spans


def title_word(p, word, tl, t0, rate, ease_y=-22):
    """Pixel-block title: one column per 1/rate s (1 col/frame at 30). Glyphs are 4 or 5 columns wide."""
    cols, c = [], 0
    for ch in word:
        for j in range(len(GLYPH[ch][0])):
            cells = "".join(f'<i style="top:{row * CELL}px"></i>' for row in range(5) if GLYPH[ch][row][j] == "█")
            cols.append(f'<div id="{p}-col-{c}" class="tcol zero" style="left:{c * CELL}px">{cells}</div>')
            tl.add(f'tl.fromTo("#{p}-col-{c}", {{ opacity: 0, y: {ease_y} }}, {{ opacity: 1, y: 0, duration: 0.09, ease: "power3.out" }}, {r(t0 + c / rate)});')
            c += 1
        c += 1
    ncols = c - 1
    tend = t0 + (ncols - 1) / rate + 0.09
    return "".join(cols), ncols * CELL, tend


# ---------------------------------------------------------------- race (hook + pull)

def build_race():
    rc, sl = D["race"], D["slots"]
    t0, land = rc["timer_t0"], rc["land_t"]
    speed = rc["ready_real_s"] / (land - t0)
    speed_lbl = f"{speed:.1f}x"
    if abs(sl["warm"]["speed"] - speed) > 0.05 or abs(sl["cold"]["speed"] - speed) > 0.05:
        WARN.append(f"race: slots.warm/cold speed should be {speed:.2f} (ready_real_s / (land_t - timer_t0)); found {sl['warm']['speed']}/{sl['cold']['speed']}")
    tl = TL()
    LY, LH, LW, LXL, LXR = 320, 540, 880, 60, 980

    timer = lane("race-clock", 560, 30, 800, 230, "same clock · real seconds",
                 inner=f'<div id="race-timer" class="t" style="left:0;top:8px;width:800px;text-align:center;font-size:200px;line-height:210px;font-weight:800;color:{YEL}">00.0<span style="font-size:90px;color:{DIM};font-weight:700">s</span></div>')
    tmr_js = f"""
      const clk = {{ v: 0 }};
      const tnode = document.getElementById("race-timer").firstChild;
      function showTimer(t) {{
        const real = Math.max(0, t - {t0}) * {r(speed)};
        tnode.nodeValue = real.toFixed(1).padStart(4, "0");
      }}
      tl.to(clk, {{ v: 1, duration: {SC['race']['dur']}, ease: "none", onUpdate: function () {{ showTimer(this.time()); }} }}, 0);
      showTimer(0);"""

    left = lane("race-lc", 0, 0, LW, LH,
                f'<span id="race-lc-a">cold boot · microwave up --cold</span><span id="race-lc-b" style="position:absolute;left:12px;top:0;opacity:0;color:{INK};background:{BG}">cold boot: still going</span>',
                speed_lbl,
                inner=footage("race-cold", "cold", "race", 0, 24, LW - 4, h=LH - 28) +
                f'<div class="abs" style="left:0;bottom:0;width:{LW - 4}px;height:84px;background:{BG};border-top:2px solid {LINE}"><div class="t" style="left:24px;top:14px;font-size:44px;line-height:56px;color:{DIM}">{esc(rc["cold_wait"])}…</div></div>')
    right = lane("race-rc", 0, 0, LW, LH, "reheat · microwave up", speed_lbl,
                 inner=footage("race-warm", "warm", "race", 0, 24, LW - 4, h=LH - 28) +
                 f'''<div class="abs" style="left:0;bottom:0;width:{LW - 4}px;height:84px;background:{BG};border-top:2px solid {LINE}"></div>
      <div id="race-rcpt" class="t" style="left:24px;bottom:12px;font-size:46px;line-height:60px;font-weight:700;color:{BLUE};opacity:0;z-index:4">{WIN} Windows ready <span style="color:{INK};font-weight:400">in</span> <span style="color:{YEL};font-weight:800">{NUM['ready_s']}s</span></div>
      <div id="race-ul" class="abs" style="left:24px;bottom:8px;width:700px;height:6px;background:{YEL};opacity:0;z-index:5"></div>''')
    body = f"""    <div class="layer">
      {timer}
      <div id="race-L" class="abs" style="left:{LXL}px;top:{LY}px;width:{LW}px;height:{LH}px">{left}</div>
      <div id="race-R" class="abs" style="left:{LXR}px;top:{LY}px;width:{LW}px;height:{LH}px">{right}</div>
    </div>"""
    pop(tl, "race-rcpt", land)
    flash(tl, "race-ul", land)
    tl.add(f'tl.set("#race-lc-a", {{ opacity: 0 }}, {r(rc["flip_t"])});')
    tl.add(f'tl.set("#race-lc-b", {{ opacity: 1 }}, {r(rc["flip_t"])});')
    pd = rc["pull_dur"]
    tl.add(f'tl.to("#race-L", {{ x: -1000, duration: {pd}, ease: "power2.inOut" }}, {r(rc["pull_t"])});')
    tl.add(f'tl.to("#race-R", {{ x: -460, y: 50, scale: 1.3, transformOrigin: "50% 50%", duration: {pd}, ease: "power2.inOut" }}, {r(rc["pull_t"])});')
    return scene_file("race", body, tl, extra_js=tmr_js)


# ---------------------------------------------------------------- title

def build_title():
    T = D["title"]
    tl = TL()
    cols, tw, tend = title_word("title", T["word"], tl, 0.0, T["col_rate"])
    tx, ty = (W - tw) // 2, 330
    tl.add(f'tl.to("#title-word", {{ scale: 1.05, duration: 0.05, ease: "power2.out" }}, {r(tend)});')
    tl.add(f'tl.to("#title-word", {{ scale: 1, duration: 0.3, ease: "back.out(3)" }}, {r(tend + 0.05)});')
    sub = T["sub"]
    sub_t0 = 0.55
    sub_spans = type_spans("title-sc", sub, tl, sub_t0, 40)
    tl.add('tl.fromTo("#title-flash", { opacity: 0.3 }, { opacity: 0, duration: 0.14, ease: "power2.out" }, 0);')
    tl.add('tl.set("#title-shake", { x: -14, y: 5 }, 0);')
    tl.add('tl.to("#title-shake", { x: 11, y: -4, duration: 0.04, ease: "none" }, 0.0001);')
    tl.add('tl.to("#title-shake", { x: -7, y: 3, duration: 0.04, ease: "none" }, 0.0401);')
    tl.add('tl.to("#title-shake", { x: 0, y: 0, duration: 0.08, ease: "power2.out" }, 0.0801);')
    # heating meter: one block per column, filling while the title builds
    nb, bw_, gap = 40, 30, 9
    mw = nb * bw_ + (nb - 1) * gap
    blocks = []
    for n in range(nb):
        blocks.append(f'<div id="title-b-{n}" class="abs" style="left:{n * (bw_ + gap)}px;top:0;width:{bw_}px;height:64px;background:#34346A"></div>'
                      f'<div id="title-bf-{n}" class="abs zero" style="left:{n * (bw_ + gap)}px;top:0;width:{bw_}px;height:64px;background:{YEL}"></div>')
        tl.add(f'tl.set("#title-bf-{n}", {{ opacity: 1 }}, {r(n * (tend - 0.09) / (nb - 1))});')
    mbox_w = mw + 80
    meter = lane("title-meter", (W - mbox_w) // 2, 720, mbox_w, 150,
                 '<span id="title-ma">reheating</span><span id="title-mb" style="position:absolute;left:12px;top:0;opacity:0;color:' + INK + f';background:{BG}">reheated</span>',
                 inner=f'<div class="abs" style="left:40px;top:42px;width:{mw}px;height:64px">{"".join(blocks)}</div>')
    tl.add(f'tl.set("#title-ma", {{ opacity: 0 }}, {r(tend)});')
    tl.add(f'tl.set("#title-mb", {{ opacity: 1 }}, {r(tend)});')
    body = f"""    <div id="title-shake" class="layer" data-layout-allow-overflow>
      <div id="title-word" class="abs" style="left:{tx}px;top:{ty}px;width:{tw}px;height:{CELL * 5}px">{cols}</div>
      <div class="t" style="left:0;top:540px;width:{W}px;text-align:center;font-size:48px;line-height:60px;color:{INK}">{sub_spans}</div>
      {meter}
    </div>
    <div id="title-flash" class="layer" style="background:{YEL};opacity:0;z-index:5"></div>"""
    return scene_file("title", body, tl)


# ---------------------------------------------------------------- shells

def build_shells():
    S = D["shells"]
    tl = TL()
    y0, lh, gap, LX, LW = 140, 150, 24, 120, 1680
    lanes = []
    for n, ln in enumerate(S["lanes"]):
        p = f"sh-{n}"
        y = y0 + n * (lh + gap)
        inner = footage(p, "shells", "shells", 24, 20, 1140, crop=D["slots"]["shells"]["crops"][n], h=110) + f"""
      <div id="{p}-ms" class="t" style="left:1220px;top:34px;font-size:64px;line-height:80px;font-weight:800;color:{YEL};opacity:0">{ln['ms']}<span style="font-size:40px;font-weight:700">ms</span></div>
      <div id="{p}-u" class="t" style="left:1490px;top:50px;font-size:36px;line-height:46px;color:{INK};opacity:0">✓ {esc(S['unicode'])}</div>
      <div id="{p}-ul" class="abs" style="left:1220px;top:112px;width:230px;height:6px;background:{YEL};opacity:0"></div>"""
        lanes.append(f'<div id="{p}-wrap" class="abs" style="left:{LX}px;top:{y}px;width:{LW}px;height:{lh}px">'
                     + lane(f"{p}-lane", 0, 0, LW, lh, f'<span style="color:{INK};font-weight:700">{ln["name"]}</span>', inner=inner) + "</div>")
        enter_lane(tl, f"{p}-wrap", 0.0 + n * 0.07)
        pop(tl, f"{p}-ms", ln["t"])
        pop(tl, f"{p}-u", ln["t"] + 0.06, 1.15, 0.14)
        flash(tl, f"{p}-ul", ln["t"])
    body = f"""    <div class="layer">
      <div class="t" style="left:0;top:50px;width:{W}px;text-align:center;font-size:38px;line-height:48px;color:{DIM}">{S['head']} · <span style="color:{INK}">{esc(S['unicode'])}</span> round-trips in each</div>
      {''.join(lanes)}
    </div>"""
    return scene_file("shells", body, tl)


# ---------------------------------------------------------------- term (real Windows desktop + clipboard)

def build_term():
    T, F = D["term"], D["desktop"]["frames"]
    dur = SC["term"]["dur"]
    tl = TL()
    sw, mv = T["switch_t"], T["move_dur"]
    imgs = []
    for n, f in enumerate(F):
        imgs.append(f'<img id="desk-{n}" class="abs zero" src="{f["file"]}" alt="" style="left:0;top:0;width:1280px;height:960px" />')
        nxt = F[n + 1]["t"] if n + 1 < len(F) else dur
        tl.add(f'tl.set("#desk-{n}", {{ opacity: 1 }}, {r(f["t"])});')
        if n + 1 < len(F):
            tl.add(f'tl.set("#desk-{n}", {{ opacity: 0 }}, {r(nxt)});')
    k = 600 / 1280
    boxA = lane("desk-boxA", 320, 60, 1280, 960, "windows · real", T["chip_a"], z=1)
    boxB = lane("desk-boxB", 1240, 110, 600, round(960 * k), "windows · real", z=1, extra_style="opacity:0")
    tl.add(f'tl.set("#desk-boxA", {{ opacity: 0 }}, {r(sw)});')
    tl.add(f'tl.set("#desk-boxB", {{ opacity: 1 }}, {r(sw + mv)});')
    tl.add(f'tl.fromTo("#desk-wrap", {{ x: 0, y: 0, scale: 1 }}, {{ x: {1240 - 320}, y: {110 - 60}, scale: {r(k)}, transformOrigin: "0 0", duration: {mv}, ease: "power2.inOut" }}, {r(sw)});')
    mac = lane("term-mac", 60, 110, 1140, 890, f"mac · {T['clip_chip']}", z=1,
               inner=footage("term", "term", "term", 20, 24, 1096, h=820, crop=[D["slots"]["term"]["crop"][0], D["slots"]["term"]["crop"][1], 1096, 820]),
               extra_style="opacity:0")
    enter_lane(tl, "term-mac", T["switch_t"] + 0.1)
    clip = lane("term-clip", 1240, 640, 600, 360, "clipboard · windows → mac", z=1, extra_style="opacity:0",
                inner=f'<div id="term-cl" class="t" style="left:30px;top:70px;width:540px;font-size:56px;line-height:72px;font-weight:700;white-space:normal;color:{INK}">{esc(T["clip"])}</div><div id="term-ul" class="abs" style="left:30px;top:226px;width:200px;height:6px;background:{YEL};opacity:0"></div>')
    tl.add(f'tl.fromTo("#term-clip", {{ opacity: 0, x: 40 }}, {{ opacity: 1, x: 0, duration: 0.4, ease: "power3.out" }}, {r(T["lane_t"])});')
    flash(tl, "term-ul", T["lane_t"] + 0.2)
    body = f"""    <div class="layer">
      {boxA}
      {boxB}
      <div id="desk-wrap" class="abs" style="left:320px;top:60px;width:1280px;height:960px;z-index:0">{''.join(imgs)}</div>
      {mac}
      {clip}
    </div>"""
    return scene_file("term", body, tl)


# ---------------------------------------------------------------- status

def build_status():
    S = D["status"]
    tl = TL()
    left = lane("st-term", 60, 140, 1200, 800, "microwave status",
                inner=footage("status", "status", "status", 10, 20, 1176, h=760, crop=[D["slots"]["status"]["crop"][0], D["slots"]["status"]["crop"][1], 1176, 760]))
    right = lane("st-tally", 1320, 140, 540, 800, f'one VM',
                 inner=f"""<div id="st-n" class="t" style="left:0;top:60px;width:536px;text-align:center;font-size:340px;line-height:360px;font-weight:800;color:{YEL};opacity:0">{S['agents']}</div>
      <div id="st-a" class="t" style="left:0;top:430px;width:536px;text-align:center;font-size:64px;line-height:80px;font-weight:700;opacity:0">agents</div>
      <div id="st-b" class="t" style="left:0;top:540px;width:536px;text-align:center;font-size:40px;line-height:52px;color:{DIM};opacity:0">{S['exec']} exec · {S['term']} term</div>
      <div id="st-c" class="t" style="left:0;top:620px;width:536px;text-align:center;font-size:40px;line-height:52px;opacity:0">on {S['vm']} VM</div>
      <div id="st-ul" class="abs" style="left:150px;top:410px;width:236px;height:6px;background:{YEL};opacity:0"></div>""")
    body = f'    <div class="layer">\n      <div id="st-L" class="abs" style="left:0;top:0;width:{W}px;height:{H}px">{left}</div>\n      {right}\n    </div>'
    enter_lane(tl, "st-L", 0.0)
    t = S["land_t"]
    pop(tl, "st-n", t, 1.4, 0.18)
    pop(tl, "st-a", t + 0.06, 1.1, 0.14)
    pop(tl, "st-b", t + 0.14, 1.1, 0.14)
    pop(tl, "st-c", t + 0.22, 1.1, 0.14)
    flash(tl, "st-ul", t)
    return scene_file("status", body, tl)


# ---------------------------------------------------------------- down (payoff)

def build_down():
    Dn = D["down"]
    tl = TL()
    inner = footage("down", "down", "down", 20, 24, 1636, h=470, crop=[D["slots"]["down"]["crop"][0], D["slots"]["down"]["crop"][1], 1636, 470]) + f"""
      <div id="dn-st" class="t" style="left:24px;top:506px;font-size:56px;line-height:70px;font-weight:700;opacity:0">stopped <span style="color:{INK};font-weight:400">in</span> <span style="color:{YEL};font-weight:800">{NUM['down_s']}s</span></div>
      <div id="dn-pg" class="t" style="left:760px;top:514px;font-size:44px;line-height:56px;color:{DIM};opacity:0">❯ pgrep qemu  <span style="color:{INK}">→ nothing</span></div>"""
    dn = lane("dn-lane", 120, 410, 1680, 590, "mac · microwave down", inner=inner)
    big = f'<span style="color:{YEL}">{NUM["qemu_left"]}</span> QEMU left'
    body = f"""    <div id="dn-shake" class="layer" data-layout-allow-overflow>
      <div id="dn-big" class="t" style="left:0;top:110px;width:{W}px;text-align:center;font-size:210px;line-height:230px;font-weight:800;opacity:0">{big}</div>
      <div id="dn-bar" class="abs" style="left:300px;top:350px;width:1320px;height:8px;background:{YEL};opacity:0"></div>
      <div id="dn-L" class="abs" style="left:0;top:0;width:{W}px;height:{H}px">{dn}</div>
    </div>
    <div id="dn-flash" class="layer" style="background:{YEL};opacity:0;z-index:5"></div>"""
    t = Dn["big_t"]
    pop(tl, "dn-big", t, 1.25, 0.18)
    tl.add(f'tl.set("#dn-bar", {{ opacity: 1 }}, {r(t)});')
    tl.add(f'tl.set("#dn-flash", {{ opacity: 0.3 }}, {r(t)});')
    tl.add(f'tl.set("#dn-flash", {{ opacity: 0 }}, {r(t + 0.07)});')
    tl.add(f'tl.set("#dn-shake", {{ x: -14, y: 5 }}, {r(t)});')
    tl.add(f'tl.to("#dn-shake", {{ x: 11, y: -4, duration: 0.04, ease: "none" }}, {r(t + 0.0001)});')
    tl.add(f'tl.to("#dn-shake", {{ x: -7, y: 3, duration: 0.04, ease: "none" }}, {r(t + 0.0401)});')
    tl.add(f'tl.to("#dn-shake", {{ x: 0, y: 0, duration: 0.08, ease: "power2.out" }}, {r(t + 0.0801)});')
    enter_lane(tl, "dn-L", 0.0, 0)
    pop(tl, "dn-st", Dn["stopped_t"])
    pop(tl, "dn-pg", Dn["pgrep_t"], 1.1, 0.14)
    return scene_file("down", body, tl)


# ---------------------------------------------------------------- claim

def build_claim():
    C = D["claim"]
    tl = TL()
    la = f'Ready in <span style="color:{YEL}">{NUM["ready_s"]}s</span>.'
    lb = f'Gone in <span style="color:{YEL}">{NUM["down_s"]}s</span>.'
    box = lane("cl-box", 120, 250, 1680, 580, "microwave up · down",
               inner=f"""<div id="cl-a" class="t" style="left:0;top:70px;width:1676px;text-align:center;font-size:190px;line-height:210px;font-weight:800">{la}</div>
      <div id="cl-b" class="t" style="left:0;top:290px;width:1676px;text-align:center;font-size:190px;line-height:210px;font-weight:800">{lb}</div>""")
    body = f'    <div class="layer">\n      {box}\n    </div>'
    for i, k in (("cl-a", "line_a_t"), ("cl-b", "line_b_t")):
        t = C[k]
        tl.add(f'tl.fromTo("#{i}", {{ clipPath: "inset(0% 100% 0% 0%)" }}, {{ clipPath: "inset(0% 0% 0% 0%)", duration: 0.3, ease: "power3.out" }}, {r(t)});')
    return scene_file("claim", body, tl)


# ---------------------------------------------------------------- end card

def build_end():
    E = D["end"]
    tl = TL()
    cols, tw, tend = title_word("end", D["title"]["word"], tl, E["title_t"], D["title"]["col_rate"])
    tl.add(f'tl.to("#end-word", {{ scale: 1.05, duration: 0.05, ease: "power2.out" }}, {r(tend)});')
    tl.add(f'tl.to("#end-word", {{ scale: 1, duration: 0.3, ease: "back.out(3)" }}, {r(tend + 0.05)});')
    cmd = E["install"]
    cw = 24
    line_w = (len(cmd) + 2) * cw
    spans = type_spans("end-c", cmd, tl, E["type_t"], E["type_rate"])
    tl.add(f'tl.set("#end-cur", {{ x: 0 }}, 0);')
    for n in range(len(cmd)):
        tl.add(f'tl.set("#end-cur", {{ x: {(n + 1) * cw} }}, {r(E["type_t"] + n / E["type_rate"])});')
    tl.add(f'tl.set("#end-cur", {{ opacity: 0 }}, {r(E["type_t"] + len(cmd) / E["type_rate"] + 0.4)});')
    boxc = lane("end-cmd-box", 120, 400, 1680, 130, "install",
                inner=f'<div class="t" style="left:{(1676 - line_w) / 2:.1f}px;top:30px;font-size:40px;line-height:64px;font-weight:700"><span style="color:{PINK}">❯ </span><span style="position:relative">{spans}<span id="end-cur" class="abs" style="left:0;top:6px;width:{cw}px;height:50px;background:{INK}"></span></span></div>')
    boxr = lane("end-repo-box", 120, 590, 1680, 130, "repo",
                inner=f'<div id="end-repo" class="t" style="left:0;top:28px;width:1676px;text-align:center;font-size:56px;line-height:72px;font-weight:700;color:{YEL};opacity:0">{E["repo"]}</div>')
    pop(tl, "end-repo", E["repo_t"], 1.1, 0.16)
    body = f"""    <div class="layer">
      <div id="end-word" class="abs" style="left:{(W - tw) // 2}px;top:170px;width:{tw}px;height:{CELL * 5}px">{cols}</div>
      {boxc}
      {boxr}
      <div class="t" style="left:0;top:790px;width:{W}px;text-align:center;font-size:34px;line-height:44px;color:{DIM}"><span style="color:{BLUE}">{WIN}</span> real Windows 11 on your Mac · local, free, offline-capable</div>
    </div>"""
    return scene_file("end", body, tl)


# ---------------------------------------------------------------- audio events

def wav_len(path):
    with wave.open(path) as w:
        return w.getnframes() / w.getframerate()


def audio_tags():
    sfx = os.path.join(ROOT, "assets", "sfx")
    ev = []  # (abs_time, kind)
    sa = lambda s: SC[s]["start"]
    rc = D["race"]
    # ticks: footage + title subtitle (every 3rd char) + install typing (every 2nd char)
    for t in D["ticks"]["footage"]:
        ev.append((t, "tick"))
    for n in range(0, len(D["title"]["sub"]), 3):
        ev.append((sa("title") + 0.55 + n / 40, "tick"))
    E = D["end"]
    for n in range(0, len(E["install"]), 4):
        ev.append((sa("end") + E["type_t"] + n / E["type_rate"], "tick"))
    # pops: each landing
    ev.append((sa("race") + rc["land_t"], "pop"))
    for ln in D["shells"]["lanes"]:
        ev.append((sa("shells") + ln["t"], "pop"))
    ev.append((sa("term") + D["term"]["lane_t"] + 0.2, "pop"))
    ev.append((sa("status") + D["status"]["land_t"], "pop"))
    ev.append((sa("down") + D["down"]["stopped_t"], "pop"))
    ev.append((sa("end") + E["repo_t"], "pop"))
    ev.sort()
    a = D["audio"]
    out = [f'      <audio id="bed" class="clip" data-start="0" data-duration="{r(TOTAL)}" data-track-index="3" data-volume="{a["bed_volume"]}" src="assets/bed.wav"></audio>']
    count = {"tick": 0, "pop": 0}
    nfile = {"tick": 3, "pop": 2}
    track = {"tick": 4, "pop": 7}
    fps = D["fps"]
    for t, kind in ev:
        n = count[kind]
        count[kind] += 1
        f = f"{kind}-{n % nfile[kind] + 1}.wav"
        trk = track[kind] + n % (3 if kind == "tick" else 2)
        d = wav_len(os.path.join(sfx, f))
        st = min(t + 1 / fps, TOTAL - d)
        out.append(f'      <audio id="{kind}{n}" class="clip" data-start="{r(st)}" data-duration="{r(d)}" data-track-index="{trk}" data-volume="{a["sfx_volume"]}" src="assets/sfx/{f}"></audio>')
    rl = a["riser_len"]
    hit = sa("down") + D["down"]["big_t"]
    out.append(f'      <audio id="riser" class="clip" data-start="{r(hit - rl)}" data-duration="{r(rl)}" data-track-index="9" data-volume="{a["sfx_volume"]}" src="assets/sfx/riser.wav"></audio>')
    return "\n".join(out)


# ---------------------------------------------------------------- root

def build_index():
    hosts = []
    for i, s in enumerate(D["scenes"]):
        hosts.append(f'      <div id="{s["id"]}" data-composition-id="{s["id"]}" data-composition-src="compositions/{s["id"]}.html" data-start="{r(s["start"])}" data-duration="{r(s["dur"])}" data-track-index="{i % 2 + 1}" data-track-kind="graphics" data-width="{W}" data-height="{H}" style="z-index:{i + 2}"></div>')
    return f"""<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=1920, height=1080" />
    <script src="https://cdn.jsdelivr.net/npm/gsap@3.15.0/dist/gsap.min.js"></script>
    <style>
      * {{ margin: 0; padding: 0; box-sizing: border-box; }}
      html, body {{ margin: 0; width: 1920px; height: 1080px; overflow: hidden; background: {BG}; }}
      #ground {{ position: absolute; inset: 0; background: {BG}; }}
    </style>
  </head>
  <body>
    <div id="main" data-composition-id="main" data-start="0" data-duration="{r(TOTAL)}" data-width="{W}" data-height="{H}">
      <div id="ground"></div>
{chr(10).join(hosts)}
{audio_tags()}
    </div>
    <script>
      window.__timelines["main"] = gsap.timeline({{ paused: true }});
    </script>
  </body>
</html>
"""


def main():
    os.makedirs(os.path.join(ROOT, "compositions"), exist_ok=True)
    out = {"race": build_race(), "title": build_title(), "shells": build_shells(), "term": build_term(),
           "status": build_status(), "down": build_down(), "claim": build_claim(), "end": build_end()}
    for k, v in out.items():
        with open(os.path.join(ROOT, "compositions", f"{k}.html"), "w") as fh:
            fh.write(v)
    with open(os.path.join(ROOT, "index.html"), "w") as fh:
        fh.write(build_index())
    print("wrote", ", ".join(out))
    for w_ in sorted(set(WARN)):
        print("warn:", w_)


if __name__ == "__main__":
    main()
