import { useEffect, useRef, useState } from 'react'
import { parseLine, type Segment, type Style } from '../../lib/ansi'
import { api } from '../../lib/api'
import i18n from '../../i18n'
import { useSite } from '../../lib/site'

// The console's connection to Wings and the command history, shared by the
// console and the graphs pages.

export interface Stats {
  memory_bytes: number
  memory_limit_bytes: number
  cpu_absolute: number
  disk_bytes: number
  uptime: number
  network: { rx_bytes: number; tx_bytes: number }
  state: string
}

const maxLines = 500 // Pterodactyl's scrollback
// On (re)connect only the end of the log Wings replays is shown, like Pterodactyl.
const replayLines = 100
const ESC = '\x1b'

export interface ConsoleLine {
  id: number
  segments: Segment[]
}

/**
 * Connects to Wings' websocket for console output, stats and power state,
 * the way Pterodactyl's console does: daemon lines and power changes are
 * written with a "container@<panel>~" prompt, colours are kept, the log is
 * replayed on every (re)connect, and a dropped socket reconnects with backoff.
 */
export function useConsole(base: string, enabled: boolean) {
  const site = useSite()
  const name = useRef('Phoenix')
  useEffect(() => {
    name.current = site?.name || 'Phoenix'
  }, [site?.name])
  const [lines, setLines] = useState<ConsoleLine[]>([])
  const [state, setState] = useState<string>()
  const [stats, setStats] = useState<Stats>()
  const [connected, setConnected] = useState(false)
  const [error, setError] = useState<string>()
  // Bumped when the replayed log has been trimmed, so the view jumps to the end.
  const [loaded, setLoaded] = useState(0)
  const socket = useRef<WebSocket | null>(null)

  useEffect(() => {
    if (!enabled) return
    let replay: ReturnType<typeof setTimeout> | undefined
    let replaying = false
    const endReplay = () => {
      replaying = false
      setLines((l) => (l.length > replayLines ? l.slice(l.length - replayLines) : l))
      setLoaded((n) => n + 1)
    }
    let closed = false
    let retry: ReturnType<typeof setTimeout> | undefined
    let attempt = 0
    let style: Style = {}
    let nextId = 0
    const prelude = () => `${ESC}[1m${ESC}[33mcontainer@${name.current.toLowerCase().replace(/\s+/g, '-')}~ ${ESC}[0m`
    const push = (text: string) => {
      // Wings labels its own lines "[Pterodactyl Daemon]"; show the panel's name.
      const parts = text.replace(/\[Pterodactyl Daemon\]/g, `[${name.current} Daemon]`).replace(/(?:\r?\n)+$/, '').split(/\r?\n/)
      const parsed = parts.map((p) => {
        const r = parseLine(p, style)
        style = r.end
        return { id: nextId++, segments: r.segments }
      })
      setLines((prev) => {
        const next = prev.concat(parsed)
        return next.length > maxLines ? next.slice(next.length - maxLines) : next
      })
      // The replayed log arrives as a burst; it has ended once output pauses.
      if (replaying) {
        clearTimeout(replay)
        replay = setTimeout(endReplay, 200)
      }
    }
    const daemon = (text: string) => push(`${prelude()}${text}${ESC}[0m`)
    const token = () => api.get<{ data: { token: string; socket: string } }>(`${base}/websocket`).then((r) => r.data)
    const schedule = () => {
      if (closed) return
      // 1s, 2s, 4s ... up to 30s between attempts.
      const delay = Math.min(30_000, 1000 * 2 ** attempt++)
      retry = setTimeout(() => void connect(), delay)
    }

    const connect = async () => {
      try {
        const { token: jwt, socket: url } = await token()
        if (closed) return
        const ws = new WebSocket(url)
        socket.current = ws
        let authed = false
        ws.onopen = () => ws.send(JSON.stringify({ event: 'auth', args: [jwt] }))
        ws.onmessage = async (msg) => {
          const { event, args = [] } = JSON.parse(msg.data as string) as { event: string; args?: string[] }
          switch (event) {
            case 'auth success':
              authed = true
              attempt = 0
              setConnected(true)
              setError(undefined)
              // Wings replays its log on request, so start from a clean screen.
              style = {}
              setLines([])
              replaying = true
              clearTimeout(replay)
              replay = setTimeout(endReplay, 1500)
              ws.send(JSON.stringify({ event: 'send logs', args: [null] }))
              ws.send(JSON.stringify({ event: 'send stats', args: [null] }))
              break
            case 'console output':
            case 'install output':
            case 'transfer logs':
              push(args[0] ?? '')
              break
            case 'daemon message':
              daemon(args[0] ?? '')
              break
            case 'install started':
              daemon('Installation process started...')
              break
            case 'install completed':
              daemon('Installation process completed.')
              break
            case 'transfer status':
              if (args[0] === 'failure') daemon('Transfer has failed.')
              else if (args[0] === 'archive') daemon('Server has been archived successfully, attempting connection to target node..')
              break
            case 'daemon error':
              push(`${prelude()}${ESC}[1m${ESC}[41m${(args[0] ?? '').replace(/(?:\r\n|\r|\n)$/, '')}${ESC}[0m`)
              break
            case 'jwt error':
              setError(args[0])
              ws.close()
              break
            case 'status':
              if (args[0]) {
                setState(args[0])
                daemon(`Server marked as ${args[0]}...`)
              }
              break
            case 'stats':
              try {
                const s = JSON.parse(args[0] ?? '{}') as Stats
                setStats(s)
                setState(s.state)
              } catch {
                // Ignore malformed stats.
              }
              break
            case 'token expiring':
            case 'token expired': {
              const next = await token()
              ws.send(JSON.stringify({ event: 'auth', args: [next.token] }))
              break
            }
          }
        }
        ws.onclose = () => {
          if (socket.current === ws) socket.current = null
          setConnected(false)
          // Closed before Wings accepted us: the browser could not reach
          // Wings (down, firewalled, bad certificate or a refused origin).
          if (!authed && !closed) {
            let host = url
            try {
              host = new URL(url).host
            } catch {
              // Keep the raw address.
            }
            setError(i18n.t('server:console.wingsUnreachable', { host }))
          }
          schedule()
        }
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e))
        schedule()
      }
    }
    void connect()
    return () => {
      closed = true
      clearTimeout(retry)
      clearTimeout(replay)
      socket.current?.close()
    }
  }, [base, enabled])

  const send = (event: string, arg: string) => socket.current?.send(JSON.stringify({ event, args: [arg] }))
  return { lines, state, stats, connected, error, send, loaded }
}

/** The last commands sent to a server, kept in the browser like Pterodactyl does. */
export function useCommandHistory(uuid: string) {
  const key = `phoenix:${uuid}:command_history`
  const [history, setHistory] = useState<string[]>(() => {
    try {
      const v = JSON.parse(localStorage.getItem(key) ?? '[]')
      return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []
    } catch {
      return []
    }
  })
  const add = (cmd: string) =>
    setHistory((h) => {
      const next = [cmd, ...h.filter((x) => x !== cmd)].slice(0, 32)
      try {
        localStorage.setItem(key, JSON.stringify(next))
      } catch {
        // Storage can be full or disabled; history still works for this visit.
      }
      return next
    })
  return [history, add] as const
}
