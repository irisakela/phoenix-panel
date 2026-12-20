// Hiding IP addresses and other sensitive details.
//
// Two options feed this:
//   - "Hide IP addresses", a panel setting (site.features.hide_ips). The API
//     already sends "[hidden]" instead of IPs to users who are not admins;
//     admins still get them, so the UI masks them and lets admins reveal one.
//   - "Hide sensitive info", a per-user preference for streaming or screen
//     sharing. It masks IPs, email addresses and node addresses in the UI.
//
// The preference is remembered on the device too, so a page load masks
// straight away instead of flashing the values until the API answers.
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from './api'
import { useSite } from './site'
import { Copyable } from '../components/ui'

/** What the API sends in place of a value the user may not see. */
export const HIDDEN = '[hidden]'
export const IP_MASK = '•••.•••.•••.•••'
const TEXT_MASK = '••••••••'
const EMAIL_MASK = '••••••@••••••'

const IPV4 = /\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b/g
// Runs that may be IPv6 addresses; isIPv6 keeps only real ones (not 12:30:45).
const IPV6 = /\[[0-9a-fA-F:.]+(?:%\w+)?\]|[0-9a-fA-F]*:[0-9a-fA-F:.]*:[0-9a-fA-F.]*(?:%\w+)?/g

function isIPv6(s: string): boolean {
  s = s.replace(/^\[|\]$/g, '').replace(/%\w+$/, '')
  if (!s.includes(':') || s.split('::').length > 2) return false
  const groups = s.split(':')
  if (groups.length > 8 || groups.length < 3) return false
  const last = groups[groups.length - 1]
  if (last.includes('.')) return /^\d+\.\d+\.\d+\.\d+$/.test(last)
  return groups.every((g) => /^[0-9a-fA-F]{0,4}$/.test(g)) && (s.includes('::') || groups.length === 8)
}

/** Replaces every IP address in s (and the API's "[hidden]") with a mask. */
export function maskIps(s: string): string {
  return s
    .replaceAll(HIDDEN, IP_MASK)
    .replace(IPV4, IP_MASK)
    .replace(IPV6, (m) => (isIPv6(m) ? IP_MASK : m))
}

/** Whether s holds an IP address, or a value the API withheld. */
export function hasIp(s: string): boolean {
  return maskIps(s) !== s
}

// ---- The user's "Hide sensitive info" preference ----

const storageKey = 'phoenix:hide-sensitive'
let pref: boolean | undefined = (() => {
  try {
    const v = localStorage.getItem(storageKey)
    return v === null ? undefined : v === 'true'
  } catch {
    return undefined
  }
})()
let loading: Promise<void> | undefined
const listeners = new Set<(v: boolean) => void>()

function publish(v: boolean) {
  pref = v
  try {
    localStorage.setItem(storageKey, String(v))
  } catch {
    // Private mode: the account setting still applies after loading.
  }
  listeners.forEach((l) => l(v))
}

function load() {
  loading ??= api
    .get<{ data: { hide_sensitive: boolean } }>('/api/phoenix/account/privacy')
    .then((r) => publish(r.data.hide_sensitive))
    .catch(() => publish(pref ?? false))
  return loading
}

/** Saves the user's "Hide sensitive info" preference. */
export async function setHideSensitive(v: boolean): Promise<void> {
  const r = await api.put<{ data: { hide_sensitive: boolean } }>('/api/phoenix/account/privacy', { hide_sensitive: v })
  publish(r.data.hide_sensitive)
}

export interface Privacy {
  /** The panel hides IP addresses from everyone. */
  hideIps: boolean
  /** The user hides IPs, emails and node addresses. Until the preference
   * has loaded on a new device this is true, so nothing flashes. */
  hideSensitive: boolean
}

export function usePrivacy(): Privacy {
  const site = useSite()
  const [v, setV] = useState<boolean | undefined>(pref)
  useEffect(() => {
    listeners.add(setV)
    void load()
    return () => void listeners.delete(setV)
  }, [])
  return { hideIps: !!site?.features.hide_ips, hideSensitive: v ?? true }
}

/** Returns a function that masks the IP addresses in a text when either
 * option is on, for strings such as console lines and titles. */
export function useMaskIps(): (s: string) => string {
  const p = usePrivacy()
  return p.hideIps || p.hideSensitive ? maskIps : (s) => s.replaceAll(HIDDEN, IP_MASK)
}

/** Returns a function that masks an email address when the user hides
 * sensitive info, for plain-text places such as select options. */
export function useMaskEmail(): (s: string) => string {
  const { hideSensitive } = usePrivacy()
  return (s) => (hideSensitive && s ? EMAIL_MASK : s)
}

type Kind = 'ip' | 'host' | 'email'

/**
 * Shows a value that may be sensitive: an IP address or address with a port
 * ("ip"), a node address ("host"), or an email address ("email"). When it
 * must be hidden it shows a mask; clicking the mask reveals the value,
 * unless the API withheld it.
 */
export function Sensitive({ value, kind = 'ip', copy, className = '' }: { value: string; kind?: Kind; copy?: boolean; className?: string }) {
  const { t } = useTranslation()
  const { hideIps, hideSensitive } = usePrivacy()
  const [shown, setShown] = useState(false)
  const withheld = value.includes(HIDDEN)

  let masked: string | null = null
  if (withheld) masked = maskIps(value)
  else if (kind === 'email' && hideSensitive && value) masked = EMAIL_MASK
  else if (kind === 'host' && hideSensitive && value) masked = TEXT_MASK
  else if ((hideIps || hideSensitive) && hasIp(value)) masked = maskIps(value)

  const plain: ReactNode = copy ? <Copyable value={value} /> : <span className={className}>{value}</span>
  if (masked === null) return plain
  if (withheld) {
    return (
      <span className={`select-none ${className}`} title={t('privacy.withheld')}>
        {masked}
      </span>
    )
  }
  if (shown) {
    return (
      <span className="inline-flex min-w-0 items-center gap-1.5">
        {plain}
        <EyeButton label={t('privacy.hide')} onClick={() => setShown(false)} />
      </span>
    )
  }
  return (
    <button
      type="button"
      title={t('privacy.reveal')}
      aria-label={t('privacy.reveal')}
      onClick={(e) => (e.preventDefault(), e.stopPropagation(), setShown(true))}
      className={`inline-flex min-w-0 items-center gap-1.5 select-none hover:text-fg ${className}`}
    >
      <span className="truncate">{masked}</span>
      <EyeIcon />
    </button>
  )
}

function EyeButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      onClick={(e) => (e.preventDefault(), e.stopPropagation(), onClick())}
      className="shrink-0 text-zinc-500 hover:text-fg"
    >
      <EyeIcon off />
    </button>
  )
}

function EyeIcon({ off }: { off?: boolean }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" className="size-3.5 shrink-0 opacity-70" aria-hidden>
      <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z" />
      <circle cx="12" cy="12" r="3" />
      {off && <path d="M3 3l18 18" />}
    </svg>
  )
}
