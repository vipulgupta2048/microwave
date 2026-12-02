#!/usr/bin/env python3
"""Derives every footage in/out point, event time, crop and number from the real takes in
launch/rec/takes/<name>/ (rec.mp4, screens.jsonl, events.jsonl, rec.t0.json, desktop/), cuts
the clips into assets/takes/*.mp4 (ffmpeg, 30 fps, last frame held if a clip runs short),
copies the chosen desktop screendumps into assets/desk/, and writes assets/derived.json.
tools/build.py merges derived.json over data.json. Run before build.py:
    python3 tools/derive.py
"""
import json
import os
import re
import shutil
import subprocess

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
TAKES = os.path.abspath(os.path.join(ROOT, "..", "rec", "takes"))
D = json.load(open(os.path.join(ROOT, "assets", "data.json")))
SC = {s["id"]: s for s in D["scenes"]}
RH = 1080 / 22  # one terminal row, px (96x22 cells at 20 x 49 px)
OUT = {"clips": {}}


class Take:
    def __init__(self, name):
        self.name = name
        d = os.path.join(TAKES, name)
        self.dir = d
        self.t0 = json.load(open(os.path.join(d, "rec.t0.json")))["t0_ms"]
        self.ev = [json.loads(l) for l in open(os.path.join(d, "events.jsonl"))]
        self.scr = []
        for l in open(os.path.join(d, "screens.jsonl")):
            s = json.loads(l)
            a = re.sub(r"\x1b\[[0-9;?]*[A-Za-z]", "", s["ansi"])
            self.scr.append((s["ms"], [r.rstrip() for r in a.split("\n")]))

    def sec(self, ms):
        return (ms - self.t0) / 1000

    def enters(self):
        return [e["ms"] for e in self.ev if e["kind"] == "enter"]

    def typed_end(self, enter_ms):
        """Last screen change before the Enter key: the command is fully typed from here."""
        last = None
        for ms, _ in self.scr:
            if ms < enter_ms:
                last = ms
        return self.sec(last)

    def first(self, pred, after_ms=0):
        for ms, rows in self.scr:
            if ms >= after_ms and any(pred(r) for r in rows):
                return self.sec(ms)
        raise RuntimeError(f"{self.name}: pattern not found")

    def final_rows(self):
        return self.scr[-1][1]

    def row_of(self, pred, rows=None):
        rows = rows or self.final_rows()
        for i, r in enumerate(rows):
            if pred(r):
                return i
        raise RuntimeError(f"{self.name}: row not found")


def cut(clip_id, take, segs):
    """segs: [(in_s, dur_s, hold_s)]: start at in_s, hold the first frame for hold_s (the typed command
    sits on screen before Enter), play to dur_s total. Writes assets/takes/<clip_id>.mp4, holding the last frame if short."""
    parts, labels = [], []
    for i, (a, d, h) in enumerate(segs):
        parts.append(f"[0:v]trim=start={a:.3f},setpts=PTS-STARTPTS,fps=30,tpad=start_mode=clone:start_duration={h:.3f}:stop_mode=clone:stop_duration={d + 1:.3f},trim=duration={d:.3f},setpts=PTS-STARTPTS[s{i}]")
        labels.append(f"[s{i}]")
    fc = ";".join(parts) + f";{''.join(labels)}concat=n={len(segs)}:v=1:a=0[o]"
    dst = os.path.join(ROOT, "assets", "takes", f"{clip_id}.mp4")
    subprocess.run(["ffmpeg", "-v", "error", "-y", "-i", os.path.join(take.dir, "rec.mp4"), "-filter_complex", fc, "-map", "[o]",
                    "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p", "-g", "15", "-an", dst], check=True)
    OUT["clips"][clip_id] = {"src": f"assets/takes/{clip_id}.mp4", "dur": round(sum(x[1] for x in segs), 3), "take": take.name,
                             "segs": [[round(a, 3), round(d, 3), h] for a, d, h in segs]}


def num(take, pat):
    m = re.search(pat, "\n".join("\n".join(r) for _, r in take.scr))
    return m.group(1)


