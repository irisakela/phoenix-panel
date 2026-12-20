import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { api, useQuery, type Item } from '../lib/api'
import { bytes } from '../lib/format'
import { useMaskIps } from '../lib/privacy'
import type { Resources, Server } from '../lib/types'
import { Badge, Button, Modal, Spinner } from './ui'
import { Slot } from '../extensions/Slot'
import { RowMenu, type MenuItem } from '../pages/server/fileMenus'

export function stateTone(state?: string) {
  switch (state) {
    case 'running':
      return 'green' as const
    case 'starting':
    case 'stopping':
      return 'amber' as const
    default:
      return 'zinc' as const
  }
}

const stripe = { green: 'bg-emerald-500', amber: 'bg-amber-400', red: 'bg-rose-500', zinc: 'bg-rose-500/70', ember: 'bg-ember-500' } as const

const glyphs = {
  server: 'M4 5h16v6H4zM4 13h16v6H4zM8 8h.01M8 16h.01',
  network: 'M12 3v6M5 21v-4a2 2 0 012-2h10a2 2 0 012 2v4M12 15V9M8 9h8',
  cpu: 'M7 7h10v10H7zM9 3v4M15 3v4M9 17v4M15 17v4M3 9h4M3 15h4M17 9h4M17 15h4',
  memory: 'M3 8h18v8H3zM7 8v8M11 8v8M15 8v8M6 16v3M18 16v3',
  disk: 'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3v12c0 1.7-3.6 3-8 3s-8-1.3-8-3V6zM4 6c0 1.7 3.6 3 8 3s8-1.3 8-3M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3',
  start: 'M7 4.5v15l12-7.5z',
  stop: 'M6 6h12v12H6z',
  restart: 'M20 11a8 8 0 10-2.3 5.7M20 4v7h-7',
  kill: 'M12 3v9M6.3 6.3a8 8 0 1011.4 0',
  grip: 'M9 5h.01M9 12h.01M9 19h.01M15 5h.01M15 12h.01M15 19h.01',
  pin: 'M9 4h6l-1 6 4 3v2H6v-2l4-3-1-6zM12 15v6',
}

function Glyph({ d, className = 'size-4' }: { d: string; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  )
}

/** One usage figure with its icon and "of <limit>" below, as in Pterodactyl's server list. */
function Usage({ icon, label, value, limit, high }: { icon: string; label: string; value: string; limit: string; high?: boolean }) {
  return (
    <div className="min-w-0" title={label}>
      <p className={`flex items-center gap-1.5 text-sm tabular-nums ${high ? 'text-rose-300' : 'text-zinc-100'}`}>
        <Glyph d={icon} className="size-4 shrink-0 text-zinc-500" />
        <span className="sr-only">{label}</span>
        <span className="truncate">{value}</span>
      </p>
      <p className="mt-0.5 truncate ps-5.5 text-[11px] text-zinc-500">{limit}</p>
    </div>
  )
}

/** A small square icon button for the power controls. */
function PowerButton({ icon, label, tone, disabled, onClick }: { icon: string; label: string; tone: 'green' | 'amber' | 'red'; disabled?: boolean; onClick: () => void }) {
  const hover = { green: 'hover:bg-emerald-500/15 hover:text-emerald-300', amber: 'hover:bg-amber-400/15 hover:text-amber-200', red: 'hover:bg-rose-500/15 hover:text-rose-300' }[tone]
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      disabled={disabled}
      onClick={onClick}
      className={`pointer-events-auto flex size-9 items-center justify-center rounded-lg text-zinc-400 transition-colors disabled:cursor-not-allowed disabled:opacity-30 disabled:hover:bg-transparent disabled:hover:text-zinc-400 max-md:size-10 ${hover}`}
    >
      <Glyph d={icon} className="size-4" />
    </button>
  )
}

/**
 * Start, restart and stop for a server, sent to the panel's power endpoint
 * like the console's buttons. While a server is stopping, stop becomes kill
 * and asks first.
 */
