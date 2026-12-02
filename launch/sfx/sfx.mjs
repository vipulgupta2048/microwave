// Original sound effects for the microwave launch, synthesized and deterministic (seeded):
// tick-1..3 soft key ticks, pop-1..2 soft pops, riser.wav (2.4 s noise riser into the payoff).
// Writes the WAV files next to this script; copy them to hf/assets/sfx/.
import {writeFileSync} from 'node:fs';

const SR = 44_100;
let seed = 7;
const rand = () => ((seed = (seed * 1664525 + 1013904223) >>> 0) / 2 ** 32);

function wav(name, f32) {
	const n = f32.length;
	const buf = Buffer.alloc(44 + n * 2);
	buf.write('RIFF', 0); buf.writeUInt32LE(36 + n * 2, 4); buf.write('WAVEfmt ', 8); buf.writeUInt32LE(16, 16);
	buf.writeUInt16LE(1, 20); buf.writeUInt16LE(1, 22); buf.writeUInt32LE(SR, 24); buf.writeUInt32LE(SR * 2, 28);
	buf.writeUInt16LE(2, 32); buf.writeUInt16LE(16, 34); buf.write('data', 36); buf.writeUInt32LE(n * 2, 40);
	for (let i = 0; i < n; i++) buf.writeInt16LE(Math.round(Math.max(-1, Math.min(1, f32[i])) * 32767), 44 + i * 2);
	writeFileSync(new URL(`./${name}.wav`, import.meta.url), buf);
}

// Soft tick: a 20 ms band-passed noise click plus a short low thump, three pitches.
[1900, 2300, 1600].forEach((f0, k) => {
	const n = Math.round(0.06 * SR);
	const out = new Float32Array(n);
	let lp = 0;
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		lp += ((rand() * 2 - 1) - lp) * 0.45;
		const click = lp * Math.exp(-t * 160);
		const body = Math.sin(2 * Math.PI * (f0 * 0.12) * t) * Math.exp(-t * 90);
		out[i] = (click * 0.55 + body * 0.5) * 0.7;
	}
	wav(`tick-${k + 1}`, out);
});

// Soft pop: a sine with a fast pitch drop and a short body.
[[520, 210], [610, 250]].forEach(([a, b], k) => {
	const n = Math.round(0.14 * SR);
	const out = new Float32Array(n);
	let ph = 0;
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		ph += (2 * Math.PI * (b + (a - b) * Math.exp(-t * 38))) / SR;
		out[i] = Math.sin(ph) * Math.min(1, t / 0.003) * Math.exp(-t * 26) * 0.6;
	}
	wav(`pop-${k + 1}`, out);
});

// Riser: high-passed noise whose brightness and level climb for 2.4 s, then a hard stop (the bed hits there).
{
	const len = 2.4;
	const n = Math.round(len * SR);
	const out = new Float32Array(n);
	let lp = 0, prev = 0;
	for (let i = 0; i < n; i++) {
		const u = i / n;
		const w = rand() * 2 - 1;
		const hp = w - prev;
		prev = w;
		lp += ((u < 0.5 ? w : hp) - lp) * (0.08 + 0.7 * u);
		out[i] = lp * u ** 2.2 * 0.55 * (i > n - 40 ? (n - i) / 40 : 1);
	}
	wav('riser', out);
}
console.log('sfx written');
