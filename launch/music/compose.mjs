// An original bright bed for the microwave launch: 100 bpm (beat 0.6 s, bar 2.4 s), a plucky synth over
// C add9, G/B, Am9, Fmaj7 (I V vi IV), soft clap and hats, round bass, shimmer pad. The last beat of bar 10
// drops out, then the hit lands on bar 11 (24.0 s, the payoff) and the groove carries to the end card.
// Deterministic (seeded). Writes bed.wav and bed.json. Adapted from the clacketier bed generator.
import {writeFileSync} from 'node:fs';

const SR = 44_100;
const BPM = 100;
const BEAT = 60 / BPM;
const BAR = BEAT * 4;
const HIT_BAR = 10; // zero-based: the 11th bar starts at 24.0 s
const HIT = HIT_BAR * BAR;
const LENGTH = 34;
const N = Math.ceil(LENGTH * SR);
const L = new Float32Array(N);
const R = new Float32Array(N);

let seed = 20261203;
const rand = () => ((seed = (seed * 1664525 + 1013904223) >>> 0) / 2 ** 32);
const midiHz = m => 440 * 2 ** ((m - 69) / 12);

function add(buf, at, samples, gain = 1) {
	const start = Math.round(at * SR);
	for (let i = 0; i < samples.length; i++) {
		const j = start + i;
		if (j >= 0 && j < N) buf[j] += samples[i] * gain;
	}
}
const both = (at, s, g = 1, pan = 0) => {
	add(L, at, s, g * Math.min(1, 1 - pan));
	add(R, at, s, g * Math.min(1, 1 + pan));
};

// Pluck: two detuned saws through a falling low-pass, fast decay.
function pluck(m, dur, vel) {
	const f = midiHz(m);
	const n = Math.round((dur + 0.3) * SR);
	const out = new Float32Array(n);
	let lp = 0;
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		const saw = (2 * ((f * t) % 1) - 1) + (2 * ((f * 1.004 * t) % 1) - 1);
		const env = Math.min(1, t / 0.004) * Math.exp(-t * 5.5) * (t > dur ? Math.exp(-(t - dur) * 20) : 1);
		const k = 0.06 + 0.5 * Math.exp(-t * 12);
		lp += (saw * 0.5 - lp) * k;
		out[i] = lp * env * vel;
	}
	return out;
}

// Pad: soft sine stack, slow attack, for the chord bed.
function pad(m, dur, vel) {
	const f = midiHz(m);
	const n = Math.round((dur + 0.6) * SR);
	const out = new Float32Array(n);
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		const env = Math.min(1, t / 0.25) * (t > dur ? Math.exp(-(t - dur) * 7) : 1);
		out[i] = (Math.sin(2 * Math.PI * f * t) + 0.35 * Math.sin(4 * Math.PI * f * 1.002 * t)) * env * vel;
	}
	return out;
}

function kick(vel = 1) {
	const n = Math.round(0.4 * SR);
	const out = new Float32Array(n);
	let ph = 0;
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		ph += (2 * Math.PI * (48 + 90 * Math.exp(-t * 30))) / SR;
		out[i] = Math.tanh(1.5 * Math.sin(ph) * Math.exp(-t * 8)) * vel;
	}
	return out;
}

function noiseHit(dur, decay, hp, vel) {
	const n = Math.round(dur * SR);
	const out = new Float32Array(n);
	let prev = 0, lp = 0;
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		const w = rand() * 2 - 1;
		const high = w - prev;
		prev = w;
		lp += ((hp ? high : w) - lp) * 0.55;
		out[i] = lp * Math.exp(-t * decay) * vel;
	}
	return out;
}

const clap = vel => {
	const s = noiseHit(0.22, 22, false, 0.5 * vel);
	for (let k = 1; k < 3; k++) { // two quick flams before the body
		const f = noiseHit(0.03, 90, false, 0.4 * vel);
		for (let i = 0; i < f.length; i++) s[i] += f[i];
	}
	return s;
};

function bass(m, dur, vel = 1) {
	const f = midiHz(m);
	const n = Math.round((dur + 0.1) * SR);
	const out = new Float32Array(n);
	for (let i = 0; i < n; i++) {
		const t = i / SR;
		const env = Math.min(1, t / 0.006) * (t > dur ? Math.exp(-(t - dur) * 35) : Math.exp(-t * 1.6));
		out[i] = Math.tanh(1.4 * (Math.sin(2 * Math.PI * f * t) + 0.22 * Math.sin(4 * Math.PI * f * t))) * env * vel;
	}
	return out;
}

const CHORDS = [
	{bass: 36, notes: [60, 64, 67, 74], arp: [72, 76, 79, 76, 74, 76, 79, 83]}, // Cadd9
	{bass: 31, notes: [59, 62, 67, 74], arp: [71, 74, 79, 74, 71, 74, 79, 86]}, // G/B
	{bass: 33, notes: [57, 60, 64, 71], arp: [69, 72, 76, 72, 71, 72, 76, 81]}, // Am9
	{bass: 29, notes: [57, 60, 64, 69], arp: [69, 72, 77, 72, 69, 72, 76, 77]}, // Fmaj7
];

