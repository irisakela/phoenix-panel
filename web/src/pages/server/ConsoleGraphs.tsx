// The three live graphs under the console (CPU load, memory and network), as
// on Pterodactyl's console page. They plot the last samples from the Wings
// websocket and start empty when the page opens.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Chart } from '../../components/Chart'
import { bytes } from '../../lib/format'
import type { Server } from '../../lib/types'
import type { Stats } from './useConsole'

const samples = 20
const colorPrimary = '#e76624'
const colorIn = '#338ced'

interface Sample {
  t: number
  cpu: number
  memory: number
  rx: number
  tx: number
}

function useSamples(stats: Stats | undefined) {
  const [list, setList] = useState<Sample[]>([])
  const prev = useRef<{ t: number; rx: number; tx: number } | null>(null)
  useEffect(() => {
    if (!stats) return
    const t = Date.now()
    const p = prev.current
    const dt = p ? (t - p.t) / 1000 : 0
    const rate = (a: number, b: number) => (dt > 0 && b >= a ? (b - a) / dt : 0)
    prev.current = { t, rx: stats.network.rx_bytes, tx: stats.network.tx_bytes }
    const s: Sample = { t, cpu: stats.cpu_absolute, memory: stats.memory_bytes, rx: p ? rate(p.rx, stats.network.rx_bytes) : 0, tx: p ? rate(p.tx, stats.network.tx_bytes) : 0 }
    setList((l) => [...l, s].slice(-samples))
  }, [stats])
  return list
}

export function ConsoleGraphs({ stats, server }: { stats: Stats | undefined; server: Server }) {
  const { t } = useTranslation('monitoring')
  const list = useSamples(stats)
  const times = list.map((s) => s.t)
  const now = times[times.length - 1] ?? Date.now()
  const from = times.length > 1 ? times[0] : now - 60_000
  const common = { times, from, to: now, gap: 30_000, height: 120, empty: t('graphs.empty') }
  const mib = 1024 * 1024
  const pct = (v: number) => `${Math.round(v)}%`
  const latest = list[list.length - 1]

  const graphs = [
    {
      title: t('graphs.cpu'),
      now: latest ? `${latest.cpu.toFixed(2)}%` : '–',
      chart: (
        <Chart
          {...common}
          ariaLabel={t('graphs.cpuAria')}
          series={[{ key: 'cpu', label: t('graphs.cpu'), color: colorPrimary, values: list.map((s) => s.cpu) }]}
          format={pct}
          minMax={server.limits.cpu || 100}
        />
      ),
    },
    {
      title: t('graphs.memory'),
      now: latest ? bytes(latest.memory) : '–',
      chart: (
        <Chart
          {...common}
          ariaLabel={t('graphs.memoryAria')}
          series={[{ key: 'memory', label: t('graphs.memory'), color: colorPrimary, values: list.map((s) => s.memory) }]}
          format={(v) => bytes(v, 0)}
          bytesScale
          minMax={server.limits.memory ? server.limits.memory * mib : 0}
        />
      ),
    },
    {
      title: t('graphs.network'),
      now: latest ? `↓ ${bytes(latest.rx)}/s  ↑ ${bytes(latest.tx)}/s` : '–',
      chart: (
        <Chart
          {...common}
          ariaLabel={t('graphs.networkAria')}
          series={[
            { key: 'rx', label: t('graphs.inbound'), color: colorIn, values: list.map((s) => s.rx) },
            { key: 'tx', label: t('graphs.outbound'), color: colorPrimary, values: list.map((s) => s.tx) },
          ]}
          format={(v) => `${bytes(v)}/s`}
          bytesScale
        />
      ),
    },
  ]

  return (
    <div className="grid gap-3 md:grid-cols-3 md:gap-4">
      {graphs.map((g) => (
        <section key={g.title} className="glass min-w-0 rounded-xl">
          <header className="flex items-baseline justify-between gap-2 border-b border-tint/[0.05] px-4 py-2.5">
            <h2 className="text-xs font-medium tracking-wide text-zinc-400 uppercase">{g.title}</h2>
            <span className="truncate text-xs text-zinc-300 tabular-nums">{g.now}</span>
          </header>
          <div className="px-2 py-2">{g.chart}</div>
        </section>
      ))}
    </div>
  )
}
