// Shapes of the data the Go backend streams (see backend/composer.go).

export type EndpointStats = {
  count: number
  errors: number
  error_rate: number
  p50_ms: number
  p95_ms: number
  max_ms: number
}

export type Window = {
  start: string
  end: string
  total: number
  endpoints: Record<string, EndpointStats>
}

export type Note = {
  endpoint: string
  voice: string // bass | pluck | bell | marimba | glitch
  midi: number
  velocity: number
  offset_ms: number
}

export type Alert = {
  endpoint: string
  kind: 'latency_spike' | 'error_spike'
  value: number
  baseline: number
}

export type Beat = { window: Window; notes: Note[]; alerts: Alert[] }

export type Frame = { type: 'beat'; data: Beat }