for (let bar = 0; bar < 14; bar++) {
	const t0 = bar * BAR;
	if (bar === HIT_BAR) continue; // the hit block below plays this bar's downbeat
	const chord = CHORDS[bar % 4];
	const stop = bar === HIT_BAR - 1; // the last beat drops out into the hit
	const end = stop ? 3 * BEAT - 0.04 : BAR * 0.99;
	chord.notes.forEach((m, k) => both(t0 + k * 0.008, pad(m, end, 0.11), 1, k % 2 ? 0.3 : -0.3));
	const full = bar >= 2;
	const arpVel = bar >= 4 ? 0.2 : 0.12;
	for (let e = 0; e < (stop ? 6 : 8); e++)
		both(t0 + e * (BEAT / 2), pluck(chord.arp[e], BEAT * 0.45, arpVel), 0.5, e % 2 ? 0.3 : -0.3);
	if (!full) continue;
	both(t0, kick(1), 0.5);
	both(t0 + 2 * BEAT, kick(0.9), 0.46);
	if (!stop) both(t0 + 3.5 * BEAT, kick(0.6), 0.3);
	both(t0 + BEAT, clap(0.9), 0.3, 0.1);
	if (!stop) both(t0 + 3 * BEAT, clap(0.9), 0.3, 0.1);
	for (let e = 0; e < (stop ? 6 : 8); e++)
		both(t0 + e * (BEAT / 2) + BEAT / 4, noiseHit(0.04, 110, true, e % 2 ? 0.5 : 0.8), 0.07, -0.2);
	both(t0, bass(chord.bass, BEAT * 1.5), 0.3);
	both(t0 + 2 * BEAT, bass(chord.bass + 12, BEAT * 0.8), 0.22);
	if (!stop) both(t0 + 3.5 * BEAT, bass(chord.bass + 7, BEAT * 0.4), 0.2);
}
// After the hit the groove continues on the same four chords (bars 11-13 use CHORDS[bar % 4], above).

// The hit: kick, full Cadd9 with the top note, a bright pluck run, a crash of noise, a beat-synced ring-out.
const hit = new Float32Array(Math.round(4 * SR));
const mixIn = (s, g, at = 0) => { for (let i = 0; i < s.length && i + at < hit.length; i++) hit[i + at] += s[i] * g; };
mixIn(kick(1.1), 0.6);
mixIn(bass(36, 2.2), 0.34);
for (const m of [60, 64, 67, 72, 76, 79]) mixIn(pad(m, 2.0, 0.22), 1);
for (const m of [72, 76, 79, 84]) mixIn(pluck(m, 1.2, 0.5), 0.35);
mixIn(noiseHit(1.4, 3, true, 0.5), 0.07);
for (let i = 0; i < hit.length; i++) hit[i] *= i / SR < 2.2 ? 1 : Math.exp(-(i / SR - 2.2) * 1.4);
both(HIT, hit, 1);
for (let k = 1; k <= 3; k++) both(HIT + k * BEAT * 0.75, hit.subarray(0, Math.round(1.0 * SR)), 0.22 * 0.55 ** k, k % 2 ? 0.5 : -0.5);

// Soft master: gentle saturation, fade in over 0.8 s, fade out over the last 1.5 s, peak at -3 dBFS.
let peak = 0;
for (let i = 0; i < N; i++) {
	const t = i / SR;
	const fade = Math.min(1, t / 0.8) * (t > LENGTH - 1.5 ? Math.max(0, (LENGTH - t) / 1.5) : 1);
	L[i] = Math.tanh(L[i] * 1.2) * fade;
	R[i] = Math.tanh(R[i] * 1.2) * fade;
	peak = Math.max(peak, Math.abs(L[i]), Math.abs(R[i]));
}
const gain = 0.707 / peak;
const buf = Buffer.alloc(44 + N * 4);
buf.write('RIFF', 0); buf.writeUInt32LE(36 + N * 4, 4); buf.write('WAVEfmt ', 8);
buf.writeUInt32LE(16, 16); buf.writeUInt16LE(1, 20); buf.writeUInt16LE(2, 22); buf.writeUInt32LE(SR, 24);
buf.writeUInt32LE(SR * 4, 28); buf.writeUInt16LE(4, 32); buf.writeUInt16LE(16, 34); buf.write('data', 36); buf.writeUInt32LE(N * 4, 40);
for (let i = 0; i < N; i++) {
	buf.writeInt16LE(Math.round(L[i] * gain * 32767), 44 + i * 4);
	buf.writeInt16LE(Math.round(R[i] * gain * 32767), 46 + i * 4);
}
writeFileSync(new URL('./bed.wav', import.meta.url), buf);
console.log(`bed.wav: ${LENGTH.toFixed(2)} s, beat ${BEAT.toFixed(4)} s, hit at ${HIT.toFixed(3)} s`);
writeFileSync(new URL('./bed.json', import.meta.url), JSON.stringify({hit: HIT, beat: BEAT, bar: BAR, bpm: BPM}));
