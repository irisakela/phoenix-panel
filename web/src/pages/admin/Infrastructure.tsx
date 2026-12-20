import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Badge, Button, Card, Empty, ErrorText, Loading, Meter, Table, Td } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { bytes, relative } from '../../lib/format'
import { Sensitive, useMaskIps } from '../../lib/privacy'
import { P, type Data } from './common'

// The admin infrastructure map: the panel in the middle, nodes around it
// grouped by location, each node's servers in a cluster outside it, and
// database hosts inside the ring. Data comes from
// GET /api/phoenix/admin/infrastructure, which reads what the node health
// checks and server graphs already collect.

type NodeStatus = 'online' | 'offline' | 'maintenance' | 'unknown'
type Severity = 'critical' | 'warning' | 'info'

export interface InfraNode {
  id: number
  name: string
  location_id: number
  fqdn: string
  scheme: string
  behind_proxy: boolean
  daemon_listen: number
  daemon_sftp: number
  maintenance: boolean
  status: NodeStatus
  checked_at: string | null
  latency_ms: number | null
  uptime_24h: number | null
  version: string | null
  error: string | null
  cpu_threads: number
  memory_bytes: number
  cpu_used: number
  memory_used_bytes: number
  disk_used_bytes: number
  utilization: boolean
  rx_rate: number | null
  tx_rate: number | null
  servers: number
  memory_allocated: number
  disk_allocated: number
  memory_limit: number
  disk_limit: number
  memory_overallocate: number
  disk_overallocate: number
  addresses: { ip: string; alias: string | null; ports: number; used: number }[]
  load: number
}

export interface InfraServer {
  id: number
  identifier: string
  name: string
  node_id: number
  status: string | null
  state: string
  address: string
  cpu: number | null
  cpu_limit: number
  memory_bytes: number | null
  memory_limit: number
  rx_rate: number | null
  tx_rate: number | null
  databases: number
  database_host_ids: number[]
  allocations: number
}

export interface InfraHost {
  id: number
  name: string
  host: string
  port: number
  node_id: number | null
  max_databases: number | null
  databases: number
}

export interface Issue {
  severity: Severity
  kind: string
  node_id?: number
  server_id?: number
  database_host_id?: number
  value: number
  limit?: number
  ratio: number
}

export interface InfraMap {
  generated_at: string
  health_enabled: boolean
  stats_enabled: boolean
  summary: {
    nodes: number
    nodes_online: number
    nodes_offline: number
    servers: number
    servers_running: number
    critical: number
    warnings: number
    rx_rate: number
    tx_rate: number
  }
  locations: { id: number; short: string; long: string | null }[]
  nodes: InfraNode[]
  servers: InfraServer[]
  database_hosts: InfraHost[]
  bottlenecks: Issue[]
}

type Selection = { kind: 'node' | 'server' | 'host'; id: number } | null

const MiB = 1024 * 1024
const NODE_R = 26
const DOT_R = 4.5
const DOT_STEP = 9
const MAX_DOTS = 80

// ---------------------------------------------------------------- layout

interface Pt {
  x: number
  y: number
}

interface Layout {
  nodes: Map<number, Pt & { angle: number }>
  clusters: Map<number, Pt & { r: number }>
  servers: Map<number, Pt>
  hidden: Map<number, number>
  hosts: Map<number, Pt>
  locations: { id: number; label: string; angle: number; r: number }[]
  box: { x: number; y: number; w: number; h: number }
}

/** Places the dots of a cluster on a sunflower spiral, which packs evenly. */
function spiral(i: number): Pt {
  const r = DOT_STEP * Math.sqrt(i + 0.5)
  const a = i * 2.39996323
  return { x: r * Math.cos(a), y: r * Math.sin(a) }
}

function clusterRadius(n: number) {
  return n === 0 ? 0 : DOT_STEP * Math.sqrt(Math.min(n, MAX_DOTS) - 0.5) + DOT_R + 4
}

function computeLayout(m: InfraMap, showServers: boolean, showHosts: boolean): Layout {
  const locOrder = new Map(m.locations.map((l, i) => [l.id, i]))
  const nodes = [...m.nodes].sort((a, b) => (locOrder.get(a.location_id) ?? 0) - (locOrder.get(b.location_id) ?? 0) || a.name.localeCompare(b.name))
  const byNode = new Map<number, InfraServer[]>()
  for (const s of m.servers) byNode.set(s.node_id, [...(byNode.get(s.node_id) ?? []), s])

  // Slots around the ring, with a gap between locations.
  const groups = new Set(nodes.map((n) => n.location_id)).size
  const gap = groups > 1 ? 0.7 : 0
  const slots = Math.max(1, nodes.length + groups * gap)
  const maxCluster = showServers ? Math.max(0, ...nodes.map((n) => clusterRadius(byNode.get(n.id)?.length ?? 0))) : 0
  const offset = NODE_R + 34 + maxCluster
  const perSlot = Math.max(150, 2 * maxCluster + 36)
  const ring = Math.max(nodes.length <= 1 ? 150 : 190, (slots * perSlot) / (2 * Math.PI) - (showServers ? offset : 0))

  const out: Layout = { nodes: new Map(), clusters: new Map(), servers: new Map(), hidden: new Map(), hosts: new Map(), locations: [], box: { x: 0, y: 0, w: 0, h: 0 } }
  let slot = 0
  let prevLoc: number | null = null
  const locAngles = new Map<number, number[]>()
  for (const n of nodes) {
    if (prevLoc !== null && prevLoc !== n.location_id) slot += gap
    prevLoc = n.location_id
    const angle = -Math.PI / 2 + (slot / slots) * 2 * Math.PI
    slot++
    const p = { x: ring * Math.cos(angle), y: ring * Math.sin(angle), angle }
    out.nodes.set(n.id, p)
    locAngles.set(n.location_id, [...(locAngles.get(n.location_id) ?? []), angle])
    const list = byNode.get(n.id) ?? []
    if (showServers && list.length > 0) {
      const cr = clusterRadius(list.length)
      const d = ring + NODE_R + 30 + cr
      const c = { x: d * Math.cos(angle), y: d * Math.sin(angle), r: cr }
      out.clusters.set(n.id, c)
      // Running servers first so the busiest part of the cluster sits
      // closest to the node.
      const sorted = [...list].sort((a, b) => stateRank(a.state) - stateRank(b.state) || a.name.localeCompare(b.name))
      sorted.slice(0, MAX_DOTS).forEach((s, i) => {
        const q = spiral(i)
        out.servers.set(s.id, { x: c.x + q.x, y: c.y + q.y })
      })
      if (list.length > MAX_DOTS) out.hidden.set(n.id, list.length - MAX_DOTS)
    }
  }
  const outer = ring + (showServers ? NODE_R + 30 + 2 * maxCluster : NODE_R) + 34
  for (const l of m.locations) {
    const angles = locAngles.get(l.id)
    if (!angles) continue
    const mid = angles.reduce((a, b) => a + b, 0) / angles.length
    out.locations.push({ id: l.id, label: l.long ? `${l.short} · ${l.long}` : l.short, angle: mid, r: outer })
  }

  if (showHosts) {
    const perNode = new Map<number, number>()
    const loose = m.database_hosts.filter((h) => h.node_id === null || !out.nodes.has(h.node_id))
    for (const h of m.database_hosts) {
      const np = h.node_id !== null ? out.nodes.get(h.node_id) : undefined
      if (!np) continue
      const i = perNode.get(h.node_id!) ?? 0
      perNode.set(h.node_id!, i + 1)
      // Inside the ring, a little to the side of the panel link.
      const a = np.angle + 0.22 + i * 0.14
      const r = ring - 62
      out.hosts.set(h.id, { x: r * Math.cos(a), y: r * Math.sin(a) })
    }
    loose.forEach((h, i) => {
      const a = Math.PI / 2 + (i - (loose.length - 1) / 2) * 0.5
      out.hosts.set(h.id, { x: 78 * Math.cos(a), y: 78 * Math.sin(a) })
    })
  }

  // Fit the view box to what is drawn.
  let x0 = -40
  let y0 = -40
  let x1 = 40
  let y1 = 40
  const grow = (x: number, y: number, rx: number, ry = rx) => {
    x0 = Math.min(x0, x - rx)
    x1 = Math.max(x1, x + rx)
    y0 = Math.min(y0, y - ry)
    y1 = Math.max(y1, y + ry)
  }
  for (const p of out.nodes.values()) {
    grow(p.x, p.y, NODE_R + 12)
    grow(p.x, p.y + NODE_R + 20, 80, 10) // name
  }
  for (const c of out.clusters.values()) grow(c.x, c.y, c.r + 4, c.r + 16)
  for (const p of out.hosts.values()) grow(p.x, p.y + 6, 40, 20)
  for (const l of out.locations) {
    const x = l.r * Math.cos(l.angle)
    const y = l.r * Math.sin(l.angle)
    const w = l.label.length * 7.5
    const c = Math.cos(l.angle)
    grow(Math.abs(c) < 0.3 ? x : c > 0 ? x + w / 2 : x - w / 2, y, w / 2 + 4, 10)
  }
  const pad = 24
  out.box = { x: x0 - pad, y: y0 - pad, w: x1 - x0 + 2 * pad, h: y1 - y0 + 2 * pad }
  return out
}

