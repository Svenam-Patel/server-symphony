import * as Tone from 'tone'
import type { Note } from './types'

// A theme decides what the server's abstract notes sound like.
// The backend only says "bell, pitch 72, loudness 0.6"; everything audible lives here.

export type ThemeId = 'calm' | 'chiptune' | 'dreamy'

export const THEMES: { id: ThemeId; label: string }[] = [
  { id: 'calm', label: 'Calm' },
  { id: 'chiptune', label: '8-bit' },
  { id: 'dreamy', label: 'Dreamy' },
]

export interface Band {
  play(note: Note, time: number): void
  alarm(time: number): void
  setVolume(db: number): void
  dispose(): void
}

type Instrument = {
  triggerAttackRelease(note: Tone.Unit.Frequency, duration: Tone.Unit.Time, time?: Tone.Unit.Time, velocity?: number): unknown
  dispose(): unknown
}

function polySynth(options: Tone.SynthOptions | object, output: Tone.ToneAudioNode, volume = 0) {
  const p = new Tone.PolySynth(Tone.Synth, options as Partial<Tone.SynthOptions>)
  p.maxPolyphony = 32
  p.volume.value = volume
  return p.connect(output)
}

function fmBell(output: Tone.ToneAudioNode, volume = 0) {
  const p = new Tone.PolySynth(Tone.FMSynth, {
    harmonicity: 3.01,
    modulationIndex: 8,
    envelope: { attack: 0.001, decay: 0.6, sustain: 0, release: 0.8 },
  })
  p.maxPolyphony = 32
  p.volume.value = volume
  return p.connect(output)
}

function amPad(output: Tone.ToneAudioNode, volume = 0) {
  const p = new Tone.PolySynth(Tone.AMSynth, {
    envelope: { attack: 0.08, decay: 0.4, sustain: 0.4, release: 1.6 },
  })
  p.maxPolyphony = 32
  p.volume.value = volume
  return p.connect(output)
}

export function createBand(theme: ThemeId): Band {
  const master = new Tone.Volume(-8).toDestination()
  const nodes: { dispose(): unknown }[] = [master]
  const track = <T extends { dispose(): unknown }>(n: T) => (nodes.push(n), n)

  let voices: Record<string, Instrument>
  let duration: Record<string, number>
  let alarmSynth: Instrument

  if (theme === 'chiptune') {
    const square = (type: string, vol: number) =>
      track(polySynth({ oscillator: { type }, envelope: { attack: 0.001, decay: 0.12, sustain: 0.1, release: 0.05 } }, master, vol))
    const crusher = track(new Tone.BitCrusher(4).connect(master))
    voices = {
      bass: square('triangle', -2),
      pluck: square('square', -10),
      bell: square('pulse', -12),
      marimba: square('square', -12),
      glitch: track(polySynth({ oscillator: { type: 'sawtooth' }, envelope: { attack: 0.001, decay: 0.08, sustain: 0, release: 0.02 } }, crusher, -8)),
    }
    duration = { bass: 0.15, pluck: 0.08, bell: 0.08, marimba: 0.08, glitch: 0.08 }
    alarmSynth = square('square', -4)
  } else if (theme === 'dreamy') {
    const reverb = track(new Tone.Reverb({ decay: 6, wet: 0.55 }).connect(master))
    const delay = track(new Tone.FeedbackDelay({ delayTime: '8n', feedback: 0.35, wet: 0.3 }).connect(reverb))
    voices = {
      bass: track(amPad(reverb, -4)),
      pluck: track(polySynth({ oscillator: { type: 'sine' }, envelope: { attack: 0.02, decay: 0.5, sustain: 0.2, release: 1.2 } }, delay, -8)),
      bell: track(fmBell(delay, -14)),
      marimba: track(amPad(delay, -10)),
      glitch: track(polySynth({ oscillator: { type: 'sawtooth' }, envelope: { attack: 0.01, decay: 0.3, sustain: 0, release: 0.3 } }, reverb, -12)),
    }
    duration = { bass: 0.8, pluck: 0.5, bell: 0.6, marimba: 0.6, glitch: 0.3 }
    alarmSynth = track(polySynth({ oscillator: { type: 'triangle' } }, reverb, -4))
  } else {
    // calm (default)
    const reverb = track(new Tone.Reverb({ decay: 2.5, wet: 0.3 }).connect(master))
    const grit = track(new Tone.Distortion(0.5).connect(reverb))
    voices = {
      bass: track(polySynth({ oscillator: { type: 'triangle' }, envelope: { attack: 0.01, decay: 0.3, sustain: 0.2, release: 0.4 } }, reverb, 0)),
      pluck: track(polySynth({ oscillator: { type: 'sine' }, envelope: { attack: 0.002, decay: 0.2, sustain: 0, release: 0.2 } }, reverb, -6)),
      bell: track(fmBell(reverb, -14)),
      marimba: track(polySynth({ oscillator: { type: 'sine' }, envelope: { attack: 0.001, decay: 0.25, sustain: 0, release: 0.15 } }, reverb, -4)),
      glitch: track(polySynth({ oscillator: { type: 'sawtooth' }, envelope: { attack: 0.002, decay: 0.15, sustain: 0, release: 0.1 } }, grit, -14)),
    }
    duration = { bass: 0.35, pluck: 0.2, bell: 0.4, marimba: 0.2, glitch: 0.15 }
    alarmSynth = track(polySynth({ oscillator: { type: 'square' } }, reverb, -10))
  }

  return {
    play(note, time) {
      const inst = voices[note.voice] ?? voices.pluck
      const freq = Tone.Frequency(note.midi, 'midi').toFrequency()
      inst.triggerAttackRelease(freq, duration[note.voice] ?? 0.2, time, note.velocity)
    },
    alarm(time) {
      // A descending tritone, twice: the classic "something is wrong" interval.
      alarmSynth.triggerAttackRelease('A5', 0.12, time, 0.8)
      alarmSynth.triggerAttackRelease('D#5', 0.2, time + 0.14, 0.8)
      alarmSynth.triggerAttackRelease('A5', 0.12, time + 0.4, 0.8)
      alarmSynth.triggerAttackRelease('D#5', 0.2, time + 0.54, 0.8)
    },
    setVolume(db) {
      master.volume.rampTo(db, 0.1)
    },
    dispose() {
      nodes.forEach((n) => n.dispose())
    },
  }
}
