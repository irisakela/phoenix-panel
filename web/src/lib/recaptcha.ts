// Invisible reCAPTCHA, used when the panel has it enabled (it is on by
// default in Pterodactyl).

import type { Theme } from './theme'

interface Grecaptcha {
  ready(cb: () => void): void
  render(el: HTMLElement, opts: { sitekey: string; size: 'invisible'; callback: (token: string) => void }): number
  execute(id?: number): void
  reset(id?: number): void
}

declare global {
  interface Window {
    grecaptcha?: Grecaptcha
  }
}

export interface SiteConfig {
  name: string
  logo_url: string
  theme: Theme
  recaptcha: { enabled: boolean; site_key: string }
  sso: { id: string; name: string }[]
  features: {
    server_splitting: boolean
    node_health: boolean
    node_health_users: boolean
    graphs?: boolean
    server_alerts?: boolean
    version_switcher?: boolean
    mod_browser?: boolean
    domains?: boolean
    user_domains?: boolean
    drive?: boolean
    /** The panel hides IP addresses from everyone. */
    hide_ips?: boolean
  }
  /** The public demo account, when the panel runs as the public demo. */
  demo?: { username: string; password: string } | null
}

let config: Promise<SiteConfig> | undefined

export function siteConfig(reload = false): Promise<SiteConfig> {
  if (reload) config = undefined
  config ??= fetch('/api/phoenix/meta', { headers: { Accept: 'application/json' } }).then((r) => r.json())
  return config
}

let script: Promise<void> | undefined

function loadScript(): Promise<void> {
  script ??= new Promise((resolve, reject) => {
    const s = document.createElement('script')
    s.src = 'https://www.google.com/recaptcha/api.js?render=explicit'
    s.async = true
    s.onload = () => window.grecaptcha?.ready(() => resolve())
    s.onerror = () => reject(new Error('reCAPTCHA failed to load'))
    document.head.appendChild(s)
  })
  return script
}

/** Returns a reCAPTCHA token, or undefined when reCAPTCHA is disabled. */
export async function recaptchaToken(): Promise<string | undefined> {
  const cfg = await siteConfig()
  if (!cfg.recaptcha?.enabled) return undefined
  await loadScript()
  return new Promise((resolve) => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const id = window.grecaptcha!.render(el, {
      sitekey: cfg.recaptcha.site_key,
      size: 'invisible',
      callback: (token) => {
        resolve(token)
        el.remove()
      },
    })
    window.grecaptcha!.execute(id)
  })
}