function stateRank(s: string) {
  return s === 'running' ? 0 : s === 'starting' || s === 'stopping' ? 1 : s === 'offline' ? 2 : 3
}

// ---------------------------------------------------------------- colours

const statusStroke: Record<NodeStatus, string> = {
  online: 'stroke-emerald-400',
  maintenance: 'stroke-amber-400',
  offline: 'stroke-rose-500',
  unknown: 'stroke-zinc-500',
}
const statusFill: Record<NodeStatus, string> = {
  online: 'fill-emerald-400',
  maintenance: 'fill-amber-400',
  offline: 'fill-rose-500',
  unknown: 'fill-zinc-500',
}

function loadStroke(load: number) {
  return load >= 0.95 ? 'stroke-rose-500' : load >= 0.85 ? 'stroke-amber-400' : 'stroke-emerald-400'
}

function serverFill(s: InfraServer) {
  if (s.status === 'suspended') return 'fill-rose-400/70'
  if (s.state === 'running') return 'fill-emerald-400'
  if (s.state === 'starting' || s.state === 'stopping') return 'fill-amber-400'
  if (s.state === 'offline') return 'fill-zinc-500'
  return 'fill-zinc-700'
}

function pct(v: number) {
  return `${Math.round(v * 100)}%`
}

function rate(v: number | null | undefined) {
  return v === null || v === undefined ? '–' : `${bytes(v)}/s`
}

/** Line width for a link carrying v bytes per second. */
function trafficWidth(v: number | null) {
  if (!v || v <= 0) return 1.5
  return Math.min(7, 1.5 + Math.log10(1 + v / 1024) * 1.4)
}

// ---------------------------------------------------------------- page

export function AdminInfrastructure() {
  const { t } = useTranslation('infra')
  const q = useQuery<Data<InfraMap>>(`${P}/infrastructure`, { interval: 15_000 })
  const refresh = useAction()
  const [sel, setSel] = useState<Selection>(null)
  const mapRef = useRef<HTMLDivElement>(null)
  const m = q.data?.data

  const select = useCallback((s: Selection, scroll = false) => {
    setSel(s)
    if (scroll) mapRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }, [])

  if (q.loading && !m) return <Loading />
  if (!m) return <ErrorText>{q.error?.message}</ErrorText>

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold text-fg">{t('title')}</h2>
          <p className="mt-0.5 text-sm text-zinc-400">{t('subtitle')}</p>
        </div>
        <div className="flex items-center gap-3">
          <span className="text-xs text-zinc-500">{t('updated', { time: relative(m.generated_at) })}</span>
          {m.health_enabled && (
            <Button
              size="sm"
              busy={refresh.busy}
              onClick={() =>
                void refresh.run(async () => {
                  await api.post(`${P}/nodes/health/refresh`)
                  await q.reload()
                })
              }
            >
              {t('refresh')}
            </Button>
          )}
        </div>
      </div>
      <ErrorText>{refresh.error ?? q.error?.message}</ErrorText>

      {(!m.health_enabled || !m.stats_enabled) && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-amber-400/30 bg-amber-400/10 px-5 py-3 text-sm text-zinc-200">
          <div className="space-y-1">
            {!m.health_enabled && <p>{t('healthOff')}</p>}
            {!m.stats_enabled && <p>{t('statsOff')}</p>}
          </div>
          <Link to="/admin/settings" className="text-ember-400 hover:underline">
            {t('openSettings')}
          </Link>
        </div>
      )}

      <SummaryRow m={m} />

      {m.nodes.length === 0 ? (
        <Card>
          <Empty title={t('empty')} body={t('emptyBody')} />
        </Card>
      ) : (
        <>
          <div ref={mapRef} className="scroll-mt-4">
            <MapView m={m} sel={sel} onSelect={select} />
          </div>
          <Bottlenecks m={m} onSelect={(s) => select(s, true)} />
          <Network m={m} onSelect={(s) => select(s, true)} />
        </>
      )}
    </div>
  )
}

function SummaryRow({ m }: { m: InfraMap }) {
  const { t } = useTranslation('infra')
  const s = m.summary
  const tile = (label: string, value: ReactNode, sub?: ReactNode, tone = 'text-fg') => (
    <div className="glass rounded-2xl p-4">
      <p className="text-xs tracking-wide text-zinc-500 uppercase">{label}</p>
      <p className={`mt-1.5 text-xl font-semibold tabular-nums ${tone}`}>{value}</p>
      {sub && <p className="mt-0.5 text-xs text-zinc-500">{sub}</p>}
    </div>
  )
  return (
    <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
      {tile(t('summary.nodes'), `${s.nodes_online} / ${s.nodes}`, undefined, s.nodes_offline > 0 ? 'text-rose-400' : 'text-fg')}
      {tile(t('summary.servers'), `${s.servers_running} / ${s.servers}`)}
      {tile(t('summary.traffic'), `↓ ${rate(s.rx_rate)}`, `↑ ${rate(s.tx_rate)}`)}
      {tile(
        t('summary.bottlenecks'),
        s.critical > 0 ? t('summary.bottlenecksValue', { count: s.critical }) : s.warnings > 0 ? t('summary.warnings', { count: s.warnings }) : t('summary.none'),
        s.critical > 0 && s.warnings > 0 ? t('summary.warnings', { count: s.warnings }) : undefined,
        s.critical > 0 ? 'text-rose-400' : s.warnings > 0 ? 'text-amber-300' : 'text-emerald-400',
      )}
    </div>
  )
}

// ---------------------------------------------------------------- map

interface View {
  x: number
  y: number
  k: number
}

const FIT: View = { x: 0, y: 0, k: 1 }

