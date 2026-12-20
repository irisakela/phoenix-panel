import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, useAction, useQuery } from '../lib/api'
import { bytes, relative } from '../lib/format'
import { useSite } from '../lib/site'
import { useUser } from '../lib/user'
import { useIsMobile } from '../lib/mobile'
import { Sensitive } from '../lib/privacy'
import { Badge, Button, Meter } from './ui'

export interface NodeHealthItem {
  id: number
  name: string
  location: string
  maintenance: boolean
  online: boolean | null
  checked_at: string | null
  uptime_24h: number | null
  fqdn?: string
  online_since?: string | null
  last_online_at?: string | null
  latency_ms?: number | null
  version?: string | null
  error?: string | null
  uptime_7d?: number | null
  stats?: {
    cpu_threads: number
    memory_bytes: number
    servers_running: number
    servers_total: number
    memory_used_bytes: number
    cpu_used: number
    disk_used_bytes: number
    utilization: boolean
    os: string
    architecture: string
    docker_version: string
  } | null
  allocated?: {
    servers: number
    memory: number
    disk: number
    memory_limit: number
    disk_limit: number
    memory_overallocate: number
    disk_overallocate: number
  }
}

interface Response {
  data: NodeHealthItem[]
  meta: { enabled: boolean; detailed: boolean }
}

const MiB = 1024 * 1024

function pct(v: number | null | undefined) {
  if (v === null || v === undefined) return '–'
  return `${v >= 99.95 ? 100 : v.toFixed(1)}%`
}

function Dot({ node }: { node: NodeHealthItem }) {
  const tone =
    node.online === null
      ? 'bg-zinc-500'
      : !node.online
        ? 'bg-rose-500 shadow-[0_0_10px] shadow-rose-500/60'
        : node.maintenance
          ? 'bg-amber-400'
          : 'bg-emerald-400 shadow-[0_0_10px] shadow-emerald-400/60'
  return <span className={`size-2.5 shrink-0 rounded-full ${tone}`} />
}

function StatusBadge({ node }: { node: NodeHealthItem }) {
  const { t } = useTranslation('dashboard')
  if (node.online === null) return <Badge>{t('nodes.unknown')}</Badge>
  if (!node.online) return <Badge tone="red">{t('nodes.offline')}</Badge>
  if (node.maintenance) return <Badge tone="amber">{t('nodes.maintenance')}</Badge>
  return <Badge tone="green">{t('nodes.online')}</Badge>
}

