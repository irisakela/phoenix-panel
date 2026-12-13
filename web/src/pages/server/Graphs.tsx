import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Chart, type Series } from '../../components/Chart'
import { Card, ErrorText, Loading } from '../../components/ui'
import { useQuery } from '../../lib/api'
import { bytes } from '../../lib/format'
import { useServer } from './context'
import { useConsole, type Stats } from './useConsole'

// Resource graphs: the history the panel records (phoenix_server_stats)
// plus, on the 1 hour view, live points from the Wings websocket.

interface Point {
  t: string
  state: string
  cpu: number
  memory_bytes: number
  memory_limit_bytes: number
  disk_bytes: number
  rx_rate: number
  tx_rate: number
}

interface Response {
  data: {
    enabled: boolean
    range: string
    ranges: string[]
    from: string
    to: string
    interval_seconds: number
    step_seconds: number
    retention_days: number
    limits: { cpu: number; memory_bytes: number; disk_bytes: number }
    points: Point[]
  }
}

interface Live {
  t: number
  cpu: number
  memory: number
  disk: number
  rx: number
  tx: number
}

// Validated against the dark surface (dataviz palette slots 1 and 2).
const colorPrimary = '#e76624'
const colorIn = '#338ced'
const colorOut = '#e76624'
const liveWindow = 60 * 60 * 1000

/** Collects live stats from the websocket into rate-based points. */
function useLive(stats: Stats | undefined) {
  const [live, setLive] = useState<Live[]>([])
  const prev = useRef<{ t: number; rx: number; tx: number } | null>(null)
  useEffect(() => {
    if (!stats) return
    const t = Date.now()
    const p = prev.current
    const dt = p ? (t - p.t) / 1000 : 0
    const rate = (a: number, b: number) => (dt > 0 && b >= a ? (b - a) / dt : 0)
    const point: Live = {
      t,
      cpu: stats.cpu_absolute,
      memory: stats.memory_bytes,
      disk: stats.disk_bytes,
      rx: p ? rate(p.rx, stats.network.rx_bytes) : 0,
      tx: p ? rate(p.tx, stats.network.tx_bytes) : 0,
    }
    prev.current = { t, rx: stats.network.rx_bytes, tx: stats.network.tx_bytes }
    // The first websocket sample has no rate yet.
    if (!p) return
    setLive((l) => [...l.filter((x) => x.t > t - liveWindow), point])
  }, [stats])
  return live
}

