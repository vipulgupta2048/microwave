# SPEC: microwave launch (storyline A, the wake-up race)

GOAL:    a developer on X sees a real Windows wake in ~10 s on a Mac for an agent, and wants to try it.
OUTPUT:  HyperFrames 1920x1080 authoring; previews render 1280x720 at 30 fps, libx264 -preset veryfast, CRF 23.
TIME:    ~33 s = ~990 frames. 100 BPM: beat 0.6 s = 18 frames, bar 2.4 s = 72 frames. Payoff on bar 11 (24.0 s).
LOOK:    ground #1E1E40 flat (reference film's world, used as the reference uses it: full-bleed terminal art, never a void
         with small floating things). Ink #FFFFFF; dim #9696C8; lines #4A4A86; accent A #FAD000 (the timer and the
         one number per shot); accent B Windows blue #4CC2FF (only on "Windows ready" and the Windows logo glyph);
         pink #FF628C only as the title's 7 px offset shadow.
         Face: JetBrains Mono Nerd Font (assets/fonts): display 800 weight, pixel-block title cells 30 px;
         body 400/700 at 30-36 px. Terminal footage: real recordings, Shades of Purple, at >= 60% of frame width.
         No grain, no vignette, no blur, no glow.
OBJECTS: terminal lanes = box-drawn rectangles (2 px #4A4A86) with a chip label cut into the top border;
         the timer = 7-segment-like JetBrains Mono 800 at 220 px, tabular; Windows desktop = the real QMP
         screendump frames (800x600, scaled 1.6x, nearest-neighbour off), framed by a lane box labelled "windows · real".
MOTION:  enter = power3.out 12 f; move = power2.inOut 15 f; exit = cut (no fades). Lanes land with a 2-frame
         yellow underline flash on the receipt line. Title builds column by column at 1 col / frame.
SHOTS:
  1  0-90 f      HOOK: two lanes side by side, shared timer 00.0 → counts real elapsed. Right lane (warm) lands
                 "⊞ Windows ready in 2.0s" at its real time (real time, no speed-up, both lanes labelled "real time"); left (cold) still booting.
  2  90-150 f    Left lane label flips "cold boot: still going"; right lane pulls to full frame (split → one).
  3  150-222 f   REVEAL: MICROWAVE pixel title builds; sub "real Windows for your agents".
  4  222-438 f   PROOF 1: five lanes (cmd, powershell, pwsh, gitbash, wsl) each run a real `microwave exec` line;
                 each lands with its real ms (cmd 284ms, powershell 1.9s, pwsh 829ms, gitbash 950ms, wsl 409ms); "Zoë 测试" round-trips in each.
  5  438-618 f   PROOF 2: the agent opens a real Windows Terminal; real screendump frames show typed keys;
                 `microwave term clipboard` prints the clipboard back on the Mac lane.
  6  618-720 f   PROOF 3: `microwave status`: 2 agents (exec, exec) on one VM.
  7  720-810 f   PAYOFF: `microwave down` → "Windows stopped in 105ms" then `pgrep -x qemu-system-aarch64 || echo "no QEMU left"` → "no QEMU left". Big "0 QEMU left".
  8  810-876 f   CLAIM: "Ready in 2.0s. Gone in 0.1s." with small bench copy: median up→exec→down round 2.1s over 10 rounds, Low Power Mode, 16 GB Mac; cold boot 15.2s.
  9  876-990 f   END CARD: MICROWAVE mark built, install command typed, repo URL; hold 2.5 s.
BANNED:  glow, particles, gradients, glass cards, three cards in a row, docked logo, fade-up entrances,
         any Windows UI not from a real screendump, any number not from a real take, the words "seamless",
         "supercharge", "in seconds" (use the measured number), "Next:" teasers, a second music track.
QA:      f0 (both lanes + timer readable), f80 (warm lane landed, real number), f200 (title complete),
         f400 (five lanes, all numbers real), f560 (real desktop frame legible), f760 ("0 QEMU left"), f960 (CTA).