function NodeTile({ node, detailed }: { node: NodeHealthItem; detailed: boolean }) {
  const { t } = useTranslation('dashboard')
  const s = node.stats
  const a = node.allocated
  return (
    <div className="glass rounded-2xl p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <Dot node={node} />
          <div className="min-w-0">
            <p className="truncate font-medium text-fg">{node.name}</p>
            <p className="truncate text-xs text-zinc-500">
              {node.location}
              {detailed && node.fqdn && (
                <>
                  {' · '}
                  <Sensitive value={node.fqdn} kind="host" />
                </>
              )}
            </p>
          </div>
        </div>
        <StatusBadge node={node} />
      </div>

      <dl className="mt-4 grid grid-cols-3 gap-2 text-xs">
        <div>
          <dt className="text-zinc-500">{t('nodes.uptime24h')}</dt>
          <dd className="mt-0.5 text-zinc-200 tabular-nums">{pct(node.uptime_24h)}</dd>
        </div>
        {detailed ? (
          <>
            <div>
              <dt className="text-zinc-500">{t('nodes.uptime7d')}</dt>
              <dd className="mt-0.5 text-zinc-200 tabular-nums">{pct(node.uptime_7d)}</dd>
            </div>
            <div>
              <dt className="text-zinc-500">{t('nodes.latency')}</dt>
              <dd className="mt-0.5 text-zinc-200 tabular-nums">{node.latency_ms !== null && node.latency_ms !== undefined ? `${node.latency_ms} ms` : '–'}</dd>
            </div>
          </>
        ) : (
          <div className="col-span-2">
            <dt className="text-zinc-500">{t('nodes.lastChecked')}</dt>
            <dd className="mt-0.5 text-zinc-200">{relative(node.checked_at)}</dd>
          </div>
        )}
      </dl>

      {detailed && (
        <>
          <div className="mt-4 space-y-3">
            {s?.utilization && s.memory_bytes > 0 && (
              <Meter
                value={s.memory_used_bytes}
                max={s.memory_bytes}
                label={t('nodes.memoryUsed', { used: bytes(s.memory_used_bytes), total: bytes(s.memory_bytes) })}
              />
            )}
            {s?.utilization && s.cpu_threads > 0 && (
              <Meter value={s.cpu_used} max={s.cpu_threads * 100} label={t('nodes.cpuUsed', { used: s.cpu_used.toFixed(0), threads: s.cpu_threads })} />
            )}
            {a && a.memory_limit > 0 && (
              <Meter
                value={a.memory}
                max={a.memory_limit * (1 + Math.max(a.memory_overallocate, 0) / 100)}
                label={t('nodes.memoryAllocated', { used: bytes(a.memory * MiB, 0), total: bytes(a.memory_limit * MiB, 0) })}
              />
            )}
            {a && a.disk_limit > 0 && (
              <Meter
                value={a.disk}
                max={a.disk_limit * (1 + Math.max(a.disk_overallocate, 0) / 100)}
                label={t('nodes.diskAllocated', { used: bytes(a.disk * MiB, 0), total: bytes(a.disk_limit * MiB, 0) })}
              />
            )}
          </div>
          <p className="mt-4 flex flex-wrap gap-x-3 gap-y-1 text-xs text-zinc-500">
            {s?.utilization && <span>{t('nodes.servers', { running: s.servers_running, total: s.servers_total })}</span>}
            {node.version && <span>{t('nodes.version', { version: node.version })}</span>}
            {node.online && node.online_since && <span>{t('nodes.onlineSince', { time: relative(node.online_since) })}</span>}
            {node.online === false && <span className="text-rose-300">{node.last_online_at ? t('nodes.offlineSince', { time: relative(node.last_online_at) }) : node.error}</span>}
            {node.online === null && <span>{t('nodes.notChecked')}</span>}
          </p>
        </>
      )}
    </div>
  )
}

/** The node health area of the dashboard. */
export function NodeHealth() {
  const { t } = useTranslation('dashboard')
  const site = useSite()
  const { user } = useUser()
  const show = !!site?.features.node_health && !!user && (user.admin || site.features.node_health_users)
  const q = useQuery<Response>(show ? '/api/phoenix/nodes/health' : null, { interval: 30_000 })
  const a = useAction()
  const mobile = useIsMobile()
  // On phones the tiles start folded so the server list comes first.
  const [folded, setFolded] = useState(true)
  const nodes = q.data?.data ?? []
  if (!show || nodes.length === 0) return null
  const detailed = q.data?.meta.detailed ?? false
  const online = nodes.filter((n) => n.online).length
  return (
    <section className="mb-6 md:mb-8">
      <div className="mb-3 flex flex-wrap items-end justify-between gap-3">
        {mobile ? (
          <button type="button" aria-expanded={!folded} onClick={() => setFolded((f) => !f)} className="flex min-h-11 items-center gap-2 text-start">
            <span>
              <span className="block text-sm font-medium text-fg">{t('nodes.title')}</span>
              <span className="mt-0.5 block text-xs text-zinc-500">{t('nodes.summary', { online, total: nodes.length })}</span>
            </span>
            <svg viewBox="0 0 24 24" className={`size-4 text-zinc-400 transition-transform ${folded ? '' : 'rotate-180'}`} fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
              <path d="M6 9l6 6 6-6" />
            </svg>
          </button>
        ) : (
          <div>
            <h2 className="text-sm font-medium text-fg">{t('nodes.title')}</h2>
            <p className="mt-0.5 text-xs text-zinc-500">{t('nodes.summary', { online, total: nodes.length })}</p>
          </div>
        )}
        {detailed && (
          <Button
            size="sm"
            busy={a.busy}
            onClick={() =>
              void a.run(async () => {
                q.setData(await api.post<Response>('/api/phoenix/admin/nodes/health/refresh'))
              })
            }
          >
            {t('nodes.refresh')}
          </Button>
        )}
      </div>
      <div className={`grid gap-4 sm:grid-cols-2 lg:grid-cols-3 ${mobile && folded ? 'hidden' : ''}`}>
        {nodes.map((n) => (
          <NodeTile key={n.id} node={n} detailed={detailed} />
        ))}
      </div>
    </section>
  )
}
