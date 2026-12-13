// The panel's public settings (/api/phoenix/meta): its name and logo,
// enabled sign-in providers and optional features.
import { useEffect, useState } from 'react'
import { siteConfig, type SiteConfig } from './recaptcha'

let cached: SiteConfig | undefined
const listeners = new Set<(c: SiteConfig) => void>()

/** Returns the site config once loaded (undefined until then). */
export function useSite(): SiteConfig | undefined {
  const [site, setSite] = useState<SiteConfig | undefined>(cached)
  useEffect(() => {
    listeners.add(setSite)
    let live = true
    if (!cached) {
      siteConfig()
        .then((c) => {
          cached = c
          if (live) setSite(c)
        })
        .catch(() => undefined)
    }
    return () => {
      live = false
      listeners.delete(setSite)
    }
  }, [])
  return site
}

/** Reloads the site config after an admin changed it. */
export async function refreshSite(): Promise<SiteConfig> {
  const c = await siteConfig(true)
  cached = c
  listeners.forEach((l) => l(c))
  return c
}

/** Keeps the browser tab title in line with the panel name. */
export function useDocumentTitle(fallback: string) {
  const site = useSite()
  const name = site?.name || fallback
  useEffect(() => {
    document.title = name
  }, [name])
  return name
}
