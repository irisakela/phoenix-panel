// The dashboard layout (Phoenix): folders, pinned servers and a custom
// order for the server list. It is saved per user on the panel, so it
// follows them between browsers and devices.
import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type Item } from './api'
import type { Server } from './types'

export interface Folder {
  id: string
  name: string
  collapsed: boolean
  servers: string[]
}

export interface Layout {
  pinned: string[]
  folders: Folder[]
  order: string[]
}

export const emptyLayout: Layout = { pinned: [], folders: [], order: [] }

/** Where a server can be dropped: the pinned list, a folder (by id) or the rest. */
export type Place = 'pinned' | 'rest' | `folder:${string}`

export interface Section {
  place: Place
  folder?: Folder
  servers: Server[]
}

/**
 * Splits servers into the pinned list, one section per folder and the rest,
 * in the layout's order. Servers the layout does not mention go to the end
 * of the rest in the order the panel listed them, and entries for servers
 * that are not in the list (deleted, or access removed) are skipped.
 */
export function arrange(servers: Server[], layout: Layout): Section[] {
  const byId = new Map(servers.map((s) => [s.uuid, s]))
  const used = new Set<string>()
  const take = (ids: string[]) => {
    const out: Server[] = []
    for (const id of ids) {
      const s = byId.get(id)
      if (s && !used.has(id)) {
        used.add(id)
        out.push(s)
      }
    }
    return out
  }
  const pinned = take(layout.pinned)
  const folders = layout.folders.map((f): Section => ({ place: `folder:${f.id}`, folder: f, servers: take(f.servers) }))
  const rest = take(layout.order)
  for (const s of servers) if (!used.has(s.uuid)) rest.push(s)
  return [{ place: 'pinned', servers: pinned }, ...folders, { place: 'rest', servers: rest }]
}

function without(l: Layout, uuid: string): Layout {
  const drop = (ids: string[]) => ids.filter((id) => id !== uuid)
  return { pinned: drop(l.pinned), folders: l.folders.map((f) => ({ ...f, servers: drop(f.servers) })), order: drop(l.order) }
}

/**
 * Moves a server to index in place. sections is what arrange() returned,
 * so the order of servers the layout did not mention yet is kept.
 */
export function moveServer(l: Layout, sections: Section[], uuid: string, place: Place, index: number): Layout {
  const ids = (p: Place) => (sections.find((s) => s.place === p)?.servers ?? []).map((s) => s.uuid).filter((id) => id !== uuid)
  const next = without(l, uuid)
  const list = ids(place)
  list.splice(Math.max(0, Math.min(index, list.length)), 0, uuid)
  if (place === 'pinned') return { ...next, pinned: list }
  if (place === 'rest') return { ...next, order: list }
  const id = place.slice('folder:'.length)
  return { ...next, folders: next.folders.map((f) => (f.id === id ? { ...f, servers: list } : f)) }
}

export function placeOf(sections: Section[], uuid: string): { place: Place; index: number } | undefined {
  for (const s of sections) {
    const index = s.servers.findIndex((x) => x.uuid === uuid)
    if (index >= 0) return { place: s.place, index }
  }
}

export function newFolderId() {
  return 'f' + Date.now().toString(36) + Math.random().toString(36).slice(2, 8)
}

export function updateFolder(l: Layout, id: string, patch: Partial<Folder>): Layout {
  return { ...l, folders: l.folders.map((f) => (f.id === id ? { ...f, ...patch } : f)) }
}

/** Deletes a folder. Its servers go back to the top of the rest. */
export function deleteFolder(l: Layout, sections: Section[], id: string): Layout {
  const f = sections.find((s) => s.place === `folder:${id}`)
  const rest = sections.find((s) => s.place === 'rest')
  const order = [...(f?.servers ?? []), ...(rest?.servers ?? [])].map((s) => s.uuid)
  return { ...l, folders: l.folders.filter((x) => x.id !== id), order }
}

export function moveFolder(l: Layout, id: string, by: -1 | 1): Layout {
  const i = l.folders.findIndex((f) => f.id === id)
  const j = i + by
  if (i < 0 || j < 0 || j >= l.folders.length) return l
  const folders = [...l.folders]
  ;[folders[i], folders[j]] = [folders[j], folders[i]]
  return { ...l, folders }
}

/**
 * Loads the user's layout and saves changes shortly after they are made.
 * Changes show at once; a failed save is reported in error and retried
 * with the next change.
 */
export function useDashboardLayout() {
  const [layout, setLayout] = useState<Layout>()
  const [error, setError] = useState<string>()
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const pending = useRef<Layout>(undefined)

  useEffect(() => {
    let live = true
    api
      .get<Item<Layout>>('/api/client/account/dashboard-layout')
      .then((r) => live && setLayout({ ...emptyLayout, ...r.attributes }))
      // Without a saved layout (or an older panel) the default order is used.
      .catch(() => live && setLayout(emptyLayout))
    return () => {
      live = false
    }
  }, [])

  const flush = useCallback(async () => {
    clearTimeout(timer.current)
    const l = pending.current
    if (!l) return
    pending.current = undefined
    try {
      await api.put('/api/client/account/dashboard-layout', l)
      setError(undefined)
    } catch (e) {
      setError((e as Error).message)
    }
  }, [])

  // Save what is left when the dashboard is closed.
  useEffect(() => () => void flush(), [flush])

  const update = useCallback(
    (next: Layout) => {
      setLayout(next)
      pending.current = next
      clearTimeout(timer.current)
      timer.current = setTimeout(() => void flush(), 500)
    },
    [flush],
  )

  return { layout, update, error }
}