function MapView({ m, sel, onSelect }: { m: InfraMap; sel: Selection; onSelect: (s: Selection) => void }) {
  const { t } = useTranslation('infra')
  const mask = useMaskIps()
  const [showServers, setShowServers] = useState(true)
  const [showHosts, setShowHosts] = useState(true)
  const [showLatency, setShowLatency] = useState(true)
  const [search, setSearch] = useState('')
  const [full, setFull] = useState(false)
  const layout = useMemo(() => computeLayout(m, showServers, showHosts), [m, showServers, showHosts])
  const svgRef = useRef<SVGSVGElement>(null)
  const drag = useRef<{ pointers: Map<number, Pt>; start: View; origin: Pt; dist: number; moved: boolean } | null>(null)
  const nodesById = useMemo(() => new Map(m.nodes.map((n) => [n.id, n])), [m.nodes])
  const serversById = useMemo(() => new Map(m.servers.map((s) => [s.id, s])), [m.servers])
  const hostsById = useMemo(() => new Map(m.database_hosts.map((h) => [h.id, h])), [m.database_hosts])

  // The layout grows with the number of nodes; the view goes back to fit
  // the whole map when its size changes.
  const box = layout.box
  const [viewState, setViewState] = useState<{ w: number; v: View }>({ w: box.w, v: FIT })
  const view = viewState.w === box.w ? viewState.v : FIT
  const setView = useCallback(
    (v: View | ((prev: View) => View)) => setViewState((s) => ({ w: box.w, v: typeof v === 'function' ? v(s.w === box.w ? s.v : FIT) : v })),
    [box.w],
  )
  const reset = useCallback(() => setView(FIT), [setView])

  const zoomAt = useCallback(
    (factor: number, at?: Pt) => {
      setView((v) => {
        const k = Math.min(6, Math.max(0.4, v.k * factor))
        const c = at ?? { x: 0, y: 0 }
        // Keep the point under the cursor where it is.
        return { k, x: c.x - ((c.x - v.x) * k) / v.k, y: c.y - ((c.y - v.y) * k) / v.k }
      })
    },
    [setView],
  )

  /** Converts a client position into the map's coordinates (before the view transform). */
  const toMap = useCallback(
    (cx: number, cy: number): Pt => {
      const svg = svgRef.current
      if (!svg) return { x: 0, y: 0 }
      const r = svg.getBoundingClientRect()
      const scale = Math.max(box.w / r.width, box.h / r.height)
      const ox = box.x + box.w / 2 - (r.width * scale) / 2
      const oy = box.y + box.h / 2 - (r.height * scale) / 2
      return { x: ox + (cx - r.left) * scale, y: oy + (cy - r.top) * scale }
    },
    [box],
  )

  // Ctrl/Cmd + wheel zooms; a plain wheel keeps scrolling the page.
  useEffect(() => {
    const svg = svgRef.current
    if (!svg) return
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey && !full) return
      e.preventDefault()
      zoomAt(Math.exp(-e.deltaY * 0.0025), toMap(e.clientX, e.clientY))
    }
    svg.addEventListener('wheel', onWheel, { passive: false })
    return () => svg.removeEventListener('wheel', onWheel)
  }, [zoomAt, toMap, full])

  useEffect(() => {
    if (!full) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setFull(false)
    window.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', onKey)
      document.body.style.overflow = prev
    }
  }, [full])

  const onPointerDown = (e: React.PointerEvent<SVGSVGElement>) => {
    const p = toMap(e.clientX, e.clientY)
    if (!drag.current) drag.current = { pointers: new Map(), start: view, origin: p, dist: 0, moved: false }
    drag.current.pointers.set(e.pointerId, p)
    if (drag.current.pointers.size === 2) {
      const [a, b] = [...drag.current.pointers.values()]
      drag.current.dist = Math.hypot(a.x - b.x, a.y - b.y)
      drag.current.start = view
      drag.current.origin = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
    }
  }
  const onPointerMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const d = drag.current
    if (!d || !d.pointers.has(e.pointerId)) return
    const p = toMap(e.clientX, e.clientY)
    d.pointers.set(e.pointerId, p)
    if (d.pointers.size === 1) {
      const dx = p.x - d.origin.x
      const dy = p.y - d.origin.y
      if (!d.moved && Math.hypot(dx, dy) < 4 * (box.w / 800)) return
      if (!d.moved) (e.currentTarget as SVGSVGElement).setPointerCapture(e.pointerId)
      d.moved = true
      setView({ ...d.start, x: d.start.x + dx, y: d.start.y + dy })
    } else if (d.pointers.size === 2 && d.dist > 0) {
      const [a, b] = [...d.pointers.values()]
      const dist = Math.hypot(a.x - b.x, a.y - b.y)
      const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
      const k = Math.min(6, Math.max(0.4, (d.start.k * dist) / d.dist))
      const o = d.origin
      d.moved = true
      setView({ k, x: mid.x - ((o.x - d.start.x) * k) / d.start.k, y: mid.y - ((o.y - d.start.y) * k) / d.start.k })
    }
  }
  const onPointerUp = (e: React.PointerEvent<SVGSVGElement>) => {
    const d = drag.current
    if (!d) return
    d.pointers.delete(e.pointerId)
    if (d.pointers.size === 0) {
      // Let the click that ends a drag through only when nothing moved.
      const moved = d.moved
      drag.current = null
      if (moved) {
        const swallow = (ev: Event) => {
          ev.stopPropagation()
          ev.preventDefault()
        }
        window.addEventListener('click', swallow, { capture: true, once: true })
        setTimeout(() => window.removeEventListener('click', swallow, { capture: true }), 0)
      }
    } else {
      const [p] = [...d.pointers.values()]
      d.start = view
      d.origin = p
    }
  }

  // What is related to the selection, so the rest can be dimmed.
  const focus = useMemo(() => {
    if (!sel) return null
    const nodes = new Set<number>()
    const servers = new Set<number>()
    const hosts = new Set<number>()
    if (sel.kind === 'node') {
      nodes.add(sel.id)
      m.servers.filter((s) => s.node_id === sel.id).forEach((s) => servers.add(s.id))
      m.database_hosts.filter((h) => h.node_id === sel.id).forEach((h) => hosts.add(h.id))
    } else if (sel.kind === 'server') {
      const s = serversById.get(sel.id)
      servers.add(sel.id)
      if (s) {
        nodes.add(s.node_id)
        s.database_host_ids.forEach((h) => hosts.add(h))
      }
    } else {
      hosts.add(sel.id)
      const h = hostsById.get(sel.id)
      if (h?.node_id) nodes.add(h.node_id)
      m.servers.filter((s) => s.database_host_ids.includes(sel.id)).forEach((s) => {
        servers.add(s.id)
        nodes.add(s.node_id)
      })
    }
    return { nodes, servers, hosts }
  }, [sel, m, serversById, hostsById])

  const term = search.trim().toLowerCase()
  const matches = useMemo(() => {
    if (!term) return null
    return {
      nodes: new Set(m.nodes.filter((n) => n.name.toLowerCase().includes(term) || n.fqdn.toLowerCase().includes(term)).map((n) => n.id)),
      servers: new Set(
        m.servers.filter((s) => s.name.toLowerCase().includes(term) || s.identifier.includes(term) || s.address.toLowerCase().includes(term)).map((s) => s.id),
      ),
    }
  }, [term, m])

  const dim = (kind: 'node' | 'server' | 'host', id: number) => {
    if (matches) return kind === 'node' ? !matches.nodes.has(id) : kind === 'server' ? !matches.servers.has(id) : true
    if (!focus) return false
    return kind === 'node' ? !focus.nodes.has(id) : kind === 'server' ? !focus.servers.has(id) : !focus.hosts.has(id)
  }
  const isSel = (kind: 'node' | 'server' | 'host', id: number) => sel?.kind === kind && sel.id === id

  const activate = (s: Selection) => (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      onSelect(s)
    }
  }

  const firstMatch = () => {
    if (!matches) return
    const n = [...matches.nodes][0]
    if (n !== undefined) return onSelect({ kind: 'node', id: n })
    const s = [...matches.servers][0]
    if (s !== undefined) onSelect({ kind: 'server', id: s })
  }

  const toggle = (on: boolean, set: (v: boolean) => void, label: string) => (
    <button
      type="button"
      aria-pressed={on}
      onClick={() => set(!on)}
      className={`rounded-lg border px-2.5 py-1 text-xs transition max-md:min-h-9 ${on ? 'border-ember-500/40 bg-ember-500/15 text-ember-300' : 'border-tint/10 text-zinc-400 hover:text-zinc-200'}`}
    >
      {label}
    </button>
  )

  const iconBtn = (label: string, onClick: () => void, path: ReactNode) => (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      className="grid size-9 place-items-center rounded-lg border border-tint/10 bg-ink-850/90 text-zinc-300 backdrop-blur hover:text-fg"
    >
      <svg viewBox="0 0 24 24" className="size-4" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        {path}
      </svg>
    </button>
  )

  return (
    <div className={full ? 'fixed inset-0 z-50 flex flex-col bg-ink-900 p-3 md:p-5' : 'glass overflow-hidden rounded-2xl'}>
      <div className={`flex flex-wrap items-center gap-2 ${full ? 'pb-3' : 'border-b border-tint/[0.06] px-4 py-3'}`}>
        <input
          type="search"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && firstMatch()}
          placeholder={t('map.search')}
          aria-label={t('map.search')}
          className="w-full rounded-lg border border-tint/10 bg-ink-800 px-3 py-1.5 text-sm text-zinc-100 outline-none placeholder:text-zinc-500 focus:border-ember-500 sm:w-56 max-md:min-h-9"
        />
        <div className="flex flex-wrap gap-2">
          {toggle(showServers, setShowServers, t('map.showServers'))}
          {toggle(showHosts, setShowHosts, t('map.showDatabases'))}
          {toggle(showLatency, setShowLatency, t('map.showLatency'))}
        </div>
        <p className="ms-auto hidden text-xs text-zinc-500 lg:block">{t('map.hint')}</p>
      </div>

      <div className={`flex ${full ? 'min-h-0 flex-1' : ''} flex-col lg:flex-row`}>
        <div className={`relative min-w-0 flex-1 ${full ? 'min-h-0' : ''}`}>
          <svg
            ref={svgRef}
            role="group"
            aria-label={t('map.label')}
            viewBox={`${box.x} ${box.y} ${box.w} ${box.h}`}
            className={`block w-full touch-none select-none ${full ? 'h-full' : 'h-[380px] sm:h-[540px] lg:h-[620px]'} cursor-grab active:cursor-grabbing`}
            onPointerDown={onPointerDown}
            onPointerMove={onPointerMove}
            onPointerUp={onPointerUp}
            onPointerCancel={onPointerUp}
            onClick={(e) => e.target === e.currentTarget && onSelect(null)}
          >
            <style>{`
              @keyframes phx-flow { to { stroke-dashoffset: -24; } }
              .phx-flow { stroke-dasharray: 6 6; animation: phx-flow 1.2s linear infinite; }
              @keyframes phx-pulse { 0%, 100% { opacity: .15; } 50% { opacity: .55; } }
              .phx-pulse { animation: phx-pulse 1.8s ease-in-out infinite; }
              @media (prefers-reduced-motion: reduce) { .phx-flow, .phx-pulse { animation: none; } }
            `}</style>
            <g transform={`translate(${view.x} ${view.y}) scale(${view.k})`}>
              <rect x={box.x - box.w} y={box.y - box.h} width={box.w * 3} height={box.h * 3} fill="transparent" onClick={() => onSelect(null)} />
              {/* Location labels */}
              {layout.locations.map((l) => {
                const x = l.r * Math.cos(l.angle)
                const y = l.r * Math.sin(l.angle)
                const anchor = Math.abs(Math.cos(l.angle)) < 0.3 ? 'middle' : Math.cos(l.angle) > 0 ? 'start' : 'end'
                return (
                  <text key={l.id} x={x} y={y} textAnchor={anchor} dominantBaseline="middle" className="fill-zinc-500 text-[11px] font-medium tracking-wider uppercase">
                    {l.label}
                  </text>
                )
              })}

              {/* Panel to node links */}
              {m.nodes.map((n) => {
                const p = layout.nodes.get(n.id)
                if (!p) return null
                const len = Math.hypot(p.x, p.y)
                const ux = p.x / len
                const uy = p.y / len
                const x1 = ux * 36
                const y1 = uy * 36
                const x2 = p.x - ux * (NODE_R + 6)
                const y2 = p.y - uy * (NODE_R + 6)
                const faded = dim('node', n.id)
                const w = trafficWidth((n.rx_rate ?? 0) + (n.tx_rate ?? 0))
                return (
                  <g key={n.id} className={`transition-opacity ${faded ? 'opacity-20' : ''}`}>
                    <line x1={x1} y1={y1} x2={x2} y2={y2} className="stroke-tint/10" strokeWidth={w + 4} strokeLinecap="round" />
                    <line
                      x1={x1}
                      y1={y1}
                      x2={x2}
                      y2={y2}
                      strokeWidth={w}
                      strokeLinecap="round"
                      className={`${statusStroke[n.status]} ${n.status === 'online' ? 'phx-flow' : ''}`}
                      strokeDasharray={n.status === 'offline' || n.status === 'unknown' ? '3 6' : undefined}
                      opacity={n.status === 'online' ? 0.85 : 0.7}
                    />
                    {showLatency && n.latency_ms !== null && n.status !== 'offline' && (
                      <LinkLabel x={(x1 + x2) / 2} y={(y1 + y2) / 2} text={`${n.latency_ms} ms`} warn={n.latency_ms >= 1000 ? 'crit' : n.latency_ms >= 300 ? 'warn' : undefined} />
                    )}
                    {n.status === 'offline' && <LinkLabel x={(x1 + x2) / 2} y={(y1 + y2) / 2} text="✕" warn="crit" />}
                  </g>
                )
              })}

              {/* Node to server cluster links */}
              {showServers &&
                m.nodes.map((n) => {
                  const p = layout.nodes.get(n.id)
                  const c = layout.clusters.get(n.id)
                  if (!p || !c) return null
                  const len = Math.hypot(c.x - p.x, c.y - p.y)
                  const ux = (c.x - p.x) / len
                  const uy = (c.y - p.y) / len
                  return (
                    <g key={n.id} className={`transition-opacity ${dim('node', n.id) && !(focus?.servers.size && m.servers.some((s) => s.node_id === n.id && focus.servers.has(s.id))) ? 'opacity-20' : ''}`}>
                      <line x1={p.x + ux * (NODE_R + 4)} y1={p.y + uy * (NODE_R + 4)} x2={c.x - ux * (c.r - 2)} y2={c.y - uy * (c.r - 2)} className="stroke-zinc-600" strokeWidth={1.5} />
                      <circle cx={c.x} cy={c.y} r={c.r} className="fill-tint/[0.02] stroke-tint/10" strokeDasharray="2 4" />
                    </g>
                  )
                })}

              {/* Database host links */}
              {showHosts &&
                m.database_hosts.map((h) => {
                  const hp = layout.hosts.get(h.id)
                  if (!hp) return null
                  const np = h.node_id !== null ? layout.nodes.get(h.node_id) : undefined
                  const lines: ReactNode[] = []
                  if (np) lines.push(<line key="n" x1={hp.x} y1={hp.y} x2={np.x} y2={np.y} className="stroke-sky-400/50" strokeWidth={1.25} strokeDasharray="4 4" />)
                  else lines.push(<line key="p" x1={hp.x} y1={hp.y} x2={0} y2={0} className="stroke-sky-400/40" strokeWidth={1.25} strokeDasharray="4 4" />)
                  // Which servers use the host: only for the selection, or the map turns into a web.
                  if (focus && (isSel('host', h.id) || (sel?.kind === 'server' && focus.hosts.has(h.id)))) {
                    for (const s of m.servers) {
                      if (!s.database_host_ids.includes(h.id) || !focus.servers.has(s.id)) continue
                      const sp = layout.servers.get(s.id) ?? layout.nodes.get(s.node_id)
                      if (sp) lines.push(<line key={`s${s.id}`} x1={hp.x} y1={hp.y} x2={sp.x} y2={sp.y} className="stroke-sky-400" strokeWidth={1} />)
                    }
                  }
                  return (
                    <g key={h.id} className={`transition-opacity ${dim('host', h.id) ? 'opacity-15' : ''}`}>
                      {lines}
                    </g>
                  )
                })}

              {/* Panel */}
              <g>
                <circle r={34} className="fill-ember-500/15 stroke-ember-500" strokeWidth={2} />
                <svg x={-11} y={-16} width={22} height={22} viewBox="0 0 24 24" className="text-ember-400" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
                  <rect x="3" y="4" width="18" height="12" rx="2" />
                  <path d="M8 20h8M12 16v4" />
                </svg>
                <text y={17} textAnchor="middle" className="fill-zinc-200 text-[9px] font-semibold tracking-wider uppercase">
                  {t('map.panel')}
                </text>
              </g>

              {/* Database hosts */}
              {showHosts &&
                m.database_hosts.map((h) => {
                  const p = layout.hosts.get(h.id)
                  if (!p) return null
                  const full = h.max_databases ? h.databases / h.max_databases : 0
                  return (
                    <g
                      key={h.id}
                      role="button"
                      tabIndex={0}
                      aria-label={t('map.hostTitle', { name: h.name })}
                      aria-pressed={isSel('host', h.id)}
                      transform={`translate(${p.x} ${p.y})`}
                      className={`cursor-pointer outline-none transition-opacity ${dim('host', h.id) ? 'opacity-25' : ''} [&:focus-visible>rect]:stroke-ember-400`}
                      onClick={(e) => {
                        e.stopPropagation()
                        onSelect({ kind: 'host', id: h.id })
                      }}
                      onKeyDown={activate({ kind: 'host', id: h.id })}
                    >
                      <title>{t('map.hostTitle', { name: h.name })}</title>
                      <rect
                        x={-11}
                        y={-11}
                        width={22}
                        height={22}
                        rx={5}
                        className={`fill-ink-850 ${isSel('host', h.id) ? 'stroke-ember-400' : full >= 1 ? 'stroke-rose-500' : full >= 0.85 ? 'stroke-amber-400' : 'stroke-sky-400'}`}
                        strokeWidth={isSel('host', h.id) ? 2.5 : 1.5}
                      />
                      <svg x={-7} y={-7} width={14} height={14} viewBox="0 0 24 24" className="text-sky-400" fill="none" stroke="currentColor" strokeWidth={2.2} strokeLinecap="round">
                        <ellipse cx="12" cy="5" rx="8" ry="3" />
                        <path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />
                      </svg>
                      <text y={22} textAnchor="middle" className="fill-zinc-400 text-[9px]">
                        {h.name}
                      </text>
                    </g>
                  )
                })}

              {/* Servers */}
              {showServers &&
                m.servers.map((s) => {
                  const p = layout.servers.get(s.id)
                  if (!p) return null
                  const selected = isSel('server', s.id)
                  return (
                    <g
                      key={s.id}
                      role="button"
                      tabIndex={0}
                      aria-label={t('map.serverTitle', { name: s.name, state: t(`state.${stateKey(s.state)}`) })}
                      aria-pressed={selected}
                      className={`cursor-pointer outline-none transition-opacity ${dim('server', s.id) ? 'opacity-20' : ''} [&:focus-visible>circle]:stroke-ember-400`}
                      onClick={(e) => {
                        e.stopPropagation()
                        onSelect({ kind: 'server', id: s.id })
                      }}
                      onKeyDown={activate({ kind: 'server', id: s.id })}
                    >
                      <title>{`${s.name} · ${t(`state.${stateKey(s.state)}`)}${s.address ? ` · ${mask(s.address)}` : ''}`}</title>
                      <circle cx={p.x} cy={p.y} r={DOT_R + 3} fill="transparent" />
                      <circle cx={p.x} cy={p.y} r={selected ? DOT_R + 1.5 : DOT_R} className={`${serverFill(s)} ${selected ? 'stroke-ember-400' : 'stroke-transparent'}`} strokeWidth={2} />
                    </g>
                  )
                })}
              {showServers &&
                [...layout.hidden].map(([nodeId, count]) => {
                  const c = layout.clusters.get(nodeId)
                  if (!c) return null
                  return (
                    <text key={nodeId} x={c.x} y={c.y + c.r + 12} textAnchor="middle" className="fill-zinc-500 text-[10px]">
                      {t('map.more', { count })}
                    </text>
                  )
                })}

              {/* Nodes */}
              {m.nodes.map((n) => {
                const p = layout.nodes.get(n.id)
                if (!p) return null
                const selected = isSel('node', n.id)
                const load = Math.min(1, n.load)
                const ring = 2 * Math.PI * (NODE_R + 5)
                const status = t(`status.${n.status}`)
                return (
                  <g
                    key={n.id}
                    role="button"
                    tabIndex={0}
                    aria-label={t('map.nodeTitle', { name: n.name, status, servers: n.servers })}
                    aria-pressed={selected}
                    transform={`translate(${p.x} ${p.y})`}
                    className={`cursor-pointer outline-none transition-opacity ${dim('node', n.id) ? 'opacity-25' : ''} [&:focus-visible>.phx-node]:stroke-ember-400`}
                    onClick={(e) => {
                      e.stopPropagation()
                      onSelect({ kind: 'node', id: n.id })
                    }}
                    onKeyDown={activate({ kind: 'node', id: n.id })}
                  >
                    <title>{t('map.nodeTitle', { name: n.name, status, servers: n.servers })}</title>
                    {n.status === 'offline' && <circle r={NODE_R + 12} className="phx-pulse fill-rose-500" />}
                    {selected && <circle r={NODE_R + 11} className="fill-none stroke-ember-400" strokeWidth={2} />}
                    {/* Load ring */}
                    <circle r={NODE_R + 5} className="fill-none stroke-tint/10" strokeWidth={4} />
                    {n.load > 0 && (
                      <circle
                        r={NODE_R + 5}
                        className={`fill-none ${loadStroke(n.load)}`}
                        strokeWidth={4}
                        strokeLinecap="round"
                        strokeDasharray={`${ring * load} ${ring}`}
                        transform="rotate(-90)"
                      />
                    )}
                    <circle r={NODE_R} className={`phx-node fill-ink-850 ${statusStroke[n.status]}`} strokeWidth={2} />
                    <svg x={-10} y={-15} width={20} height={20} viewBox="0 0 24 24" className="text-zinc-300" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
                      <rect x="3" y="3" width="18" height="7" rx="1.5" />
                      <rect x="3" y="14" width="18" height="7" rx="1.5" />
                      <path d="M7 6.5h.01M7 17.5h.01" />
                    </svg>
                    <text y={15} textAnchor="middle" className="fill-zinc-400 text-[9px] tabular-nums">
                      {n.servers}
                    </text>
                    <circle cx={NODE_R * 0.72} cy={-NODE_R * 0.72} r={5.5} className={`${statusFill[n.status]} stroke-ink-900`} strokeWidth={2} />
                    <NodeName n={n} />
                  </g>
                )
              })}
            </g>
          </svg>

          <div className="absolute end-3 top-3 flex flex-col gap-1.5">
            {iconBtn(t('map.zoomIn'), () => zoomAt(1.3), <path d="M12 5v14M5 12h14" />)}
            {iconBtn(t('map.zoomOut'), () => zoomAt(1 / 1.3), <path d="M5 12h14" />)}
            {iconBtn(
              t('map.reset'),
              reset,
              <>
                <circle cx="12" cy="12" r="7" />
                <path d="M12 2v4M12 18v4M2 12h4M18 12h4" />
              </>,
            )}
            {iconBtn(
              full ? t('map.exitFullscreen') : t('map.fullscreen'),
              () => setFull((f) => !f),
              full ? <path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5" /> : <path d="M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5" />,
            )}
          </div>
          <Legend />
        </div>

        <aside className={`border-tint/[0.06] max-lg:border-t lg:w-80 lg:shrink-0 lg:border-s ${full ? 'overflow-y-auto max-lg:max-h-[45vh]' : 'lg:max-h-[620px] lg:overflow-y-auto'}`}>
          <Details m={m} sel={sel} onSelect={onSelect} nodesById={nodesById} serversById={serversById} hostsById={hostsById} />
        </aside>
      </div>
    </div>
  )
}

