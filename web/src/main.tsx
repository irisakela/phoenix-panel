import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App.tsx'
import { loadExtensions } from './extensions/registry'
import './i18n'
import './index.css'
import { siteConfig } from './lib/recaptcha'
import { applyTheme } from './lib/theme'

loadExtensions()
// The server already wrote the colors into the page; this also covers `npm run dev`.
void siteConfig()
  .then((c) => c.theme && applyTheme(c.theme))
  .catch(() => undefined)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
