import { useEffect, useRef, useState } from 'react'
import type { Beat, Frame } from './types'

export type Status = 'connecting' | 'live' | 'offline'

// Connects to the backend's Server-Sent Events stream and calls onBeat every 250 ms.
// The browser reconnects on its own if the backend restarts.
export function useSymphony(baseUrl: string, onBeat: (beat: Beat) => void): Status {
  const [status, setStatus] = useState<Status>('connecting')
  const callback = useRef(onBeat)

  useEffect(() => {
    callback.current = onBeat
  })

  useEffect(() => {
    const es = new EventSource(`${baseUrl}/stream`)
    es.onopen = () => setStatus('live')
    es.onerror = () => setStatus(es.readyState === EventSource.CLOSED ? 'offline' : 'connecting')
    es.onmessage = (e) => {
      const frame = JSON.parse(e.data) as Frame
      if (frame.type === 'beat') callback.current(frame.data)
    }
    return () => es.close()
  }, [baseUrl])

  return status
}
