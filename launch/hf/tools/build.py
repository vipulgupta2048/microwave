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
def merge(a, b):
    for k, v in b.items():
        if isinstance(v, dict) and isinstance(a.get(k), dict):
            merge(a[k], v)
        else:
            a[k] = v
    return a


D = json.load(open(os.path.join(ROOT, "assets", "data.json")))
merge(D, json.load(open(os.path.join(ROOT, "assets", "derived.json"))))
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


def footage(p, clip, scene, x, y, w, crop, start=0.0):
    """A crop [x, y, w, h] of a real terminal recording clip (cut by tools/derive.py), scaled to width w, in a
    clipped window at (x, y) relative to its parent. The <video> carries the timing; the wrapper only clips."""
    c = D["clips"][clip]
    cx, cy, cw, ch = crop
    k = w / cw
    dur = min(c["dur"], SC[scene]["dur"] - start)
    return f"""<div id="{p}-fx" class="fx" style="left:{x}px;top:{y}px;width:{w}px;height:{round(ch * k)}px">
        <video id="{p}-vid" class="clip" data-start="{r(start)}" data-duration="{r(dur)}" data-track-index="0" src="{c['src']}" style="left:{r(-cx * k)}px;top:{r(-cy * k)}px;width:{r(1920 * k)}px;height:{r(1080 * k)}px" muted playsinline></video>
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
    rc = D["race"]
    t0, land = rc["timer_t0"], rc["land_t"]
    tl = TL()
    RH = 1080 / 22
    LX, LW = 90, 1740
    k = (LW - 4) / 1890
    CROP_C = [0, 0, 1890, round(4 * RH, 2)]
    CROP_W = [0, 0, 1890, round(7 * RH, 2)]
    CH, WH = round(CROP_C[3] * k) + 36, round(CROP_W[3] * k) + 36 + 88
    CY, WY = 290, 290 + CH + 40

    timer = lane("race-clock", 560, 30, 800, 230, "same clock · real seconds",
                 inner=f'<div id="race-timer" class="t" style="left:0;top:8px;width:800px;text-align:center;font-size:200px;line-height:210px;font-weight:800;color:{YEL}">00.0<span style="font-size:90px;color:{DIM};font-weight:700">s</span></div>')
    tmr_js = f"""
      const clk = {{ v: 0 }};
      const tnode = document.getElementById("race-timer").firstChild;
      function showTimer(t) {{
        const real = Math.max(0, t - {t0});
        tnode.nodeValue = real.toFixed(1).padStart(4, "0");
      }}
      tl.to(clk, {{ v: 1, duration: {SC['race']['dur']}, ease: "none", onUpdate: function () {{ showTimer(this.time()); }} }}, 0);
      showTimer(0);"""

    left = lane("race-lc", 0, 0, LW, CH,
                f'<span id="race-lc-a">cold boot · microwave up --cold</span><span id="race-lc-b" style="position:absolute;left:12px;top:0;opacity:0;color:{INK};background:{BG}">cold boot: still going</span>',
                "real time",
                inner=footage("race-cold", "cold_hook", "race", 0, 28, LW - 4, CROP_C))
    right = lane("race-rc", 0, 0, LW, WH, "reheat · microwave up", "real time",
                 inner=footage("race-warm", "warm_hook", "race", 0, 28, LW - 4, CROP_W) +
                 f'''<div id="race-rcpt" class="abs" style="left:0;bottom:0;width:{LW - 4}px;height:84px;background:{BG};border-top:2px solid {LINE};opacity:0;z-index:4"><div class="t" style="left:24px;top:12px;font-size:52px;line-height:60px;font-weight:700;color:{BLUE}">{WIN} Windows ready <span style="color:{INK};font-weight:400">in</span> <span style="color:{YEL};font-weight:800">{NUM['ready_s']}s</span></div></div>
      <div id="race-ul" class="abs" style="left:24px;bottom:8px;width:760px;height:6px;background:{YEL};opacity:0;z-index:5"></div>''')
    body = f"""    <div class="layer">
      {timer}
      <div id="race-L" class="abs" style="left:{LX}px;top:{CY}px;width:{LW}px;height:{CH}px">{left}</div>
      <div id="race-R" class="abs" style="left:{LX}px;top:{WY}px;width:{LW}px;height:{WH}px">{right}</div>
    </div>"""
    pop(tl, "race-rcpt", land, 1.0, 0.1)
    flash(tl, "race-ul", land)
    tl.add(f'tl.set("#race-lc-a", {{ opacity: 0 }}, {r(rc["flip_t"])});')
    tl.add(f'tl.set("#race-lc-b", {{ opacity: 1 }}, {r(rc["flip_t"])});')
    pd = rc["pull_dur"]
    tl.add(f'tl.to("#race-L", {{ x: -2000, duration: {pd}, ease: "power2.inOut" }}, {r(rc["pull_t"])});')
    tl.add(f'tl.to("#race-R", {{ y: {CY + 30 - WY}, scale: 1.05, transformOrigin: "50% 0%", duration: {pd}, ease: "power2.inOut" }}, {r(rc["pull_t"])});')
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
    tl = TL()
    k = 0.86
    y, gap, LX, LW = 70, 14, 120, 1680
    lanes = []
    for n, ln in enumerate(D["shells"]["lanes"]):
        p = f"sh-{n}"
        fh = round(ln["crop"][3] * k)
        lh = fh + 28
        inner = footage(p, ln["clip"], "shells", 12, 22, round(1920 * k), ln["crop"], start=ln["start"]) + f"""
      <div id="{p}-ms" class="t" style="right:24px;bottom:6px;font-size:52px;line-height:60px;font-weight:800;color:{YEL};background:{BG};padding-left:14px;opacity:0;z-index:4">✓ {ln['ms']}</div>
      <div id="{p}-ul" class="abs" style="right:24px;bottom:0;width:200px;height:6px;background:{YEL};opacity:0;z-index:5"></div>"""
        lanes.append(f'<div id="{p}-wrap" class="abs" style="left:{LX}px;top:{y}px;width:{LW}px;height:{lh}px;opacity:0">'
                     + lane(f"{p}-lane", 0, 0, LW, lh, f'<span style="color:{INK};font-weight:700">{ln["name"]}</span>', "microwave exec --shell " + ln["name"], inner=inner) + "</div>")
        tl.add(f'tl.fromTo("#{p}-wrap", {{ opacity: 0, x: -48 }}, {{ opacity: 1, x: 0, duration: 0.4, ease: "power3.out" }}, {r(ln["start"])});')
        pop(tl, f"{p}-ms", ln["t"], 1.2, 0.14)
        flash(tl, f"{p}-ul", ln["t"])
        y += lh + gap
    body = f"""    <div class="layer">
      {''.join(lanes)}
    </div>"""
    return scene_file("shells", body, tl)


# ---------------------------------------------------------------- term (real Windows desktop + clipboard)

def build_term():
    T, F = D["term"], D["term"]["frames"]
    dur = SC["term"]["dur"]
    tl = TL()
    sw, mv = T["switch_t"], T["move_dur"]
    imgs = []
    for n, f in enumerate(F):
        imgs.append(f'<img id="desk-{n}" class="abs zero" src="{f["file"]}" alt="" style="left:0;top:0;width:1280px;height:960px" />')
        tl.add(f'tl.set("#desk-{n}", {{ opacity: 1 }}, {r(f["t"])});')
        if n + 1 < len(F):
            tl.add(f'tl.set("#desk-{n}", {{ opacity: 0 }}, {r(F[n + 1]["t"])});')
    k = 1200 / 1280
    boxA = lane("desk-boxA", 320, 60, 1280, 960, "windows · real", T["chip_a"], z=1)
    boxB = lane("desk-boxB", 60, 50, 1200, 900, "windows · real", z=1, extra_style="opacity:0")
    tl.add(f'tl.set("#desk-boxA", {{ opacity: 0 }}, {r(sw)});')
    tl.add(f'tl.set("#desk-boxB", {{ opacity: 1 }}, {r(sw + mv)});')
    tl.add(f'tl.fromTo("#desk-wrap", {{ x: 0, y: 0, scale: 1 }}, {{ x: {60 - 320}, y: {50 - 60}, scale: {r(k)}, transformOrigin: "0 0", duration: {mv}, ease: "power2.inOut" }}, {r(sw)});')
    kk = 560 / T["crop"][2]
    mh = round(T["crop"][3] * kk) + 44
    mac = lane("term-mac", 1290, 50, 590, mh, f"mac · term clipboard", z=1, extra_style="opacity:0",
               inner=footage("term", "term_mac", "term", 14, 28, 560, T["crop"], start=T["mac_start"]))
    enter_lane(tl, "term-mac", T["mac_start"])
    clip = lane("term-clip", 1290, 50 + mh + 40, 590, 900 - mh - 40, "clipboard · windows → mac", z=1, extra_style="opacity:0",
                inner=f'<div id="term-cl" class="t" style="left:30px;top:120px;width:530px;font-size:62px;line-height:84px;font-weight:700;white-space:normal;color:{INK}">{esc(T["clip"])}</div><div id="term-ul" class="abs" style="left:30px;top:420px;width:260px;height:6px;background:{YEL};opacity:0"></div>')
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
    k = 1176 / 980
    fh = round(S["crop"][3] * k)
    left = lane("st-term", 60, 250, 1200, 480, "microwave status",
                inner=footage("status", "status", "status", 12, 90, 1176, S["crop"]))
    right = lane("st-tally", 1320, 250, 540, 480, "one VM",
                 inner=f"""<div id="st-n" class="t" style="left:0;top:10px;width:536px;text-align:center;font-size:220px;line-height:240px;font-weight:800;color:{YEL};opacity:0">{S['agents']}</div>
      <div id="st-a" class="t" style="left:0;top:250px;width:536px;text-align:center;font-size:60px;line-height:70px;font-weight:700;opacity:0">agents</div>
      <div id="st-b" class="t" style="left:0;top:330px;width:536px;text-align:center;font-size:40px;line-height:52px;color:{DIM};opacity:0">{S['who']} · on {S['vm']} VM</div>
      <div id="st-ul" class="abs" style="left:150px;top:240px;width:236px;height:6px;background:{YEL};opacity:0"></div>""")
    body = f'    <div class="layer">\n      <div id="st-L" class="abs" style="left:0;top:0;width:{W}px;height:{H}px">{left}</div>\n      {right}\n    </div>'
    enter_lane(tl, "st-L", 0.0)
    t = S["land_t"]
    pop(tl, "st-n", t, 1.4, 0.18)
    pop(tl, "st-a", t + 0.06, 1.1, 0.14)
    pop(tl, "st-b", t + 0.14, 1.1, 0.14)
    flash(tl, "st-ul", t)
    return scene_file("status", body, tl)


# ---------------------------------------------------------------- down (payoff)

def build_down():
    Dn = D["down"]
    tl = TL()
    k = 1640 / 1366
    inner = footage("down", "down", "down", 20, 30, 1640, Dn["crop"])
    dn = lane("dn-lane", 120, 420, 1680, round(Dn["crop"][3] * k) + 60, "mac · microwave down", inner=inner)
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
    return scene_file("down", body, tl)


# ---------------------------------------------------------------- claim

def build_claim():
    C = D["claim"]
    bn = C["bench"]
    tl = TL()
    la = f'Ready in <span style="color:{YEL}">{NUM["ready_s"]}s</span>.'
    lb = f'Gone in <span style="color:{YEL}">{NUM["down_s"]}s</span>.'
    box = lane("cl-box", 120, 230, 1680, 620, "microwave up · down",
               inner=f"""<div id="cl-a" class="t" style="left:0;top:70px;width:1676px;text-align:center;font-size:190px;line-height:210px;font-weight:800">{la}</div>
      <div id="cl-b" class="t" style="left:0;top:270px;width:1676px;text-align:center;font-size:190px;line-height:210px;font-weight:800">{lb}</div>
      <div id="cl-c" class="t" style="left:0;top:490px;width:1676px;text-align:center;font-size:34px;line-height:44px;color:{DIM}">median up → exec → down round <span style="color:{INK}">{bn['median_s']}s</span> · {bn['rounds']} rounds · {bn['mode']} · {bn['mem']} Mac</div>
      <div id="cl-d" class="t" style="left:0;top:534px;width:1676px;text-align:center;font-size:34px;line-height:44px;color:{DIM}">cold boot, same Mac: <span style="color:{INK}">{NUM['cold_s']}s</span></div>""")
    body = f'    <div class="layer">\n      {box}\n    </div>'
    tl.add(f'tl.fromTo("#cl-c", {{ opacity: 0 }}, {{ opacity: 1, duration: 0.2, ease: "power3.out" }}, {0.2});')
    tl.add(f'tl.fromTo("#cl-d", {{ opacity: 0 }}, {{ opacity: 1, duration: 0.2, ease: "power3.out" }}, {0.2});')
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
    for t in D["ticks"]["footage"]:
        ev.append((t, "tick"))
    for n in range(0, len(D["title"]["sub"]), 3):
        ev.append((sa("title") + 0.55 + n / 40, "tick"))
    E = D["end"]
    for n in range(0, len(E["install"]), 4):
        ev.append((sa("end") + E["type_t"] + n / E["type_rate"], "tick"))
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
    out.append(f'      <audio id="riser" class="clip" data-start="{r(hit - rl)}" data-duration="{r(rl)}" data-track-index="9" data-volume="{a["riser_volume"]}" src="assets/sfx/riser.wav"></audio>')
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