export function Graphs() {
  const { t } = useTranslation('monitoring')
  const { server, base, can } = useServer()
  const [range, setRange] = useState('1h')
  const q = useQuery<Response>(`${base}/stats?range=${range}`, { interval: 60000 })
  const blocked = server.is_suspended || server.is_transferring || server.is_node_under_maintenance
  const liveOn = range === '1h' && !blocked && can('websocket.connect')
  const c = useConsole(base, liveOn)
  const live = useLive(c.stats)
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 5000)
    return () => clearInterval(id)
  }, [])

  const d = q.data?.data
  const view = useMemo(() => {
    if (!d) return null
    const hist = d.points.map((p) => ({ t: Date.parse(p.t), cpu: p.cpu, memory: p.memory_bytes, disk: p.disk_bytes, rx: p.rx_rate, tx: p.tx_rate }))
    const last = hist.length ? hist[hist.length - 1].t : 0
    const pts = liveOn ? [...hist, ...live.filter((x) => x.t > last)] : hist
    const span = Date.parse(d.to) - Date.parse(d.from)
    const to = liveOn ? Math.max(now, Date.parse(d.to)) : Date.parse(d.to)
    const from = to - span
    const inRange = pts.filter((p) => p.t >= from)
    const step = (d.step_seconds || d.interval_seconds) * 1000
    return { pts: inRange, from, to, gap: Math.max(step * 2.5, 30000) }
  }, [d, live, liveOn, now])

  if (!d) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  if (!d.enabled) return <Card><p className="text-sm text-zinc-400">{t('graphs.disabled')}</p></Card>
  if (!view) return <Loading />

  const times = view.pts.map((p) => p.t)
  const col = (k: 'cpu' | 'memory' | 'disk' | 'rx' | 'tx') => view.pts.map((p) => p[k])
  const pct = (v: number) => `${Math.round(v)}%`
  const rate = (v: number) => `${bytes(v)}/s`
  const one = (key: string, label: string, values: number[]): Series[] => [{ key, label, color: colorPrimary, values }]
  const latest = view.pts[view.pts.length - 1]
  const empty = t('graphs.empty')

  const charts = [
    {
      title: t('graphs.cpu'),
      now: latest ? pct(latest.cpu) : '–',
      chart: (
        <Chart
          ariaLabel={t('graphs.cpuAria')}
          times={times}
          series={one('cpu', t('graphs.cpu'), col('cpu'))}
          from={view.from}
          to={view.to}
          gap={view.gap}
          format={pct}
          minMax={d.limits.cpu || 100}
          limit={d.limits.cpu ? { value: d.limits.cpu, label: t('graphs.limit', { value: pct(d.limits.cpu) }) } : undefined}
          empty={empty}
        />
      ),
    },
    {
      title: t('graphs.memory'),
      now: latest ? bytes(latest.memory) : '–',
      chart: (
        <Chart
          ariaLabel={t('graphs.memoryAria')}
          times={times}
          series={one('memory', t('graphs.memory'), col('memory'))}
          from={view.from}
          to={view.to}
          gap={view.gap}
          format={(v) => bytes(v, 0)}
          bytesScale
          limit={d.limits.memory_bytes ? { value: d.limits.memory_bytes, label: t('graphs.limit', { value: bytes(d.limits.memory_bytes, 0) }) } : undefined}
          empty={empty}
        />
      ),
    },
    {
      title: t('graphs.network'),
      now: latest ? `↓ ${rate(latest.rx)}  ↑ ${rate(latest.tx)}` : '–',
      legend: [
        { label: t('graphs.inbound'), color: colorIn },
        { label: t('graphs.outbound'), color: colorOut },
      ],
      chart: (
        <Chart
          ariaLabel={t('graphs.networkAria')}
          times={times}
          series={[
            { key: 'rx', label: t('graphs.inbound'), color: colorIn, values: col('rx') },
            { key: 'tx', label: t('graphs.outbound'), color: colorOut, values: col('tx') },
          ]}
          from={view.from}
          to={view.to}
          gap={view.gap}
          format={(v) => rate(v)}
          bytesScale
          empty={empty}
        />
      ),
    },
    {
      title: t('graphs.disk'),
      now: latest ? bytes(latest.disk) : '–',
      chart: (
        <Chart
          ariaLabel={t('graphs.diskAria')}
          times={times}
          series={one('disk', t('graphs.disk'), col('disk'))}
          from={view.from}
          to={view.to}
          gap={view.gap}
          format={(v) => bytes(v, 0)}
          bytesScale
          limit={d.limits.disk_bytes ? { value: d.limits.disk_bytes, label: t('graphs.limit', { value: bytes(d.limits.disk_bytes, 0) }) } : undefined}
          empty={empty}
        />
      ),
    },
  ]

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex gap-1 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-1 text-sm" role="tablist" aria-label={t('graphs.range')}>
          {d.ranges.map((r) => (
            <button
              key={r}
              type="button"
              role="tab"
              aria-selected={range === r}
              onClick={() => setRange(r)}
              className={`rounded-lg px-3 py-1.5 transition-colors max-md:min-h-9 ${range === r ? 'bg-tint/[0.08] text-fg' : 'text-zinc-400 hover:text-zinc-200'}`}
            >
              {t(`graphs.ranges.${r}` as 'graphs.ranges.1h')}
            </button>
          ))}
        </div>
        <p className="flex items-center gap-2 text-xs text-zinc-500">
          {liveOn && c.connected && <span className="inline-block size-2 animate-pulse rounded-full bg-emerald-400" aria-hidden />}
          {liveOn && c.connected ? t('graphs.live') : t('graphs.history', { days: d.retention_days })}
        </p>
      </div>
      <div className="grid gap-4 lg:grid-cols-2">
        {charts.map((ch) => (
          <Card
            key={ch.title}
            title={ch.title}
            actions={
              <span className="flex items-center gap-3 text-xs text-zinc-400">
                {ch.legend?.map((l) => (
                  <span key={l.label} className="flex items-center gap-1.5">
                    <span className="inline-block h-0.5 w-3 rounded-full" style={{ background: l.color }} />
                    {l.label}
                  </span>
                ))}
                <span className="text-zinc-100 tabular-nums">{ch.now}</span>
              </span>
            }
          >
            {ch.chart}
          </Card>
        ))}
      </div>
    </div>
  )
}