function NodeName({ n }: { n: InfraNode }) {
  // Names go below the node; long ones are shortened (the full name is in
  // the title and the details).
  const name = n.name.length > 22 ? `${n.name.slice(0, 21)}…` : n.name
  return (
    <>
      <text y={NODE_R + 20} textAnchor="middle" className="fill-ink-900 stroke-ink-900 text-[12px] font-medium" strokeWidth={4} strokeLinejoin="round">
        {name}
      </text>
      <text y={NODE_R + 20} textAnchor="middle" className="fill-zinc-100 text-[12px] font-medium">
        {name}
      </text>
    </>
  )
}

function LinkLabel({ x, y, text, warn }: { x: number; y: number; text: string; warn?: 'warn' | 'crit' }) {
  const w = text.length * 5.6 + 10
  return (
    <g transform={`translate(${x} ${y})`}>
      <rect x={-w / 2} y={-8} width={w} height={16} rx={8} className={`fill-ink-850 ${warn === 'crit' ? 'stroke-rose-500/60' : warn ? 'stroke-amber-400/60' : 'stroke-tint/10'}`} />
      <text textAnchor="middle" dominantBaseline="central" className={`text-[9.5px] tabular-nums ${warn === 'crit' ? 'fill-rose-400' : warn ? 'fill-amber-300' : 'fill-zinc-400'}`}>
        {text}
      </text>
    </g>
  )
}

