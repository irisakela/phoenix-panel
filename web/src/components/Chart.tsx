import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import i18n from '../i18n'

// A small SVG time-series chart for the resource graphs: thin lines with a
// soft area under a single series, a recessive grid, an optional dashed
// limit line, and a crosshair with a tooltip on hover or touch. Gaps in the
// data (a node that did not answer) break the line.

export interface Series {
  key: string
  label: string
  color: string
  values: (number | null)[]
}

interface Props {
  /** Point times in ms, oldest first. */
  times: number[]
  series: Series[]
  from: number
  to: number
  /** Formats a value for the axis and tooltip. */
  format: (v: number) => string
  /** Smallest top of the y axis (e.g. 100 for percentages). */
  minMax?: number
  /** A dashed reference line, such as the server's limit. */
  limit?: { value: number; label: string }
  /** Points further apart than this (ms) are not joined. */
  gap: number
  height?: number
  empty?: ReactNode
  ariaLabel: string
}

const pad = { top: 10, right: 10, bottom: 22, left: 52 }

function niceMax(v: number): number {
  if (v <= 0) return 1
  const exp = Math.pow(10, Math.floor(Math.log10(v)))
  for (const m of [1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10]) if (m * exp >= v) return m * exp
  return 10 * exp
}

function niceBytesMax(v: number): number {
  if (v <= 0) return 1024
  let unit = 1
  while (v / unit >= 1024) unit *= 1024
  return niceMax(v / unit) * unit
}

