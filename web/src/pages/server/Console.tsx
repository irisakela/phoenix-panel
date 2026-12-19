import { useEffect, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { stateTone } from '../../components/ServerCard'
import { Badge, Button, Modal } from '../../components/ui'
import type { Segment } from '../../lib/ansi'
import { bytes, uptime } from '../../lib/format'
import { Sensitive, useMaskIps } from '../../lib/privacy'
import { useServer } from './context'
import { Slot } from '../../extensions/Slot'
import { ConsoleGraphs } from './ConsoleGraphs'
import { useConsole, useCommandHistory } from './useConsole'

const url = /\bhttps?:\/\/[^\s<>"']+[^\s<>"'.,;:!?)\]]/g

/** Renders a parsed line, with links that open in a new tab. mask hides
 * IP addresses when the panel or the user asks for it. */
function LineView({ segments, mask }: { segments: Segment[]; mask: (s: string) => string }) {
  if (segments.length === 0) return <div>{' '}</div>
  return (
    <div>
      {segments.map((seg, i) => {
        let fg = seg.fg
        let bg = seg.bg
        if (seg.inverse) [fg, bg] = [bg ?? '#0b0b10', fg ?? '#d4d4d8']
        const style = {
          color: fg,
          backgroundColor: bg,
          fontWeight: seg.bold ? 700 : undefined,
          opacity: seg.dim ? 0.6 : undefined,
          fontStyle: seg.italic ? 'italic' : undefined,
          textDecoration: [seg.underline && 'underline', seg.strike && 'line-through'].filter(Boolean).join(' ') || undefined,
        }
        const parts: ReactNode[] = []
        let last = 0
        for (const m of seg.text.matchAll(url)) {
          if (m.index > last) parts.push(mask(seg.text.slice(last, m.index)))
          parts.push(
            <a key={m.index} href={m[0]} target="_blank" rel="noreferrer noopener" className="underline decoration-dotted underline-offset-2 hover:text-ember-400">
              {mask(m[0])}
            </a>,
          )
          last = m.index + m[0].length
        }
        if (last < seg.text.length) parts.push(mask(seg.text.slice(last)))
        return (
          <span key={i} style={style}>
            {parts}
          </span>
        )
      })}
    </div>
  )
}

export function Console() {
  const { t } = useTranslation('server')
  const { server, base, can, permissions } = useServer()
  const slotProps = { server, permissions, can }
  const blocked = server.is_suspended || server.is_transferring || server.is_node_under_maintenance
  const c = useConsole(base, !blocked && can('websocket.connect'))
  const mask = useMaskIps()
  const [command, setCommand] = useState('')
  const [history, addHistory] = useCommandHistory(server.uuid)
  const [hIndex, setHIndex] = useState(-1)
  const [confirmKill, setConfirmKill] = useState(false)
  const [atBottom, setAtBottom] = useState(true)
  const out = useRef<HTMLDivElement>(null)
  const form = useRef<HTMLFormElement>(null)
  const fit = useFitHeight(out, form)

  // Follow new output while scrolled to the bottom, like a terminal.
  useEffect(() => {
    const el = out.current
    if (el && atBottom) el.scrollTop = el.scrollHeight
  }, [c.lines, atBottom, fit])
  // Every load, reload and reconnect opens at the newest output.
  useLayoutEffect(() => {
    const el = out.current
    // Setting scrollTop fires onScroll, which marks the view as at the bottom.
    if (el) el.scrollTop = el.scrollHeight
  }, [c.loaded])
  const toBottom = () => {
    const el = out.current
    if (el) el.scrollTop = el.scrollHeight
    setAtBottom(true)
  }

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!command.trim()) return
    c.send('send command', command)
    addHistory(command)
    setHIndex(-1)
    setCommand('')
    toBottom()
  }
  const power = (signal: string) => c.send('set state', signal)
  const alloc = server.relationships?.allocations?.data.find((a) => a.attributes.is_default)?.attributes
  const s = c.stats
  const state = c.state ?? 'offline'

  const powerButtons =
    can('control.start') || can('control.stop') || can('control.restart') ? (
      <>
        <Button size="sm" variant="primary" disabled={!c.connected || state !== 'offline' || !can('control.start')} onClick={() => power('start')}>
          {t('power.start')}
        </Button>
        <Button size="sm" disabled={!c.connected || state === 'offline' || !can('control.restart')} onClick={() => power('restart')}>
          {t('power.restart')}
        </Button>
        {/* Like Pterodactyl: Stop, and while the server is stopping, Kill (after a confirmation). */}
        <Button
          size="sm"
          variant="danger"
          disabled={!c.connected || state === 'offline' || !can('control.stop')}
          onClick={() => (state === 'stopping' ? setConfirmKill(true) : power('stop'))}
        >
          {state === 'stopping' ? t('power.kill') : t('power.stop')}
        </Button>
      </>
    ) : null
  const pct = (v: number, max: number) => (max > 0 ? Math.min(100, (v / max) * 100) : 0)
  const mib = 1024 * 1024
  const offline = state === 'offline' || !s
  // Pterodactyl's stat blocks: an icon tinted by how close the server is to
  // its limit, the figure, and the limit beside it.
  const blocks: { label: string; icon: string; value: ReactNode; limit?: string; fill?: number }[] = [
    { label: t('console.address'), icon: icons.address, value: alloc ? <Sensitive value={`${alloc.ip_alias ?? alloc.ip}:${alloc.port}`} copy /> : '–' },
    { label: t('console.uptime'), icon: icons.uptime, value: s && s.uptime > 0 && !offline ? uptime(s.uptime) : t('console.offline') },
    {
      label: t('console.cpuLoad'),
      icon: icons.cpu,
      value: offline ? t('console.offline') : `${s.cpu_absolute.toFixed(2)}%`,
      limit: server.limits.cpu ? `${server.limits.cpu}%` : '∞',
      fill: offline ? undefined : pct(s.cpu_absolute, server.limits.cpu),
    },
    {
      label: t('stats.memory'),
      icon: icons.memory,
      value: offline ? t('console.offline') : bytes(s.memory_bytes),
      limit: server.limits.memory ? bytes(server.limits.memory * mib) : '∞',
      fill: offline ? undefined : pct(s.memory_bytes, server.limits.memory * mib),
    },
    {
      label: t('stats.disk'),
      icon: icons.disk,
      value: s ? bytes(s.disk_bytes) : '–',
      limit: server.limits.disk ? bytes(server.limits.disk * mib) : '∞',
      fill: s ? pct(s.disk_bytes, server.limits.disk * mib) : undefined,
    },
    { label: t('console.inbound'), icon: icons.down, value: offline ? t('console.offline') : bytes(s.network.rx_bytes) },
    { label: t('console.outbound'), icon: icons.up, value: offline ? t('console.offline') : bytes(s.network.tx_bytes) },
  ]

  return (
    <div className="space-y-3 md:space-y-4">
      {/* Status and power controls in one row, as in Pterodactyl. */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Badge tone={stateTone(state)}>{t(`state.${state as 'running'}`, { defaultValue: state })}</Badge>
          {!c.connected && !blocked && <span className="text-xs text-zinc-500">{t('console.connecting')}</span>}
        </div>
        <div className="flex gap-2 max-sm:grid max-sm:w-full max-sm:grid-cols-3">
          {powerButtons}
          <Slot name="server.console.powerButtons" {...slotProps} />
        </div>
      </div>
      {c.error && <p className="text-xs text-rose-400">{c.error}</p>}
      <div className="grid gap-3 md:gap-4 lg:grid-cols-[minmax(0,1fr)_16rem]">
        <div className="theme-scope dark flex min-w-0 flex-col overflow-hidden rounded-xl border border-tint/[0.06] bg-ink-950 text-zinc-200">
          <div className="relative">
            <div
              ref={out}
              style={{ height: fit }}
              onScroll={(e) => {
                const el = e.currentTarget
                setAtBottom(el.scrollHeight - el.scrollTop - el.clientHeight < 24)
              }}
              role="log"
              aria-live="off"
              className="min-h-60 overflow-y-auto overscroll-contain p-3 font-mono text-[11px] leading-relaxed break-words whitespace-pre-wrap text-zinc-300 sm:p-4 sm:text-xs"
            >
              {blocked ? (
                <p className="text-zinc-500">{t('console.unavailable')}</p>
              ) : c.lines.length === 0 ? (
                <p className="text-zinc-600">{c.connected ? t('console.empty') : ''}</p>
              ) : (
                c.lines.map((l) => <LineView key={l.id} segments={l.segments} mask={mask} />)
              )}
            </div>
            {/* Shown while the socket is down, as Pterodactyl does. */}
            {!blocked && !c.connected && (
              <div className="absolute inset-0 flex items-center justify-center bg-ink-950/70 backdrop-blur-[1px]">
                <span className="flex items-center gap-2 rounded-lg bg-ink-850 px-3 py-2 text-xs text-zinc-300 shadow-lg">
                  <span className="size-3.5 animate-spin rounded-full border-2 border-current border-t-transparent" aria-hidden />
                  {t('console.connecting')}
                </span>
              </div>
            )}
            {!atBottom && c.lines.length > 0 && (
              <button
                type="button"
                onClick={toBottom}
                aria-label={t('console.scrollBottom')}
                className="absolute end-3 bottom-3 flex size-9 items-center justify-center rounded-full border border-tint/10 bg-ink-850/95 text-zinc-300 shadow-lg hover:text-fg"
              >
                <svg viewBox="0 0 24 24" className="size-4" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
                  <path d="M12 5v14m0 0l-6-6m6 6l6-6" />
                </svg>
              </button>
            )}
          </div>
          {can('control.console') && (
            <form ref={form} onSubmit={submit} className="flex items-center gap-2 border-t border-tint/[0.06] bg-tint/[0.02] px-3 py-1.5 sm:px-4">
              <span className="font-mono text-ember-500">&gt;</span>
              <input
                value={command}
                onChange={(e) => setCommand(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'ArrowUp' && history.length) {
                    e.preventDefault()
                    const i = Math.min(hIndex + 1, history.length - 1)
                    setHIndex(i)
                    setCommand(history[i])
                  } else if (e.key === 'ArrowDown') {
                    e.preventDefault()
                    const i = hIndex - 1
                    setHIndex(Math.max(i, -1))
                    setCommand(i >= 0 ? history[i] : '')
                  }
                }}
                disabled={!c.connected || state === 'offline'}
                placeholder={t('console.placeholder')}
                enterKeyHint="send"
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                className="min-w-0 flex-1 bg-transparent py-1.5 font-mono text-sm text-zinc-100 outline-none placeholder:text-zinc-600 disabled:opacity-50 max-md:py-2 max-md:text-base"
              />
              <Button type="submit" size="sm" variant="primary" disabled={!c.connected || state === 'offline' || !command.trim()} className="md:hidden">
                {t('console.send')}
              </Button>
            </form>
          )}
        </div>
        {/* Two columns under the console on phones, a column beside it on wide screens. */}
        <dl className="grid grid-cols-2 content-start gap-2 md:grid-cols-4 lg:grid-cols-1 lg:gap-3">
          {blocks.map((b, i) => (
            <div key={b.label} className={`glass flex min-w-0 items-center gap-3 rounded-xl p-3 ${i === 0 ? 'col-span-2 md:col-span-1' : ''}`}>
              <span className={`flex size-9 shrink-0 items-center justify-center rounded-lg ${tint(b.fill, offline && i > 1 && i !== 4)}`}>
                <svg viewBox="0 0 24 24" className="size-4.5" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
                  <path d={b.icon} />
                </svg>
              </span>
              <div className="min-w-0 flex-1">
                <dt className="truncate text-[11px] text-zinc-500">{b.label}</dt>
                <dd className="truncate text-sm text-zinc-100 tabular-nums">
                  {b.value}
                  {b.limit && <span className="text-xs text-zinc-500"> / {b.limit}</span>}
                </dd>
              </div>
            </div>
          ))}
        </dl>
      </div>
      {!blocked && <ConsoleGraphs stats={c.stats} server={server} />}
      <Modal open={confirmKill} title={t('power.killTitle')} onClose={() => setConfirmKill(false)}>
        <div className="space-y-4">
          <p className="text-sm text-zinc-300">{t('power.killBody')}</p>
          <div className="flex justify-end gap-2 max-sm:[&>*]:flex-1">
            <Button variant="ghost" onClick={() => setConfirmKill(false)}>
              {t('ui.cancel', { ns: 'common' })}
            </Button>
            <Button variant="danger" onClick={() => (power('kill'), setConfirmKill(false))}>
              {t('power.killConfirm')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}

const icons = {
  address: 'M12 3v6M5 21v-4a2 2 0 012-2h10a2 2 0 012 2v4M12 15V9M8 9h8',
  uptime: 'M12 7v5l3 2M21 12a9 9 0 11-18 0 9 9 0 0118 0z',
  cpu: 'M7 7h10v10H7zM9 3v4M15 3v4M9 17v4M15 17v4M3 9h4M3 15h4M17 9h4M17 15h4',
  memory: 'M3 8h18v8H3zM7 8v8M11 8v8M15 8v8M6 16v3M18 16v3',
  disk: 'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3v12c0 1.7-3.6 3-8 3s-8-1.3-8-3V6zM4 6c0 1.7 3.6 3 8 3s8-1.3 8-3',
  down: 'M12 4v14m0 0l-5-5m5 5l5-5M5 20h14',
  up: 'M12 20V6m0 0l-5 5m5-5l5 5M5 4h14',
}

/** The stat block icon colour: red near the limit, amber when high, grey offline. */
function tint(fill: number | undefined, off: boolean) {
  if (off) return 'bg-tint/[0.04] text-zinc-500'
  if (fill === undefined) return 'bg-ember-500/15 text-ember-400'
  if (fill >= 90) return 'bg-rose-500/20 text-rose-300'
  if (fill >= 70) return 'bg-amber-400/15 text-amber-300'
  return 'bg-emerald-500/15 text-emerald-300'
}

/**
 * Sizes the console output so the console, including its command line, ends
 * at the bottom of the window (above the phone nav bar), however tall the
 * screen is. Undefined until measured.
 */
function useFitHeight(el: RefObject<HTMLElement | null>, below: RefObject<HTMLElement | null>) {
  const [height, setHeight] = useState<number>()
  useLayoutEffect(() => {
    const measure = () => {
      const node = el.current
      if (!node) return
      const main = node.closest('main')
      const pad = main ? parseFloat(getComputedStyle(main).paddingBottom) || 0 : 0
      const top = node.getBoundingClientRect().top + window.scrollY
      const extra = (below.current?.offsetHeight ?? 0) + Math.min(pad, 96) + 2
      setHeight(Math.max(240, Math.round(window.innerHeight - top - extra)))
    }
    measure()
    window.addEventListener('resize', measure)
    // Content above the console (banners, slots) can move it down.
    const ro = new ResizeObserver(measure)
    ro.observe(document.body)
    return () => {
      window.removeEventListener('resize', measure)
      ro.disconnect()
    }
  }, [el, below])
  return height
}
