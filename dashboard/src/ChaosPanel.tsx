import { useEffect, useState } from 'react'

const SHOP_ENDPOINTS = ['GET /products', 'GET /orders', 'POST /cart', 'POST /pay']

type ChaosState = Record<string, { error_rate: number; extra_ms: number; expires_in_s: number }>

// Buttons that break the demo shop on purpose, so you can hear what an incident sounds like.
// Requests go to the Go server's /api/chaos, which forwards them to the shop (rate limited).
export function ChaosPanel() {
  const [chaos, setChaos] = useState<ChaosState>({})
  const [error, setError] = useState<string | null>(null)

  // Ask for the current chaos on load and every 2 seconds, so the panel stays correct
  // when chaos heals by itself or someone else changes it.
  useEffect(() => {
    const load = () =>
      fetch('/api/chaos')
        .then((r) => (r.ok ? r.json() : Promise.reject(r)))
        .then((state: ChaosState) => {
          setChaos(state)
          setError(null)
        })
        .catch(() => setError("Can't reach the demo shop. Is it running?"))
    load()
    const id = setInterval(load, 2000)
    return () => clearInterval(id)
  }, [])

  async function send(path: string) {
    try {
      const res = await fetch(path, { method: 'POST' })
      if (res.status === 429) {
        setError('Too many chaos clicks. Wait a few seconds.')
        return
      }
      if (!res.ok) throw new Error(await res.text())
      setChaos(await res.json())
      setError(null)
    } catch {
      setError("Can't reach the demo shop. Is it running?")
    }
  }

  const set = (endpoint: string, errorRate: number, extraMs: number) =>
    send(`/api/chaos?endpoint=${encodeURIComponent(endpoint)}&error_rate=${errorRate}&extra_ms=${extraMs}`)

  return (
    <section className="panel">
      <h2>Chaos switch</h2>
      <p className="hint">Break the demo shop and listen to what changes. Damage heals by itself.</p>
      {SHOP_ENDPOINTS.map((ep) => {
        const c = chaos[ep]
        return (
          <div className="chaos-row" key={ep}>
            <code>{ep}</code>
            <button onClick={() => set(ep, 0.5, 0)}>Break</button>
            <button onClick={() => set(ep, 0, 500)}>Slow</button>
            <span className="chaos-state">
              {c
                ? `${Math.round(c.error_rate * 100)}% fail, +${c.extra_ms} ms${c.expires_in_s ? `, heals in ${c.expires_in_s}s` : ''}`
                : 'healthy'}
            </span>
          </div>
        )
      })}
      <button className="reset" onClick={() => send('/api/chaos/reset')}>
        Fix everything
      </button>
      {error && <p className="error">{error}</p>}
    </section>
  )
}
