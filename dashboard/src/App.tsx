import { useCallback, useEffect, useRef, useState } from 'react'
import * as Tone from 'tone'
import { ChaosPanel } from './ChaosPanel'
import { createBand, THEMES, type Band, type ThemeId } from './themes'
import type { Alert, Beat } from './types'
import { useSymphony } from './useSymphony'
import { VOICE_COLORS, Visualizer } from './Visualizer'

const SYMPHONY_URL = import.meta.env.VITE_SYMPHONY_URL ?? 'http://localhost:8080'
const SHOP_URL = import.meta.env.VITE_SHOP_URL ?? 'http://localhost:9090'
const HISTORY_BEATS = 120 // 30 seconds

type EndpointView = { voice: string; seen: number; alerting: number }

// Card numbers cover the last second (4 beats), so one failed request doesn't read as "100% errors".
function lastSecond(history: Beat[], endpoint: string) {
  let count = 0
  let errors = 0
  let p95 = 0
  for (const beat of history.slice(-4)) {
    const s = beat.window.endpoints[endpoint]
    if (!s) continue
    count += s.count
    errors += s.errors
    p95 = Math.max(p95, s.p95_ms)
  }
  return { count, errorRate: count ? errors / count : 0, p95 }
}
type AlertView = Alert & { at: number }

export default function App() {
  const [soundOn, setSoundOn] = useState(false)
  const [theme, setTheme] = useState<ThemeId>('calm')
  const [volume, setVolume] = useState(-8)
  const [endpoints, setEndpoints] = useState<Record<string, EndpointView>>({})
  const [alerts, setAlerts] = useState<AlertView[]>([])
  const [tick, setTick] = useState(0)

  const band = useRef<Band | null>(null)
  const history = useRef<Beat[]>([])

  // Rebuild the instruments when sound is turned on or the theme changes.
  useEffect(() => {
    if (!soundOn) return
    const b = createBand(theme)
    b.setVolume(volume)
    band.current = b
    return () => {
      band.current = null
      setTimeout(() => b.dispose(), 2000) // let ringing notes finish
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [soundOn, theme])

  useEffect(() => band.current?.setVolume(volume), [volume])

  const onBeat = useCallback((beat: Beat) => {
    // 1. Sound: schedule each note slightly ahead, at its offset inside the beat.
    if (band.current) {
      const start = Tone.now() + 0.1
      for (const n of beat.notes) band.current.play(n, start + n.offset_ms / 1000)
      if (beat.alerts.length) band.current.alarm(start)
    }

    // 2. Visualizer history.
    history.current = [...history.current.slice(-(HISTORY_BEATS - 1)), beat]
    setTick((t) => t + 1)

    // 3. Endpoint cards and alerts.
    const now = Date.now()
    if (beat.window.total > 0 || beat.alerts.length) {
      setEndpoints((prev) => {
        const next = { ...prev }
        for (const name of Object.keys(beat.window.endpoints)) {
          const voice = beat.notes.find((n) => n.endpoint === name && n.voice !== 'glitch')?.voice ?? prev[name]?.voice ?? 'pluck'
          next[name] = { voice, seen: now, alerting: prev[name]?.alerting ?? 0 }
        }
        for (const a of beat.alerts) if (next[a.endpoint]) next[a.endpoint] = { ...next[a.endpoint], alerting: now }
        return next
      })
    }
    if (beat.alerts.length) {
      setAlerts((prev) => [...beat.alerts.map((a) => ({ ...a, at: now })), ...prev].slice(0, 20))
    }
  }, [])

  const status = useSymphony(SYMPHONY_URL, onBeat)

  async function toggleSound() {
    if (!soundOn) await Tone.start() // browsers only allow audio after a click
    setSoundOn((s) => !s)
  }

  const now = Date.now()
  const latestAlert = alerts[0] && now - alerts[0].at < 6000 ? alerts[0] : null

  return (
    <div className="app">
      <header>
        <h1>Server Symphony</h1>
        <span className={`status ${status}`}>{status}</span>
        <div className="controls">
          <button className={soundOn ? 'on' : ''} onClick={toggleSound}>
            {soundOn ? 'Sound on' : 'Start sound'}
          </button>
          <select value={theme} onChange={(e) => setTheme(e.target.value as ThemeId)}>
            {THEMES.map((t) => (
              <option key={t.id} value={t.id}>
                {t.label}
              </option>
            ))}
          </select>
          <label>
            Volume
            <input type="range" min={-40} max={0} value={volume} onChange={(e) => setVolume(Number(e.target.value))} />
          </label>
        </div>
      </header>

      {latestAlert && (
        <div className="alert-banner">
          {latestAlert.kind === 'error_spike'
            ? `${latestAlert.endpoint}: errors jumped to ${Math.round(latestAlert.value * 100)}% (normal ${Math.round(latestAlert.baseline * 100)}%)`
            : `${latestAlert.endpoint}: p95 latency ${Math.round(latestAlert.value)} ms (normal ${Math.round(latestAlert.baseline)} ms)`}
        </div>
      )}

      <Visualizer history={history.current} tick={tick} />

      <main>
        <section className="panel">
          <h2>Endpoints</h2>
          {Object.keys(endpoints).length === 0 && <p className="hint">Waiting for traffic. Start the demo shop.</p>}
          <div className="cards">
            {Object.entries(endpoints)
              .sort(([a], [b]) => a.localeCompare(b))
              .map(([name, e]) => {
                const quiet = now - e.seen > 3000
                const hot = now - e.alerting < 6000
                const stats = lastSecond(history.current, name)
                return (
                  <div key={name} className={`card ${hot ? 'hot' : ''} ${quiet ? 'quiet' : ''}`}>
                    <div className="card-title">
                      <span className="dot" style={{ background: VOICE_COLORS[e.voice] }} />
                      <code>{name}</code>
                      <span className="voice">{e.voice}</span>
                    </div>
                    <div className="metrics">
                      <div>
                        <b>{stats.count}</b>
                        <small>req/s</small>
                      </div>
                      <div>
                        <b>{Math.round(stats.errorRate * 100)}%</b>
                        <small>errors</small>
                      </div>
                      <div>
                        <b>{stats.count ? Math.round(stats.p95) : '-'}</b>
                        <small>p95 ms</small>
                      </div>
                    </div>
                  </div>
                )
              })}
          </div>
        </section>

        <ChaosPanel shopUrl={SHOP_URL} />

        <section className="panel">
          <h2>Alerts</h2>
          {alerts.length === 0 && <p className="hint">No spikes detected yet.</p>}
          <ul className="alerts">
            {alerts.map((a, i) => (
              <li key={i}>
                <time>{new Date(a.at).toLocaleTimeString()}</time> <code>{a.endpoint}</code>{' '}
                {a.kind === 'error_spike' ? `errors ${Math.round(a.value * 100)}%` : `p95 ${Math.round(a.value)} ms`}
              </li>
            ))}
          </ul>
        </section>
      </main>
    </div>
  )
}
