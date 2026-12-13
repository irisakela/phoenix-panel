// The panel's look. Admins choose the colors and the default mode in the
// theme editor (Admin → Settings → Appearance); each user picks light, dark
// or system on their device. index.html applies the mode before the first
// paint and the server writes the colors into the page, so this module only
// keeps both in step afterwards.
import { useEffect, useSyncExternalStore } from 'react'

export type Mode = 'dark' | 'light' | 'system'
export const modes: Mode[] = ['dark', 'light', 'system']

export interface Theme {
  accent: string
  gradient_from: string
  gradient_to: string
  dark_bg: string
  light_bg: string
  default_mode: Mode
  favicon_url: string
}

/** The original Phoenix look (internal/theme.Defaults). */
export const defaultTheme: Theme = {
  accent: '#f97316',
  gradient_from: '#f43f5e',
  gradient_to: '#facc15',
  dark_bg: '#0b0b10',
  light_bg: '#f5f5f7',
  default_mode: 'dark',
  favicon_url: '',
}

export type ThemeColors = Pick<Theme, 'accent' | 'gradient_from' | 'gradient_to' | 'dark_bg' | 'light_bg'>

/** Ready-made color sets for the theme editor. */
export type PresetId = 'phoenix' | 'ocean' | 'forest' | 'amethyst' | 'crimson' | 'graphite'
export const presets: { id: PresetId; colors: ThemeColors }[] = [
  { id: 'phoenix', colors: { accent: '#f97316', gradient_from: '#f43f5e', gradient_to: '#facc15', dark_bg: '#0b0b10', light_bg: '#f5f5f7' } },
  { id: 'ocean', colors: { accent: '#0ea5e9', gradient_from: '#6366f1', gradient_to: '#22d3ee', dark_bg: '#0a0e16', light_bg: '#f3f6fa' } },
  { id: 'forest', colors: { accent: '#22c55e', gradient_from: '#14b8a6', gradient_to: '#a3e635', dark_bg: '#0a100d', light_bg: '#f3f7f4' } },
  { id: 'amethyst', colors: { accent: '#a855f7', gradient_from: '#ec4899', gradient_to: '#818cf8', dark_bg: '#0d0a14', light_bg: '#f6f4fa' } },
  { id: 'crimson', colors: { accent: '#ef4444', gradient_from: '#be123c', gradient_to: '#fb923c', dark_bg: '#110a0b', light_bg: '#faf4f4' } },
  { id: 'graphite', colors: { accent: '#94a3b8', gradient_from: '#64748b', gradient_to: '#e2e8f0', dark_bg: '#0c0d0f', light_bg: '#f4f5f6' } },
]

/** CSS variables for a set of colors (see index.css). */
export function themeVars(c: ThemeColors): Record<string, string> {
  return { '--accent': c.accent, '--grad-from': c.gradient_from, '--grad-to': c.gradient_to, '--bg-dark': c.dark_bg, '--bg-light': c.light_bg }
}

let current: Theme = defaultTheme

/** Applies the panel's colors and favicon to the page. */
export function applyTheme(t: Theme) {
  current = t
  const root = document.documentElement
  for (const [k, v] of Object.entries(themeVars(t))) root.style.setProperty(k, v)
  if (t.favicon_url) {
    let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    if (!link) {
      link = document.createElement('link')
      link.rel = 'icon'
      document.head.appendChild(link)
    }
    link.removeAttribute('type')
    link.href = t.favicon_url
  }
  syncMode()
}

const storageKey = 'phoenix-theme'
const listeners = new Set<() => void>()
const lightQuery = () => window.matchMedia?.('(prefers-color-scheme: light)')

/** The mode this device chose, or the panel default. */
export function getMode(): Mode {
  let m: string | null = null
  try {
    m = localStorage.getItem(storageKey)
  } catch {
    // Storage can be blocked; fall back to the default.
  }
  if (m === 'dark' || m === 'light' || m === 'system') return m
  const meta = document.querySelector<HTMLMetaElement>('meta[name="phoenix-default-theme"]')?.content
  return (modes as string[]).includes(meta ?? '') ? (meta as Mode) : current.default_mode
}

/** Whether a mode shows the light theme right now. */
export function isLight(m: Mode): boolean {
  return m === 'light' || (m === 'system' && !!lightQuery()?.matches)
}

function syncMode() {
  const light = isLight(getMode())
  const root = document.documentElement
  root.classList.toggle('light', light)
  root.classList.toggle('dark', !light)
  const color = getComputedStyle(root).getPropertyValue(light ? '--bg-light' : '--bg-dark').trim()
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', color || (light ? defaultTheme.light_bg : defaultTheme.dark_bg))
  listeners.forEach((l) => l())
}

/** Saves this device's choice and applies it. */
export function setMode(m: Mode) {
  try {
    localStorage.setItem(storageKey, m)
  } catch {
    // Applies for this visit only.
  }
  syncMode()
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => listeners.delete(l)
}

/** The chosen mode, updated when it changes. */
export function useMode(): Mode {
  return useSyncExternalStore(subscribe, getMode)
}

/** Follows the device setting while the mode is "system", and other tabs. */
export function useThemeSync() {
  useEffect(() => {
    const q = lightQuery()
    const onChange = () => syncMode()
    q?.addEventListener('change', onChange)
    const onStorage = (e: StorageEvent) => e.key === storageKey && syncMode()
    window.addEventListener('storage', onStorage)
    return () => {
      q?.removeEventListener('change', onChange)
      window.removeEventListener('storage', onStorage)
    }
  }, [])
}