function stateKey(s: string): 'running' | 'starting' | 'stopping' | 'offline' | 'unknown' {
  return s === 'running' || s === 'starting' || s === 'stopping' || s === 'offline' ? s : 'unknown'
}

function Legend() {
  const { t } = useTranslation('infra')
  const [open, setOpen] = useState(false)
  const dot = (cls: string) => <span className={`inline-block size-2.5 shrink-0 rounded-full ${cls}`} />
  return (
    <div className="absolute start-3 bottom-3 max-w-[16rem] text-xs">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="rounded-lg border border-tint/10 bg-ink-850/90 px-2.5 py-1.5 text-zinc-300 backdrop-blur hover:text-fg max-md:min-h-9"
      >
        {t('legend.title')}
      </button>
      {open && (
        <ul className="mt-1.5 space-y-1.5 rounded-xl border border-tint/10 bg-ink-850/95 p-3 text-zinc-300 backdrop-blur">
          <li className="flex items-center gap-2">{dot('bg-emerald-400')}{t('legend.online')}</li>
          <li className="flex items-center gap-2">{dot('bg-amber-400')}{t('legend.maintenance')}</li>
          <li className="flex items-center gap-2">{dot('bg-rose-500')}{t('legend.offline')}</li>
          <li className="flex items-center gap-2">{dot('bg-zinc-500')}{t('legend.unknown')}</li>
          <li className="flex items-center gap-2">
            <span className="inline-block size-3 shrink-0 rounded-full border-2 border-emerald-400 border-e-amber-400 border-b-rose-500" />
            {t('legend.load')}
          </li>
          <li className="flex items-center gap-2 pt-1">{dot('size-2 bg-emerald-400')}{t('legend.running')}</li>
          <li className="flex items-center gap-2">{dot('size-2 bg-amber-400')}{t('legend.starting')}</li>
          <li className="flex items-center gap-2">{dot('size-2 bg-zinc-500')}{t('legend.stopped')}</li>
          <li className="flex items-center gap-2">
            <span className="inline-block size-2.5 shrink-0 rounded-[3px] border border-sky-400" />
            {t('legend.database')}
          </li>
          <li className="flex items-center gap-2">
            <span className="inline-block h-1 w-4 shrink-0 rounded-full bg-emerald-400" />
            {t('legend.link')}
          </li>
        </ul>
      )}
    </div>
  )
}

