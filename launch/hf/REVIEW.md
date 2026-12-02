# microwave launch film: review notes

Source of truth: `tools/build.py` writes `index.html` and `compositions/*.html` from `assets/data.json`. Edit the generator or the data, then run `python3 tools/build.py`. Hand edits to generated files are lost. Not rendered yet (stills only).

## Scenes (30 fps, 100 BPM: beat 18 f, bar 72 f)
| id | frames | what |
| --- | --- | --- |
| race | 0-150 | shared timer, cold vs warm lanes; warm lands "Windows ready in 9.9s"; right lane pulls to one |
| title | 150-222 | MICROWAVE pixel title (1 col/frame), pink 7 px shadow, "reheating" meter fills then "reheated" |
| shells | 222-438 | five lanes cmd/powershell/pwsh/gitbash/wsl, each lands its ms + "Zoë 测试" |
| term | 438-618 | real screendump at 1.6x, then pulls to a side column; Mac lane `term clipboard` + clipboard read-back |
| status | 618-720 | `microwave status` footage + tally: 3 agents, 2 exec, 1 term, 1 VM |
| down | 720-810 | payoff on bar 11 (24.0 s): "0 QEMU left" slam + flash, `down` footage, stopped in 0.1s, pgrep nothing |
| claim | 810-876 | "Ready in 9.9s. Gone in 0.1s." |
| end | 876-990 | MICROWAVE mark, install command typed, repo URL, hold ~2 s |

## Placeholder vs final
Placeholder (all flagged in `data.json`, keys listed in `_placeholder`):
- Every terminal slot (`slots.cold, warm, shells, term, status, down`) plays `assets/takes/placeholder.mp4` (the 4 s rigtest recording, which still shows the old name "dormer status"). The build warns that clips are shorter than their scenes. Real takes need `src`, `in`, `out`, `speed`, `crop` [x,y,w,h in source px].
- Numbers: `numbers.ready_s` 9.9, `numbers.down_s` 0.1, `numbers.qemu_left` 0, `race.ready_real_s` 9.9, `shells.lanes[].ms` (99 each), `status.*` counts, `term.clip` text. None is measured yet.
- Desktop: `desktop.frames` repeat one 800x600 `#0C0C0C` PNG labelled "Windows screendump". Real: the QMP screendump folder, one `{file, t}` per frame.
- Event times (`race.*`, `shells.lanes[].t`, `term.*`, `status.land_t`, `down.*`, `ticks.footage`) are scene-local guesses; set them to the real take's timings.
- Chip/copy words in the code, not data: chip labels, "five shells, one Windows VM", "real Windows for your agents", "real Windows 11 on your Mac · local, free, offline-capable" (from README).

Final: look (navy, JetBrains Mono, box lanes with cut chips, pixel title with pink shadow, yellow and Windows blue accents), scene structure and frame ranges, music bed (`music/bed.wav`, 100 BPM, hit at 24.0 s), sound effects (`sfx/`), end card text.

## Decisions to check
- Hook speed is derived, not 3x: `ready_real_s / (land_t - timer_t0)` = 5.5x with the placeholder. At 3x a 9.9 s real wake would land at 3.3 s, after the 3 s hook and f80 QA frame. The "5.5x" chip updates with the data. Set `slots.warm/cold.speed` to match (the build warns if they differ).
- The timer keeps running after the warm lane lands (it is the shared real clock); the receipt line freezes 9.9.
- Split hook lanes show footage at 880 px (46% of frame), below the 60% floor; the pulled lane is 1144 px (60%). Shell, status, term and down footage are 57-87% wide.
- Footage shown by crop at 1:1, so the real takes must lay their text in the crop windows (tmux panes for `shells`).
- `Zoë 测试` in overlays uses whatever CJK fallback the render machine has; check the render for tofu.
- Windows blue only on "Windows ready" and the Windows glyph (receipt, end line). Pink only as the title shadow.

## Sound
One music bed only (`assets/bed.wav`, bright C add9 / G/B / Am9 / Fmaj7, stop on the last beat of bar 10, hit at 24.0 s). Effects: soft ticks (footage typing, subtitle, install command), pops on lane landings, one riser 21.6-24.0 s. Placed by `build.py` from `data.json`. Not listened to.

## Measured
`npx hyperframes check --json`: 0 errors. Warnings kept: `duplicate_media_discovery_risk` x3 (same clip cropped five/two ways, and one screendump repeated), `line_unread` on the cold-boot chip (a label; the command itself is in the footage).
