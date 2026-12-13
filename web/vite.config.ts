import { readdirSync } from 'node:fs'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, type Plugin } from 'vite'

// Writes dist/languages.json with the locale folders in src/locales, so the
// Go backend accepts every language the frontend ships (users.language and
// the panel's default language) without a code change.
function languages(): Plugin {
  return {
    name: 'phoenix-languages',
    generateBundle() {
      const dir = new URL('./src/locales', import.meta.url)
      const codes = readdirSync(dir, { withFileTypes: true })
        .filter((d) => d.isDirectory())
        .map((d) => d.name)
        .sort()
      this.emitFile({ type: 'asset', fileName: 'languages.json', source: JSON.stringify(codes) })
    },
  }
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss(), languages()],
  server: {
    // During development the Go backend runs on :8080.
    proxy: {
      '/api': { target: 'http://localhost:8080', ws: true },
    },
  },
})
