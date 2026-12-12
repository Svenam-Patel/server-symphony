# Server Symphony

Listen to your backend. Server Symphony turns live API traffic into music: every endpoint plays its own instrument, slow responses drop in pitch, errors play out-of-tune notes, and a traffic spike sounds an alarm. You hear an incident before you'd spot it on a graph.

## How it works

```
Demo shop (Go) ──events──► Symphony backend (Go) ──Server-Sent Events──► Dashboard (React + Tone.js)
fake traffic +              250 ms windows → notes,                       instruments, themes,
chaos switch                spike detection                               visualizer, chaos buttons
```

- **Ingest:** apps report each request (endpoint, status, latency) to `POST /ingest`, authenticated with a token.
- **Windows:** a single aggregator goroutine summarizes traffic every 250 ms (count, error rate, p50/p95 latency). A bounded channel gives backpressure: when full, ingest answers 503 instead of eating memory.
- **Composer:** each window becomes notes. Each endpoint gets its own instrument, faster or slower than its baseline means higher or lower pitch, and errors add dissonant notes.
- **Spike detection:** each endpoint learns its normal latency and error rate (moving average and variance) and raises an alert at 3 standard deviations, with a warm-up period and a cooldown.
- **Streaming:** one frame per 250 ms goes to every listener over Server-Sent Events. A slow listener skips frames and is eventually disconnected; it never slows the server or the other listeners.
- **Demo shop:** a fake store with generated customer traffic and a chaos switch (inject errors or latency) that heals itself after 30 seconds.

## Run it

Needs Docker:

```
echo INGEST_TOKEN=change-me-to-something-long > .env
docker compose up -d --build
```

Open http://localhost:8080, click **Start sound**, wait about 10 seconds, then click **Break** on `POST /pay`.

## Security for public deployment

- Token-authenticated ingestion (constant-time comparison)
- The demo shop has no public port; chaos goes through a rate-limited proxy (per-visitor token bucket)
- Chaos heals automatically after 30 seconds
- Listener cap, request size limits, header timeout, non-root containers

## Tech

Go (standard library only), React, TypeScript, Tone.js, Docker Compose.