def main():
    os.makedirs(os.path.join(ROOT, "assets", "takes"), exist_ok=True)
    abs_ticks = []

    # ---- race: warm + cold in real time
    w, c = Take("warm"), Take("cold")
    dur = SC["race"]["dur"]
    ew, ec = w.enters()[0], c.enters()[0]
    H = 0.5
    inw, inc = w.typed_end(ew), c.typed_end(ec)
    cut("warm_hook", w, [(inw, dur, H)])
    cut("cold_hook", c, [(inc, dur, H)])
    ready = num(w, r"Windows ready in ([0-9.]+s)")[:-1]
    cold_ready = num(c, r"Windows ready in ([0-9.]+s)")[:-1]
    land = H + w.first(lambda r: "Windows ready in" in r) - inw
    OUT["race"] = {"land_t": round(land, 3), "ready_real_s": float(ready), "timer_t0": round(land - float(ready), 3),
                   "enter_t": round(H + w.sec(ew) - inw, 3), "cold_enter_t": round(H + c.sec(ec) - inc, 3)}
    OUT["numbers"] = {"ready_s": ready, "cold_s": cold_ready}
    abs_ticks.append(SC["race"]["start"] + OUT["race"]["enter_t"])

    # ---- shells: one clip per lane, cropped to that command's block
    s = Take("shells")
    rows = s.final_rows()
    names = ["cmd", "powershell", "pwsh", "gitbash", "wsl"]
    lanes = []
    for i, name in enumerate(names):
        en = s.enters()[i]
        a = s.typed_end(en)
        start = round(0.2 + i * 1.3, 3)
        cut(f"shell_{name}", s, [(a, SC["shells"]["dur"] - start, H)])
        r0 = s.row_of(lambda r: r.startswith(f"❯ microwave exec --shell {name} "))
        r1 = s.row_of(lambda r, r0=r0: r.strip().startswith("exit 0"), None) if False else None
        # the exit row of this block: first 'exit 0' row at or after r0
        r1 = next(k for k in range(r0, len(rows)) if rows[k].strip().startswith("exit 0"))
        ms = re.search(r"exit 0 · (\S+)", rows[r1]).group(1)
        land_t = H + s.first(lambda r: r.strip().startswith("exit 0"), en) - a
        lanes.append({"name": name, "clip": f"shell_{name}", "start": start, "enter_t": round(H + s.sec(en) - a, 3),
                      "t": round(start + land_t, 3), "ms": ms, "crop": [0, round(r0 * RH, 2), 1920, round((r1 - r0 + 1) * RH, 2)]})
        abs_ticks.append(SC["shells"]["start"] + start + H + s.sec(en) - a)
    OUT["shells"] = {"lanes": lanes}

    # ---- term: real desktop frames + Mac clipboard read-back
    t = Take("term")
    en = t.enters()
    clip_en = en[3]
    b1 = t.typed_end(clip_en)
    res = t.first(lambda r: r == "made on Windows, read on the Mac", clip_en)
    b2 = res - 0.3
    seg1 = 0.8
    cut("term_mac", t, [(b1, seg1, 0.5), (b2, 2.6, 0)])
    r0 = t.row_of(lambda r: r.startswith("❯ microwave term type"))
    r1 = t.row_of(lambda r: r == "made on Windows, read on the Mac")
    typed_clip = t.first(lambda r: r.startswith("❯ microwave term clipboard"), 0)
    fr = [json.loads(l) for l in open(os.path.join(t.dir, "desktop", "frames.jsonl"))]
    pick = D["term"]["desk_pick"]
    os.makedirs(os.path.join(ROOT, "assets", "desk"), exist_ok=True)
    frames = []
    for k, idx in enumerate(pick["idx"]):
        f = fr[idx]
        dst = f"assets/desk/{f['file']}"
        shutil.copy(os.path.join(t.dir, "desktop", f["file"]), os.path.join(ROOT, dst))
        frames.append({"file": dst, "t": pick["t"][k], "real_t": round(t.sec(f["ms"]), 2)})
    OUT["term"] = {"frames": frames, "mac_start": D["term"]["switch_t"] + 0.1, "clip_dur": seg1 + 2.6,
                   "lane_t": round(D["term"]["switch_t"] + 0.1 + seg1 + (res - b2), 3),
                   "crop": [0, round((r1 - 1) * RH, 2), 660, round(2 * RH, 2)], "clip": t.final_rows()[r1],
                   "type_enter_t": round(t.sec(en[1]), 2)}
    abs_ticks.append(SC["term"]["start"] + D["term"]["switch_t"] + 0.1 + 0.5 + t.sec(clip_en) - b1)

    # ---- status
    st = Take("status")
    e = st.enters()[0]
    a = st.typed_end(e)
    cut("status", st, [(a, SC["status"]["dur"], H)])
    r_users = st.row_of(lambda r: "USERS" in r)
    agents = re.search(r"(\d+) \(([^)]*)\)", "\n".join(st.final_rows()))
    OUT["status"] = {"agents": agents.group(1), "who": agents.group(2).replace(", ", " · "),
                     "land_t": round(H + st.first(lambda r: "ready" in r, e) - a, 3), "enter_t": round(H + st.sec(e) - a, 3),
                     "vm": re.search(r"(\d+) VM", "\n".join(st.final_rows())).group(1),
                     "crop": [0, 0, 980, round(5 * RH, 2)]}
    abs_ticks.append(SC["status"]["start"] + OUT["status"]["enter_t"])

    # ---- down
    dn = Take("down")
    e0, e1 = dn.enters()
    a0, a1 = dn.typed_end(e0), dn.typed_end(e1)
    s1 = 1.3
    cut("down", dn, [(a0, s1, H), (a1, SC["down"]["dur"] - s1, H)])
    stopped = dn.first(lambda r: "Windows stopped in" in r, e0)
    nq = dn.first(lambda r: r == "no QEMU left", e1)
    ms = re.search(r"Windows stopped in (\d+ms)", "\n".join(dn.final_rows())).group(1)
    OUT["down"] = {"stopped_t": round(H + stopped - a0, 3), "pgrep_t": round(s1 + H + nq - a1, 3), "down_ms": ms,
                   "down_s": f"{int(ms[:-2]) / 1000:.1f}", "crop": [0, 0, 1366, round(6 * RH, 2)]}
    OUT["numbers"].update({"down_s": OUT["down"]["down_s"], "down_ms": ms, "qemu_left": "0"})
    abs_ticks += [SC["down"]["start"] + H + dn.sec(e0) - a0, SC["down"]["start"] + s1 + H + dn.sec(e1) - a1]

    OUT["ticks"] = {"footage": [round(x, 3) for x in sorted(abs_ticks)]}
    with open(os.path.join(ROOT, "assets", "derived.json"), "w") as fh:
        json.dump(OUT, fh, indent=2, ensure_ascii=False)
    print(json.dumps({k: OUT[k] for k in ("race", "numbers", "status", "down", "ticks")}, ensure_ascii=False)[:1500])
    print([(l["name"], l["start"], l["t"], l["ms"]) for l in lanes])
    print(OUT["term"])


if __name__ == "__main__":
    main()