function timeLabel(t: number, span: number): string {
  const d = new Date(t)
  const lng = i18n.resolvedLanguage
  if (span > 2 * 86400000) return d.toLocaleDateString(lng, { month: 'short', day: 'numeric' })
  // Short live windows (the console graphs) need seconds to tell ticks apart.
  if (span < 10 * 60000) return d.toLocaleTimeString(lng, { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  return d.toLocaleTimeString(lng, { hour: '2-digit', minute: '2-digit' })
}

function tooltipTime(t: number): string {
  return new Date(t).toLocaleString(i18n.resolvedLanguage, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

export function Chart({ times, series, from, to, format, minMax = 0, limit, gap, height = 160, empty, ariaLabel, bytesScale }: Props & { bytesScale?: boolean }) {
  const box = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const [hover, setHover] = useState<number | null>(null)
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    const measure = () => setWidth(el.clientWidth)
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const hasData = series.some((s) => s.values.some((v) => v !== null))
  const top = useMemo(() => {
    let m = minMax
    for (const s of series) for (const v of s.values) if (v !== null && v > m) m = v
    if (limit && limit.value > 0 && limit.value < m * 1.6) m = Math.max(m, limit.value)
    return bytesScale ? niceBytesMax(m * 1.05) : niceMax(m * 1.05)
  }, [series, minMax, limit, bytesScale])

  const w = Math.max(width, 100)
  const iw = w - pad.left - pad.right
  const ih = height - pad.top - pad.bottom
  const span = Math.max(to - from, 1)
  const x = (t: number) => pad.left + ((t - from) / span) * iw
  const y = (v: number) => pad.top + ih - (Math.min(v, top) / top) * ih

  const paths = series.map((s) => {
    let line = ''
    let area = ''
    let run: [number, number][] = []
    const flush = () => {
      if (run.length === 0) return
      line += run.map(([px, py], i) => `${i ? 'L' : 'M'}${px.toFixed(1)},${py.toFixed(1)}`).join('')
      if (run.length === 1) line += `h1`
      area += `M${run[0][0].toFixed(1)},${(pad.top + ih).toFixed(1)}` + run.map(([px, py]) => `L${px.toFixed(1)},${py.toFixed(1)}`).join('') + `L${run[run.length - 1][0].toFixed(1)},${(pad.top + ih).toFixed(1)}Z`
      run = []
    }
    let prevT: number | null = null
    times.forEach((t, i) => {
      const v = s.values[i]
      if (v === null || (prevT !== null && t - prevT > gap)) flush()
      if (v !== null) run.push([x(t), y(v)])
      prevT = v === null ? null : t
    })
    flush()
    return { ...s, line, area }
  })

  const ticks = [0, top / 2, top]
  const xTicks = [from, from + span / 2, to]

  const onMove = (clientX: number) => {
    const el = box.current
    if (!el || times.length === 0) return
    const px = clientX - el.getBoundingClientRect().left
    const t = from + ((px - pad.left) / iw) * span
    let best = 0
    for (let i = 1; i < times.length; i++) if (Math.abs(times[i] - t) < Math.abs(times[best] - t)) best = i
    setHover(Math.abs(times[best] - t) <= Math.max(gap, span / 50) ? best : null)
  }

  const hx = hover !== null ? x(times[hover]) : 0
  return (
    <div
      ref={box}
      className="relative select-none"
      onPointerMove={(e) => onMove(e.clientX)}
      onPointerDown={(e) => onMove(e.clientX)}
      onPointerLeave={() => setHover(null)}
    >
      <svg width={w} height={height} role="img" aria-label={ariaLabel} className="block overflow-visible">
        {ticks.map((v) => (
          <g key={v}>
            <line x1={pad.left} x2={w - pad.right} y1={y(v)} y2={y(v)} stroke="currentColor" className="text-tint/[0.06]" />
            <text x={pad.left - 8} y={y(v)} dy="0.32em" textAnchor="end" className="fill-zinc-500 text-[10px] tabular-nums">
              {format(v)}
            </text>
          </g>
        ))}
        {xTicks.map((t, i) => (
          <text key={i} x={x(t)} y={height - 6} textAnchor={i === 0 ? 'start' : i === 2 ? 'end' : 'middle'} className="fill-zinc-500 text-[10px]">
            {timeLabel(t, span)}
          </text>
        ))}
        {limit && limit.value > 0 && limit.value <= top && (
          <g>
            <line x1={pad.left} x2={w - pad.right} y1={y(limit.value)} y2={y(limit.value)} stroke="currentColor" strokeDasharray="4 4" className="text-zinc-500" />
            <text x={w - pad.right} y={y(limit.value) - 4} textAnchor="end" className="fill-zinc-400 text-[10px]">
              {limit.label}
            </text>
          </g>
        )}
        {paths.map((p) => (
          <g key={p.key}>
            {paths.length === 1 && <path d={p.area} fill={p.color} opacity={0.12} />}
            <path d={p.line} fill="none" stroke={p.color} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
          </g>
        ))}
        {hover !== null && (
          <g>
            <line x1={hx} x2={hx} y1={pad.top} y2={pad.top + ih} stroke="currentColor" className="text-zinc-500" />
            {paths.map((p) => {
              const v = p.values[hover]
              return v === null ? null : <circle key={p.key} cx={hx} cy={y(v)} r={4} fill={p.color} strokeWidth={2} style={{ stroke: 'var(--color-ink-850)' }} />
            })}
          </g>
        )}
      </svg>
      {!hasData && empty && <div className="absolute inset-0 flex items-center justify-center text-xs text-zinc-500">{empty}</div>}
      {hover !== null && (
        <div
          className="pointer-events-none absolute top-0 z-10 min-w-32 rounded-lg border border-tint/10 bg-ink-800/95 px-2.5 py-1.5 text-xs shadow-lg"
          style={hx > w / 2 ? { right: w - hx + 10 } : { left: hx + 10 }}
        >
          <div className="mb-1 text-[10px] text-zinc-500">{tooltipTime(times[hover])}</div>
          {series.map((s) => (
            <div key={s.key} className="flex items-center justify-between gap-3">
              <span className="flex items-center gap-1.5 text-zinc-400">
                <span className="inline-block size-2 rounded-full" style={{ background: s.color }} />
                {s.label}
              </span>
              <span className="text-zinc-100 tabular-nums">{s.values[hover] === null ? '–' : format(s.values[hover]!)}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
