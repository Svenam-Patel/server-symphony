import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// In development, Vite forwards API calls to the Go server, so the browser only ever
// talks to one origin (same as production, where Go serves the built dashboard).
const backend = 'http://localhost:8080'

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/stream': backend,
      '/health': backend,
      '/api': backend,
    },
  },
})