// ---------------------------------------------------------------- details

function Details({
  m,
  sel,
  onSelect,
  nodesById,
  serversById,
  hostsById,
}: {
  m: InfraMap
  sel: Selection
  onSelect: (s: Selection) => void
  nodesById: Map<number, InfraNode>
  serversById: Map<number, InfraServer>
  hostsById: Map<number, InfraHost>
}) {
  const { t } = useTranslation('infra')
  const mask = useMaskIps()
  const node = sel?.kind === 'node' ? nodesById.get(sel.id) : undefined
  const server = sel?.kind === 'server' ? serversById.get(sel.id) : undefined
  const host = sel?.kind === 'host' ? hostsById.get(sel.id) : undefined
  if (!node && !server && !host) {
    return <p className="p-5 text-sm text-zinc-500">{t('detail.nothing')}</p>
  }
  const header = (title: string, sub: ReactNode, badge: ReactNode) => (
    <div className="flex items-start justify-between gap-3">
      <div className="min-w-0">
        <h3 className="truncate font-medium text-fg" title={title}>
          {title}
        </h3>
        <div className="mt-0.5 truncate text-xs text-zinc-500">{sub}</div>
      </div>
      <div className="flex shrink-0 items-center gap-1.5">
        {badge}
        <button type="button" aria-label={t('detail.close')} onClick={() => onSelect(null)} className="grid size-7 place-items-center rounded-lg text-zinc-500 hover:bg-tint/[0.06] hover:text-fg">
          <svg viewBox="0 0 24 24" className="size-4" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" aria-hidden>
            <path d="M6 6l12 12M18 6L6 18" />
          </svg>
        </button>
      </div>
    </div>
  )

  if (node) {
    const loc = m.locations.find((l) => l.id === node.location_id)
    const servers = m.servers.filter((s) => s.node_id === node.id)
    const hosts = m.database_hosts.filter((h) => h.node_id === node.id)
    const issues = m.bottlenecks.filter((i) => i.node_id === node.id && i.server_id === undefined)
    return (
      <div className="space-y-5 p-5">
        {header(node.name, loc?.short, <StatusBadge status={node.status} />)}
        <dl className="grid grid-cols-2 gap-x-3 gap-y-3 text-xs">
          <Item label={t('detail.endpoint')} wide>
            <span className="font-mono break-all">
              <Sensitive value={`${node.scheme}://${node.fqdn}:${node.daemon_listen}`} kind="host" />
            </span>
            {node.behind_proxy && <span className="text-zinc-500"> · {t('detail.behindProxy')}</span>}
          </Item>
          <Item label={t('detail.latency')}>{node.latency_ms !== null && node.status !== 'offline' ? `${node.latency_ms} ms` : '–'}</Item>
          <Item label={t('detail.uptime')}>{node.uptime_24h !== null ? `${node.uptime_24h >= 99.95 ? 100 : node.uptime_24h.toFixed(1)}%` : '–'}</Item>
          <Item label={t('detail.sftp')}>{node.daemon_sftp}</Item>
          <Item label={t('detail.version')}>{node.version ?? '–'}</Item>
          <Item label={t('detail.traffic')} wide>
            {node.rx_rate !== null ? t('detail.trafficValue', { rx: bytes(node.rx_rate), tx: bytes(node.tx_rate) }) : '–'}
          </Item>
          <Item label={t('detail.checked')}>{relative(node.checked_at)}</Item>
          {node.status === 'offline' && node.error && (
            <Item label={t('detail.error')} wide>
              <span className="text-rose-300">{node.error}</span>
            </Item>
          )}
        </dl>
        <div className="space-y-3">
          {node.utilization && node.cpu_threads > 0 && (
            <Meter value={node.cpu_used} max={node.cpu_threads * 100} label={t('detail.cpu', { used: node.cpu_used.toFixed(0), threads: node.cpu_threads })} />
          )}
          {node.utilization && node.memory_bytes > 0 && (
            <Meter value={node.memory_used_bytes} max={node.memory_bytes} label={t('detail.memory', { used: bytes(node.memory_used_bytes), total: bytes(node.memory_bytes) })} />
          )}
          {node.memory_limit > 0 && (
            <Meter
              value={node.memory_allocated}
              max={node.memory_limit * (1 + Math.max(node.memory_overallocate, 0) / 100)}
              label={t('detail.memoryAllocated', { used: bytes(node.memory_allocated * MiB, 0), total: bytes(node.memory_limit * MiB, 0) })}
            />
          )}
          {node.disk_limit > 0 && (
            <Meter
              value={node.disk_allocated}
              max={node.disk_limit * (1 + Math.max(node.disk_overallocate, 0) / 100)}
              label={t('detail.diskAllocated', { used: bytes(node.disk_allocated * MiB, 0), total: bytes(node.disk_limit * MiB, 0) })}
            />
          )}
        </div>
        {node.addresses.length > 0 && (
          <Section title={t('detail.addresses')}>
            <ul className="space-y-1 text-xs">
              {node.addresses.map((a) => (
                <li key={a.ip} className="flex justify-between gap-3">
                  <span className="truncate font-mono text-zinc-300" title={mask(a.alias ? `${a.alias} (${a.ip})` : a.ip)}>
                    <Sensitive value={a.alias || a.ip} />
                  </span>
                  <span className={`shrink-0 tabular-nums ${a.used >= a.ports ? 'text-rose-400' : 'text-zinc-500'}`}>{t('detail.ports', { used: a.used, total: a.ports })}</span>
                </li>
              ))}
            </ul>
          </Section>
        )}
        <IssueList issues={issues} m={m} />
        {hosts.length > 0 && (
          <Section title={t('detail.databaseHosts')}>
            <ul className="space-y-1 text-xs">
              {hosts.map((h) => (
                <li key={h.id}>
                  <button type="button" className="text-zinc-300 hover:text-ember-400" onClick={() => onSelect({ kind: 'host', id: h.id })}>
                    {h.name}
                  </button>
                </li>
              ))}
            </ul>
          </Section>
        )}
        <Section title={t('detail.servers', { count: servers.length })}>
          <ServerList servers={servers} onSelect={onSelect} />
        </Section>
        <ManageLink to={`/admin/nodes/${node.id}`} label={t('detail.manageNode')} />
      </div>
    )
  }

  if (server) {
    const n = nodesById.get(server.node_id)
    const issues = m.bottlenecks.filter((i) => i.server_id === server.id)
    const hosts = server.database_host_ids.map((id) => hostsById.get(id)).filter((h): h is InfraHost => !!h)
    return (
      <div className="space-y-5 p-5">
        {header(server.name, <span className="font-mono">{server.identifier}</span>, <ServerBadge s={server} />)}
        <dl className="grid grid-cols-2 gap-x-3 gap-y-3 text-xs">
          <Item label={t('detail.node')}>
            {n ? (
              <button type="button" className="text-zinc-200 hover:text-ember-400" onClick={() => onSelect({ kind: 'node', id: n.id })}>
                {n.name}
              </button>
            ) : (
              '–'
            )}
          </Item>
          <Item label={t('detail.address')}>
            <span className="font-mono break-all">{server.address ? <Sensitive value={server.address} /> : '–'}</span>
          </Item>
          <Item label={t('detail.traffic')} wide>
            {server.rx_rate !== null ? t('detail.trafficValue', { rx: bytes(server.rx_rate), tx: bytes(server.tx_rate) }) : '–'}
          </Item>
          <Item label={t('detail.databases')} wide>
            {server.databases > 0 ? (
              <>
                {t('detail.databasesValue', { count: server.databases })}
                {hosts.length > 0 && (
                  <span className="text-zinc-500">
                    {' · '}
                    {hosts.map((h, i) => (
                      <span key={h.id}>
                        {i > 0 && ', '}
                        <button type="button" className="hover:text-ember-400" onClick={() => onSelect({ kind: 'host', id: h.id })}>
                          {h.name}
                        </button>
                      </span>
                    ))}
                  </span>
                )}
              </>
            ) : (
              '–'
            )}
          </Item>
        </dl>
        <div className="space-y-3">
          {server.cpu !== null &&
            (server.cpu_limit > 0 ? (
              <Meter value={server.cpu} max={server.cpu_limit} label={t('detail.serverCpu', { used: server.cpu.toFixed(0), limit: `${server.cpu_limit}%` })} />
            ) : (
              <p className="text-xs text-zinc-400">{t('detail.serverCpuUnlimited', { used: server.cpu.toFixed(0) })}</p>
            ))}
          {server.memory_bytes !== null && (
            <Meter
              value={server.memory_bytes}
              max={server.memory_limit * MiB}
              label={t('detail.serverMemory', { used: bytes(server.memory_bytes), limit: server.memory_limit > 0 ? bytes(server.memory_limit * MiB, 0) : t('detail.noLimit') })}
            />
          )}
        </div>
        <IssueList issues={issues} m={m} />
        <ManageLink to={`/admin/servers/${server.id}`} label={t('detail.manageServer')} />
      </div>
    )
  }

  const h = host!
  const n = h.node_id !== null ? nodesById.get(h.node_id) : undefined
  const users = m.servers.filter((s) => s.database_host_ids.includes(h.id))
  return (
    <div className="space-y-5 p-5">
      {header(h.name, <span className="font-mono">{`${h.host}:${h.port}`}</span>, null)}
      <dl className="grid grid-cols-2 gap-x-3 gap-y-3 text-xs">
        <Item label={t('detail.linkedNode')} wide>
          {n ? (
            <button type="button" className="text-zinc-200 hover:text-ember-400" onClick={() => onSelect({ kind: 'node', id: n.id })}>
              {n.name}
            </button>
          ) : (
            t('detail.noNode')
          )}
        </Item>
      </dl>
      {h.max_databases ? (
        <Meter value={h.databases} max={h.max_databases} label={t('detail.hostDatabases', { count: h.databases, max: h.max_databases })} />
      ) : (
        <p className="text-xs text-zinc-400">{t('detail.hostDatabasesUnlimited', { count: h.databases })}</p>
      )}
      <IssueList issues={m.bottlenecks.filter((i) => i.database_host_id === h.id)} m={m} />
      <Section title={t('detail.servers', { count: users.length })}>
        <ServerList servers={users} onSelect={onSelect} />
      </Section>
      <ManageLink to="/admin/databases" label={t('detail.manageHosts')} />
    </div>
  )
}

