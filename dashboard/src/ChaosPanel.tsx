import { useEffect, useState } from 'react'

const SHOP_ENDPOINTS = ['GET /products', 'GET /orders', 'POST /cart', 'POST /pay']

type ChaosState = Record<string, { error_rate: number; extra_ms: number }>

// Buttons that break the demo shop on purpose, so you can hear what an incident sounds like.
export function ChaosPanel({ shopUrl }: { shopUrl: string }) {
  const [chaos, setChaos] = useState<ChaosState>({})
  const [error, setError] = useState<string | null>(null)

  // Ask the shop for its current chaos settings on load and every 2 seconds,
  // so the panel is correct even if chaos was changed from somewhere else.
  useEffect(() => {
    const load = () =>
      fetch(`${shopUrl}/chaos`)
        .then((r) => r.json())
        .then((state: ChaosState) => {
          setChaos(state)
          setError(null)
        })
        .catch(() => setError(`Can't reach the demo shop at ${shopUrl}. Is it running?`))
    load()
    const id = setInterval(load, 2000)
    return () => clearInterval(id)
  }, [shopUrl])

  async function send(path: string) {
    try {
      const res = await fetch(`${shopUrl}${path}`, { method: 'POST' })
      if (!res.ok) throw new Error(await res.text())
      setChaos(await res.json())
      setError(null)
    } catch {
      setError(`Can't reach the demo shop at ${shopUrl}. Is it running?`)
    }
  }

  const set = (endpoint: string, errorRate: number, extraMs: number) =>
    send(`/chaos?endpoint=${encodeURIComponent(endpoint)}&error_rate=${errorRate}&extra_ms=${extraMs}`)

  return (
    <section className="panel">
      <h2>Chaos switch</h2>
      <p className="hint">Break the demo shop and listen to what changes.</p>
      {SHOP_ENDPOINTS.map((ep) => {
        const c = chaos[ep]
        return (
          <div className="chaos-row" key={ep}>
            <code>{ep}</code>
            <button onClick={() => set(ep, 0.5, 0)}>Break</button>
            <button onClick={() => set(ep, 0, 500)}>Slow</button>
            <span className="chaos-state">
              {c && (c.error_rate > 0 || c.extra_ms > 0)
                ? `${Math.round(c.error_rate * 100)}% fail, +${c.extra_ms} ms`
                : 'healthy'}
            </span>
          </div>
        )
      })}
      <button className="reset" onClick={() => send('/chaos/reset')}>
        Fix everything
      </button>
      {error && <p className="error">{error}</p>}
    </section>
  )
}