function PowerControls({ server, state, onChange, onError }: { server: Server; state?: string; onChange: () => void; onError: (e?: string) => void }) {
  const { t } = useTranslation(['dashboard', 'server'])
  const [busy, setBusy] = useState<string>()
  const [confirmKill, setConfirmKill] = useState(false)
  const timers = useRef<ReturnType<typeof setTimeout>[]>([])
  useEffect(() => () => timers.current.forEach(clearTimeout), [])

  const send = async (signal: string) => {
    setBusy(signal)
    onError(undefined)
    try {
      await api.post(`/api/client/servers/${server.identifier}/power`, { signal })
      onChange()
      // Power changes take a moment to show in the server's state.
      timers.current.push(setTimeout(onChange, 1500), setTimeout(onChange, 4000))
    } catch (e) {
      onError((e as Error).message)
    } finally {
      setBusy(undefined)
    }
  }
  const off = !state || state === 'offline'
  const unknown = !state || state === 'unknown'
  return (
    <div className="pointer-events-none relative flex items-center gap-0.5">
      {busy ? (
        <span className="flex size-9 items-center justify-center text-zinc-400 max-md:size-10" role="status" aria-label={t(`server:power.${busy as 'start'}`)}>
          <Spinner small />
        </span>
      ) : null}
      <PowerButton icon={glyphs.start} tone="green" label={t('server:power.start')} disabled={!!busy || unknown || !off} onClick={() => void send('start')} />
      <PowerButton icon={glyphs.restart} tone="amber" label={t('server:power.restart')} disabled={!!busy || unknown || off} onClick={() => void send('restart')} />
      {state === 'stopping' ? (
        <PowerButton icon={glyphs.kill} tone="red" label={t('server:power.kill')} disabled={!!busy} onClick={() => setConfirmKill(true)} />
      ) : (
        <PowerButton icon={glyphs.stop} tone="red" label={t('server:power.stop')} disabled={!!busy || unknown || off} onClick={() => void send('stop')} />
      )}
      <Modal open={confirmKill} title={t('server:power.killTitle')} onClose={() => setConfirmKill(false)}>
        <div className="space-y-4">
          <p className="text-sm text-zinc-300">{t('server:power.killBody')}</p>
          <div className="flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setConfirmKill(false)}>
              {t('ui.cancel', { ns: 'common' })}
            </Button>
            <Button variant="danger" onClick={() => (setConfirmKill(false), void send('kill'))}>
              {t('server:power.killConfirm')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}

/**
 * A server in the dashboard list, laid out like Pterodactyl's server rows: a
 * status stripe, the name and description, the address, and CPU, memory and
 * disk use against the server's limits. Phoenix adds power buttons and, on
 * the user's own dashboard, a drag handle and a menu for pins and folders.
 */
export function ServerCard({
  server,
  pinned,
  menu,
  onDragStart,
  dragging,
}: {
  server: Server
  pinned?: boolean
  menu?: MenuItem[]
  onDragStart?: (e: ReactPointerEvent<HTMLElement>) => void
  dragging?: boolean
}) {
  const { t } = useTranslation(['dashboard', 'server'])
  const mask = useMaskIps()
  const blocked = server.is_suspended || server.is_installing || server.is_transferring || server.is_node_under_maintenance
  const res = useQuery<Item<Resources>>(blocked ? null : `/api/client/servers/${server.identifier}/resources`, { interval: 15000 })
  const r = res.data?.attributes
  const alloc = server.relationships?.allocations?.data.find((a) => a.attributes.is_default)?.attributes
  const state = r?.current_state ?? (res.error ? 'unknown' : undefined)
  const mib = 1024 * 1024
  const of = (v: string) => t('server:stats.of', { limit: v })
  const [powerError, setPowerError] = useState<string>()
  useEffect(() => {
    if (!powerError) return
    const id = setTimeout(() => setPowerError(undefined), 6000)
    return () => clearTimeout(id)
  }, [powerError])

  const tone0 = stateTone(state) as 'green' | 'amber' | 'zinc' | 'red'
  // Suspended, installing and similar states override the power state.
  const status: [typeof tone0, string] | null = server.is_suspended
    ? ['red', 'server:status.suspended']
    : server.is_installing
      ? ['amber', 'server:status.installing']
      : server.is_transferring
        ? ['amber', 'server:status.transferring']
        : server.is_node_under_maintenance
          ? ['amber', 'server:status.maintenance']
          : null
  let tone: keyof typeof stripe = status ? status[0] : tone0
  const badge = status ? (
    <Badge tone={status[0]}>{t(status[1] as 'server:status.suspended')}</Badge>
  ) : (
    <Badge tone={tone0}>{state ? t(`server:state.${state as 'running'}`, { defaultValue: state }) : '…'}</Badge>
  )
  if (!state && !blocked) tone = 'ember'

  const cpuLimit = server.limits.cpu ? `${server.limits.cpu}%` : '∞'
  const memLimit = server.limits.memory ? bytes(server.limits.memory * mib) : '∞'
  const diskLimit = server.limits.disk ? bytes(server.limits.disk * mib) : '∞'
  const live = !!r && !blocked
  const usage = (
    <>
      <Usage
        icon={glyphs.cpu}
        label={t('server:stats.cpu')}
        value={live ? `${r.resources.cpu_absolute.toFixed(2)}%` : '–'}
        limit={of(cpuLimit)}
        high={live && !!server.limits.cpu && r.resources.cpu_absolute > server.limits.cpu * 0.9}
      />
      <Usage
        icon={glyphs.memory}
        label={t('server:stats.memory')}
        value={live ? bytes(r.resources.memory_bytes) : '–'}
        limit={of(memLimit)}
        high={live && !!server.limits.memory && r.resources.memory_bytes > server.limits.memory * mib * 0.9}
      />
      <Usage
        icon={glyphs.disk}
        label={t('server:stats.disk')}
        value={r ? bytes(r.resources.disk_bytes) : '–'}
        limit={of(diskLimit)}
        high={!!r && !!server.limits.disk && r.resources.disk_bytes > server.limits.disk * mib * 0.9}
      />
    </>
  )

  // The whole card links to the server. The link sits under the content so
  // that the buttons on the card can be pressed without opening the server.
  return (
    <div
      data-server-card={server.uuid}
      className={`group relative flex flex-col gap-3 glass overflow-hidden rounded-xl py-3.5 ps-5 pe-3 transition hover:border-ember-500/40 hover:bg-tint/[0.05] lg:flex-row lg:flex-wrap lg:items-center lg:gap-x-5 lg:gap-y-2 ${
        dragging ? 'opacity-40' : ''
      }`}
    >
      <Link to={`/server/${server.identifier}`} className="absolute inset-0 rounded-xl" aria-label={server.name} />
      <span className={`absolute inset-y-0 start-0 w-1 ${stripe[tone]}`} aria-hidden />
      <div className="pointer-events-none relative flex min-w-0 flex-1 items-center gap-3">
        {onDragStart && (
          <button
            type="button"
            aria-label={t('dashboard:layout.drag', { name: server.name })}
            title={t('dashboard:layout.dragHint')}
            onPointerDown={onDragStart}
            className="pointer-events-auto -ms-2 flex h-10 w-6 shrink-0 cursor-grab touch-none items-center justify-center rounded text-zinc-600 hover:text-zinc-300 active:cursor-grabbing"
          >
            <Glyph d={glyphs.grip} className="size-4" />
          </button>
        )}
        <span className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-tint/[0.05] text-zinc-400 group-hover:text-ember-400">
          <Glyph d={glyphs.server} className="size-5" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="flex items-center gap-1.5 font-medium text-fg group-hover:text-ember-400">
            <span className="truncate">{server.name}</span>
            {pinned && (
              <span className="shrink-0 text-ember-400" title={t('dashboard:layout.pinned')}>
                <Glyph d={glyphs.pin} className="size-3.5" />
                <span className="sr-only">{t('dashboard:layout.pinned')}</span>
              </span>
            )}
          </p>
          {server.description && <p className="truncate text-sm text-zinc-400">{server.description}</p>}
        </div>
        <span className="shrink-0 lg:hidden">{badge}</span>
      </div>
      <div className="pointer-events-none relative flex items-center justify-between gap-3 lg:contents">
        <p className="flex min-w-0 items-center gap-1.5 font-mono text-xs text-zinc-400 lg:w-48 lg:shrink-0">
          <Glyph d={glyphs.network} className="size-4 shrink-0 text-zinc-500" />
          <span className="truncate">{alloc ? mask(`${alloc.ip_alias ?? alloc.ip}:${alloc.port}`) : server.identifier}</span>
        </p>
        <div className="pointer-events-none relative flex shrink-0 items-center gap-0.5 lg:order-last">
          {!blocked && <PowerControls server={server} state={state} onChange={() => void res.reload()} onError={setPowerError} />}
          {menu && menu.length > 0 && (
            <span className="pointer-events-auto">
              <RowMenu label={t('dashboard:layout.menu', { name: server.name })} items={menu} />
            </span>
          )}
        </div>
      </div>
      {blocked ? (
        <div className="pointer-events-none relative lg:w-[20rem] lg:shrink-0">{badge}</div>
      ) : (
        <div className="pointer-events-none relative grid grid-cols-3 gap-3 border-t border-tint/[0.05] pt-3 lg:w-[20rem] lg:shrink-0 lg:border-0 lg:pt-0">{usage}</div>
      )}
      {powerError && (
        <p role="alert" className="pointer-events-none relative text-xs text-rose-300 lg:order-last lg:basis-full">
          {powerError}
        </p>
      )}
      <div className="relative empty:hidden">
        <Slot name="dashboard.serverCard" server={server} />
      </div>
    </div>
  )
}