function Item({ label, children, wide }: { label: string; children: ReactNode; wide?: boolean }) {
  return (
    <div className={wide ? 'col-span-2' : ''}>
      <dt className="text-zinc-500">{label}</dt>
      <dd className="mt-0.5 text-zinc-200">{children}</dd>
    </div>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <h4 className="mb-2 text-xs font-medium tracking-wide text-zinc-500 uppercase">{title}</h4>
      {children}
    </div>
  )
}

function ManageLink({ to, label }: { to: string; label: string }) {
  return (
    <Link to={to} className="phoenix-gradient flex min-h-10 items-center justify-center rounded-xl px-4 text-sm font-medium text-white hover:brightness-110">
      {label}
    </Link>
  )
}

function StatusBadge({ status }: { status: NodeStatus }) {
  const { t } = useTranslation('infra')
  const tone = status === 'online' ? 'green' : status === 'offline' ? 'red' : status === 'maintenance' ? 'amber' : 'zinc'
  return <Badge tone={tone}>{t(`status.${status}`)}</Badge>
}

function ServerBadge({ s }: { s: InfraServer }) {
  const { t } = useTranslation('infra')
  const k = stateKey(s.state)
  const tone = k === 'running' ? 'green' : k === 'starting' || k === 'stopping' ? 'amber' : 'zinc'
  return <Badge tone={tone}>{t(`state.${k}`)}</Badge>
}

