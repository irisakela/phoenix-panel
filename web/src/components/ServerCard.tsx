import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { useQuery, type Item } from '../lib/api'
import { bytes } from '../lib/format'
import { useMaskIps } from '../lib/privacy'
import type { Resources, Server } from '../lib/types'
import { Badge } from './ui'
import { Slot } from '../extensions/Slot'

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

/**
 * A server in the dashboard list, laid out like Pterodactyl's server rows: a
 * status stripe, the name and description, the address, and CPU, memory and
 * disk use against the server's limits.
 */
export function ServerCard({ server }: { server: Server }) {
  const { t } = useTranslation(['dashboard', 'server'])
  const mask = useMaskIps()
  const blocked = server.is_suspended || server.is_installing || server.is_transferring || server.is_node_under_maintenance
  const res = useQuery<Item<Resources>>(blocked ? null : `/api/client/servers/${server.identifier}/resources`, { interval: 15000 })
  const r = res.data?.attributes
  const alloc = server.relationships?.allocations?.data.find((a) => a.attributes.is_default)?.attributes
  const state = r?.current_state ?? (res.error ? 'unknown' : undefined)
  const mib = 1024 * 1024
  const of = (v: string) => t('server:stats.of', { limit: v })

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

  return (
    <Link
      to={`/server/${server.identifier}`}
      className="group relative flex flex-col gap-3 glass overflow-hidden rounded-xl py-3.5 ps-5 pe-4 transition hover:border-ember-500/40 hover:bg-tint/[0.05] lg:flex-row lg:items-center lg:gap-6"
    >
      <span className={`absolute inset-y-0 start-0 w-1 ${stripe[tone]}`} aria-hidden />
      <div className="flex min-w-0 flex-1 items-center gap-3">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-tint/[0.05] text-zinc-400 group-hover:text-ember-400">
          <Glyph d={glyphs.server} className="size-5" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate font-medium text-fg group-hover:text-ember-400">{server.name}</p>
          {server.description && <p className="truncate text-sm text-zinc-400">{server.description}</p>}
        </div>
        <span className="shrink-0 lg:hidden">{badge}</span>
      </div>
      <p className="flex min-w-0 items-center gap-1.5 font-mono text-xs text-zinc-400 lg:w-52 lg:shrink-0">
        <Glyph d={glyphs.network} className="size-4 shrink-0 text-zinc-500" />
        <span className="truncate">{alloc ? mask(`${alloc.ip_alias ?? alloc.ip}:${alloc.port}`) : server.identifier}</span>
      </p>
      {blocked ? (
        <div className="lg:w-[22rem] lg:shrink-0">{badge}</div>
      ) : (
        <div className="grid grid-cols-3 gap-3 border-t border-tint/[0.05] pt-3 lg:w-[22rem] lg:shrink-0 lg:border-0 lg:pt-0">{usage}</div>
      )}
      <Slot name="dashboard.serverCard" server={server} />
    </Link>
  )
}
