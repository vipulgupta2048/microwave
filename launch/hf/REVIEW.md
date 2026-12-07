# microwave launch film: review notes

Pipeline: `python3 tools/derive.py` reads the real takes (launch/rec/takes/<name>/: rec.mp4, screens.jsonl, events.jsonl, rec.t0.json, term/desktop/) and writes `assets/derived.json`, the cut clips `assets/takes/*.mp4` and the chosen screendumps `assets/desk/`. `python3 tools/build.py` merges derived.json over `assets/data.json` and writes `index.html` + `compositions/*.html`. No placeholders remain: every footage time, crop and on-screen number is derived from the takes.

## Scenes (30 fps)
race 0-150 | title 150-222 | shells 222-438 | term 438-618 | status 618-720 | down 720-810 (payoff at 24.0 s) | claim 810-876 | end 876-990

## Real numbers (from the takes)
warm up "Windows ready in 2.0s"; cold up --cold "Windows ready in 15.2s"; exec: cmd 284ms, powershell 1.9s, pwsh 829ms, gitbash 950ms, wsl 409ms; status 2 agents (exec, exec); down "Windows stopped in 105ms" (claim says 0.1s), "no QEMU left". Bench (from the brief, not a take): median 2.1s up->exec->down, 10 rounds, Low Power Mode, 16 GB Mac (in data.json claim.bench).

## Honest cuts to know about
- Hook plays in real time (no speed-up). The 0.5 s the typed command sits before Enter is a held first frame (the take's last typed frame); everything after is real time. Timer starts at the derived landing time minus 2.0 s.
- Shells were recorded one after another in one terminal; each lane is its own cut of that take, staggered 1.3 s, each landing at its real exec time (not simultaneous in reality).
- Term: the take waits ~25 s for Windows Terminal to open and 11 s for the clipboard; the film cuts those waits. Desktop frames are real screendumps (index list in data.json term.desk_pick, real timestamps in derived.json) shown at compressed times; QMP frames are about one per 2.6 s, so only six are used. The Mac clipboard lane is two cuts (typed command, then the printed result).
- Down: two cuts (down, then pgrep after its slow typing).
- Footage shown at 0.73-1.2x of source, so terminal text is about 24-40 px; shell lanes about 26 px. Below the 28 px floor for the hook and shells footage.
- Cold boot catch-up (15.2s) is shown as small copy on the claim, not as a lane.
- Footage glyph for the Windows logo in the terminal recordings renders as a box in the font used by the recorder; the overlay glyphs use Nerd Font.

## Sound
One bed (bright, 100 BPM, hit at 24.0 s), soft ticks at each Enter plus subtitle and install typing, pops on lane landings, one riser 21.6-24.0 s. Not listened to.

## Check
`npx hyperframes check --json`: 0 errors. Warnings: duplicate media (same clip cropped), `line_unread` on the cold-boot chip and the claim's small bench copy (2.2 s scene).

## Render status
Not rendered: the render step was blocked by the permission classifier, see the hand-off note.