function ServerList({ servers, onSelect }: { servers: InfraServer[]; onSelect: (s: Selection) => void }) {
  const [all, setAll] = useState(false)
  const { t } = useTranslation('infra')
  const mask = useMaskIps()
  const shown = all ? servers : servers.slice(0, 12)
  if (servers.length === 0) return <p className="text-xs text-zinc-500">–</p>
  return (
    <ul className="space-y-0.5 text-xs">
      {shown.map((s) => (
        <li key={s.id}>
          <button type="button" onClick={() => onSelect({ kind: 'server', id: s.id })} className="flex w-full items-center gap-2 rounded-lg px-1.5 py-1 text-start hover:bg-tint/[0.04] max-md:min-h-9">
            <svg viewBox="0 0 10 10" className="size-2 shrink-0" aria-hidden>
              <circle cx={5} cy={5} r={5} className={serverFill(s)} />
            </svg>
            <span className="min-w-0 flex-1 truncate text-zinc-200">{s.name}</span>
            <span className="shrink-0 font-mono text-zinc-500">{mask(s.address)}</span>
          </button>
        </li>
      ))}
      {servers.length > shown.length && (
        <li>
          <button type="button" onClick={() => setAll(true)} className="px-1.5 py-1 text-ember-400 hover:underline">
            {t('map.more', { count: servers.length - shown.length })}
          </button>
        </li>
      )}
    </ul>
  )
}

// ---------------------------------------------------------------- issues

function useIssueText(m: InfraMap) {
  const { t } = useTranslation('infra')
  return useCallback(
    (i: Issue) => {
      const node = m.nodes.find((n) => n.id === i.node_id)?.name ?? ''
      const server = m.servers.find((s) => s.id === i.server_id)?.name ?? ''
      const host = m.database_hosts.find((h) => h.id === i.database_host_id)?.name ?? ''
      const limit = i.limit ?? 0
      const value = i.kind === 'uptime' ? `${i.value.toFixed(1)}%` : String(Math.round(i.value))
      const vars = { node, server, host, value, limit: String(Math.round(limit)), pct: pct(i.ratio), free: Math.max(0, Math.round(limit - i.value)) }
      return {
        // Keys come from the server; unknown kinds fall back to the kind itself.
        title: t(`bottlenecks.kind.${i.kind}` as 'bottlenecks.kind.node_offline', { ...vars, defaultValue: i.kind }),
        hint: t(`bottlenecks.hint.${i.kind}` as 'bottlenecks.hint.node_offline', { defaultValue: '' }),
      }
    },
    [m, t],
  )
}

const sevTone: Record<Severity, 'red' | 'amber' | 'zinc'> = { critical: 'red', warning: 'amber', info: 'zinc' }

function IssueList({ issues, m }: { issues: Issue[]; m: InfraMap }) {
  const { t } = useTranslation('infra')
  const text = useIssueText(m)
  return (
    <Section title={t('detail.issues')}>
      {issues.length === 0 ? (
        <p className="text-xs text-emerald-400">{t('detail.noIssues')}</p>
      ) : (
        <ul className="space-y-2 text-xs">
          {issues.map((i, k) => {
            const x = text(i)
            return (
              <li key={k} className="flex gap-2">
                <span className={`mt-1 size-2 shrink-0 rounded-full ${i.severity === 'critical' ? 'bg-rose-500' : i.severity === 'warning' ? 'bg-amber-400' : 'bg-zinc-500'}`} />
                <span>
                  <span className="text-zinc-200">{x.title}</span>
                  {x.hint && <span className="block text-zinc-500">{x.hint}</span>}
                </span>
              </li>
            )
          })}
        </ul>
      )}
    </Section>
  )
}

function Bottlenecks({ m, onSelect }: { m: InfraMap; onSelect: (s: Selection) => void }) {
  const { t } = useTranslation('infra')
  const text = useIssueText(m)
  const [all, setAll] = useState(false)
  const list = all ? m.bottlenecks : m.bottlenecks.slice(0, 10)
  return (
    <Card title={t('bottlenecks.title')} collapsible>
      {m.bottlenecks.length === 0 ? (
        <p className="text-sm text-emerald-400">{t('bottlenecks.none')}</p>
      ) : (
        <ul className="-my-3 divide-y divide-tint/[0.06]">
          {list.map((i, k) => {
            const x = text(i)
            const target: Selection =
              i.server_id !== undefined
                ? { kind: 'server', id: i.server_id }
                : i.database_host_id !== undefined
                  ? { kind: 'host', id: i.database_host_id }
                  : i.node_id !== undefined
                    ? { kind: 'node', id: i.node_id }
                    : null
            return (
              <li key={k}>
                <button
                  type="button"
                  disabled={!target}
                  onClick={() => onSelect(target)}
                  title={t('bottlenecks.showOnMap')}
                  className="group -mx-2 flex w-[calc(100%+1rem)] items-start gap-3 rounded-xl px-2 py-3 text-start enabled:hover:bg-tint/[0.03] sm:items-center"
                >
                  <span className="w-16 shrink-0 max-sm:mt-0.5">
                    <Badge tone={sevTone[i.severity]}>{t(`bottlenecks.severity.${i.severity}`)}</Badge>
                  </span>
                  <span className="min-w-0 flex-1 text-sm">
                    <span className="block text-zinc-200">{x.title}</span>
                    {x.hint && <span className="block text-xs text-zinc-500">{x.hint}</span>}
                  </span>
                  {target && <span className="shrink-0 text-xs text-zinc-500 group-hover:text-ember-400 max-sm:hidden">{t('bottlenecks.showOnMap')} →</span>}
                </button>
              </li>
            )
          })}
        </ul>
      )}
      {m.bottlenecks.length > list.length && (
        <button type="button" onClick={() => setAll(true)} className="mt-3 text-sm text-ember-400 hover:underline">
          {t('map.more', { count: m.bottlenecks.length - list.length })}
        </button>
      )}
    </Card>
  )
}

function Network({ m, onSelect }: { m: InfraMap; onSelect: (s: Selection) => void }) {
  const { t } = useTranslation('infra')
  return (
    <Card title={t('network.title')} collapsible collapsedOnMobile>
      <div className="-m-5">
        <Table head={[t('network.node'), t('network.endpoint'), t('network.sftp'), t('network.latency'), t('network.addresses'), t('network.traffic')]}>
          {m.nodes.map((n) => (
            <tr key={n.id} className="hover:bg-tint/[0.02]">
              <Td>
                <button type="button" onClick={() => onSelect({ kind: 'node', id: n.id })} className="flex items-center gap-2 font-medium whitespace-nowrap text-zinc-100 hover:text-ember-400">
                  <span className={`size-2 shrink-0 rounded-full ${n.status === 'online' ? 'bg-emerald-400' : n.status === 'offline' ? 'bg-rose-500' : n.status === 'maintenance' ? 'bg-amber-400' : 'bg-zinc-500'}`} />
                  {n.name}
                </button>
              </Td>
              <Td className="font-mono text-xs text-zinc-400">
                <Sensitive value={`${n.scheme}://${n.fqdn}:${n.daemon_listen}`} kind="host" />
                {n.behind_proxy && <span className="ms-1 font-sans text-zinc-500">({t('detail.behindProxy')})</span>}
              </Td>
              <Td className="text-zinc-400 tabular-nums">{n.daemon_sftp}</Td>
              <Td className={`tabular-nums ${n.latency_ms !== null && n.latency_ms >= 1000 ? 'text-rose-400' : n.latency_ms !== null && n.latency_ms >= 300 ? 'text-amber-300' : 'text-zinc-400'}`}>
                {n.latency_ms !== null && n.status !== 'offline' ? `${n.latency_ms} ms` : '–'}
              </Td>
              <Td className="text-xs">
                {n.addresses.length === 0 ? (
                  <span className="text-zinc-500">{t('network.noAddresses')}</span>
                ) : (
                  <ul className="space-y-0.5">
                    {n.addresses.map((a) => (
                      <li key={a.ip} className="whitespace-nowrap">
                        <span className="font-mono text-zinc-300">
                          <Sensitive value={a.alias || a.ip} />
                        </span>{' '}
                        <span className={a.used >= a.ports ? 'text-rose-400' : 'text-zinc-500'}>{t('detail.ports', { used: a.used, total: a.ports })}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </Td>
              <Td className="text-xs whitespace-nowrap text-zinc-400 tabular-nums">{n.rx_rate !== null ? t('detail.trafficValue', { rx: bytes(n.rx_rate), tx: bytes(n.tx_rate) }) : '–'}</Td>
            </tr>
          ))}
        </Table>
      </div>
    </Card>
  )
}
