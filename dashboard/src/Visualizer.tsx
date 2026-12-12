import { useEffect, useRef } from 'react'
import type { Beat } from './types'

export const VOICE_COLORS: Record<string, string> = {
  bass: '#7aa2f7',
  pluck: '#9ece6a',
  bell: '#e0af68',
  marimba: '#bb9af7',
  glitch: '#f7768e',
}

const MIN_MIDI = 34
const MAX_MIDI = 92

// A scrolling picture of the music: one column per 250 ms beat, newest on the right.
// Each dot is a note (height = pitch, size = loudness); red columns are alerts.
export function Visualizer({ history, tick }: { history: Beat[]; tick: number }) {
  const canvas = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const el = canvas.current
    if (!el) return
    const dpr = window.devicePixelRatio || 1
    const w = el.clientWidth
    const h = el.clientHeight
    if (el.width !== w * dpr || el.height !== h * dpr) {
      el.width = w * dpr
      el.height = h * dpr
    }
    const ctx = el.getContext('2d')!
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, w, h)

    const col = w / 120 // 120 beats = 30 seconds on screen
    history.forEach((beat, i) => {
      const x = w - (history.length - i) * col
      if (beat.alerts.length) {
        ctx.fillStyle = 'rgba(247, 118, 142, 0.25)'
        ctx.fillRect(x, 0, col, h)
      }
      for (const n of beat.notes) {
        const y = h - ((n.midi - MIN_MIDI) / (MAX_MIDI - MIN_MIDI)) * (h - 16) - 8
        const nx = x + (n.offset_ms / 250) * col
        ctx.fillStyle = VOICE_COLORS[n.voice] ?? '#c0caf5'
        ctx.globalAlpha = 0.35 + 0.65 * n.velocity
        ctx.beginPath()
        ctx.arc(nx, y, 2 + 4 * n.velocity, 0, Math.PI * 2)
        ctx.fill()
      }
      ctx.globalAlpha = 1
    })
  }, [history, tick])

  return <canvas ref={canvas} className="visualizer" />
}
