import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { NodeHealth } from '../components/NodeHealth'
import { ServerCard } from '../components/ServerCard'
import { Button, Empty, ErrorText, Input, Loading, Pager, Toggle } from '../components/ui'
import { api, qs, useQuery, type List } from '../lib/api'
import {
  arrange,
  deleteFolder,
  moveFolder,
  moveServer,
  newFolderId,
  placeOf,
  updateFolder,
  useDashboardLayout,
  type Folder,
  type Layout,
  type Place,
  type Section,
} from '../lib/dashboardLayout'
import type { Server } from '../lib/types'
import { useUser } from '../lib/user'
import { Slot } from '../extensions/Slot'
import { Glyph as CardGlyph, NameModal, RowMenu, type MenuItem } from './server/fileMenus'

/** The most servers the dashboard loads to arrange them (pages of 100). */
const maxPages = 20

/**
 * Loads all of the user's servers, page by page, so they can be arranged in
 * folders. Pterodactyl's list endpoint gives at most 100 a page.
 */
function useAllServers(search: string, enabled: boolean) {
  const [servers, setServers] = useState<Server[]>()
  const [error, setError] = useState<string>()
  useEffect(() => {
    if (!enabled) return
    let live = true
    ;(async () => {
      const out: Server[] = []
      for (let page = 1; page <= maxPages; page++) {
        const r = await api.get<List<Server>>(
          `/api/client${qs({ page, per_page: 100, 'filter[*]': search.trim() || undefined, include: 'allocations' })}`,
        )
        out.push(...r.data.map((d) => d.attributes))
        const p = r.meta?.pagination
        if (!p || p.current_page >= p.total_pages) break
      }
      return out
    })().then(
      (s) => live && (setServers(s), setError(undefined)),
      (e: Error) => live && setError(e.message),
    )
    return () => {
      live = false
    }
  }, [search, enabled])
  return { servers, error }
}

interface Drag {
  uuid: string
  name: string
  x: number
  y: number
  target?: { place: Place; index: number }
}

/**
 * Pointer-based dragging for server cards, so it works with a mouse, a pen
 * and touch alike. Drop zones are elements with data-drop-zone set to a
 * Place; the index is worked out from the cards inside the zone.
 */
function useCardDrag(onDrop: (uuid: string, place: Place, index: number) => void) {
  const [drag, setDrag] = useState<Drag>()
  const ref = useRef<Drag>(undefined)
  const drop = useRef(onDrop)
  useLayoutEffect(() => {
    drop.current = onDrop
  })

  const locate = useCallback((d: Drag): Drag => {
    const zone = document
      .elementsFromPoint(d.x, d.y)
      .find((el): el is HTMLElement => el instanceof HTMLElement && !!el.dataset.dropZone)
    if (!zone) return { ...d, target: undefined }
    const cards = [...zone.querySelectorAll<HTMLElement>('[data-server-card]')].filter((c) => c.dataset.serverCard !== d.uuid)
    const index = zone.dataset.collapsed ? cards.length : cards.filter((c) => {
      const r = c.getBoundingClientRect()
      return r.top + r.height / 2 < d.y
    }).length
    return { ...d, target: { place: zone.dataset.dropZone as Place, index } }
  }, [])

  const set = useCallback((d: Drag | undefined) => {
    ref.current = d
    setDrag(d)
  }, [])

  useEffect(() => {
    if (!drag) return
    const move = (e: PointerEvent) => set(locate({ ...ref.current!, x: e.clientX, y: e.clientY }))
    const end = (e: PointerEvent) => {
      const d = ref.current
      set(undefined)
      if (e.type === 'pointerup' && d?.target) drop.current(d.uuid, d.target.place, d.target.index)
    }
    const key = (e: KeyboardEvent) => e.key === 'Escape' && set(undefined)
    // Scroll when the pointer is held near the top or bottom of the window.
    let frame = 0
    const scroll = () => {
      const d = ref.current
      if (d) {
        const edge = 80
        const by = d.y < edge ? -Math.ceil((edge - d.y) / 6) : d.y > innerHeight - edge ? Math.ceil((d.y - innerHeight + edge) / 6) : 0
        if (by) {
          window.scrollBy(0, by)
          set(locate(d))
        }
      }
      frame = requestAnimationFrame(scroll)
    }
    frame = requestAnimationFrame(scroll)
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', end)
    window.addEventListener('pointercancel', end)
    window.addEventListener('keydown', key)
    const select = document.body.style.userSelect
    document.body.style.userSelect = 'none'
    return () => {
      cancelAnimationFrame(frame)
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', end)
      window.removeEventListener('pointercancel', end)
      window.removeEventListener('keydown', key)
      document.body.style.userSelect = select
    }
    // Only (re)attach when a drag starts or ends.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [!!drag])

  const start = (s: Server) => (e: ReactPointerEvent<HTMLElement>) => {
    if (e.button !== 0) return
    e.preventDefault()
    set(locate({ uuid: s.uuid, name: s.name, x: e.clientX, y: e.clientY }))
  }
  return { drag, start }
}

const chevron = 'M9 6l6 6-6 6'
const folderIcon = 'M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v8a2 2 0 01-2 2H5a2 2 0 01-2-2V7z'
const cardGlyphs = {
  server: 'M4 5h16v6H4zM4 13h16v6H4zM8 8h.01M8 16h.01',
  pin: 'M9 4h6l-1 6 4 3v2H6v-2l4-3-1-6zM12 15v6',
}

function DropHint({ children, active }: { children: ReactNode; active?: boolean }) {
  return (
    <div
      className={`rounded-xl border border-dashed px-4 py-5 text-center text-sm transition-colors ${
        active ? 'border-ember-500/70 bg-ember-500/10 text-ember-300' : 'border-tint/10 text-zinc-500'
      }`}
    >
      {children}
    </div>
  )
}

export function Dashboard() {
  const { t } = useTranslation('dashboard')
  const { user } = useUser()
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const [all, setAll] = useState(false)
  // Everyone's servers (admins) keep Pterodactyl's paged list.
  const q = useQuery<List<Server>>(
    all ? `/api/client${qs({ page, per_page: 24, 'filter[*]': search.trim() || undefined, type: 'admin-all', include: 'allocations' })}` : null,
  )
  const mine = useAllServers(search, !all)
  const { layout, update, error: layoutError } = useDashboardLayout()
  const [naming, setNaming] = useState<{ folder?: Folder; server?: string }>()

  const sections = useMemo(() => (mine.servers && layout ? arrange(mine.servers, layout) : []), [mine.servers, layout])
  const searching = !!search.trim()
  const { drag, start } = useCardDrag((uuid, place, index) => layout && update(moveServer(layout, sections, uuid, place, index)))

  const pagination = q.data?.meta?.pagination
  const servers = all ? (q.data?.data.map((d) => d.attributes) ?? []) : (mine.servers ?? [])
  const loading = all ? q.loading && !q.data : !mine.servers || !layout
  const error = all ? q.error?.message : mine.error

  const cardMenu = (l: Layout, s: Server): MenuItem[] => {
    const at = placeOf(sections, s.uuid)
    const section = sections.find((x) => x.place === at?.place)
    const items: (MenuItem | false)[] = [
      at?.place === 'pinned'
        ? { label: t('layout.unpin'), onClick: () => update(moveServer(l, sections, s.uuid, 'rest', 0)) }
        : { label: t('layout.pin'), onClick: () => update(moveServer(l, sections, s.uuid, 'pinned', Infinity)) },
      !!at && at.index > 0 && { label: t('layout.moveUp'), onClick: () => update(moveServer(l, sections, s.uuid, at.place, at.index - 1)) },
      !!at && !!section && at.index < section.servers.length - 1 && { label: t('layout.moveDown'), onClick: () => update(moveServer(l, sections, s.uuid, at.place, at.index + 1)) },
      ...l.folders
        .filter((f) => at?.place !== `folder:${f.id}`)
        .map((f) => ({ label: t('layout.moveTo', { name: f.name }), onClick: () => update(moveServer(l, sections, s.uuid, `folder:${f.id}`, Infinity)) })),
      !!at?.place.startsWith('folder:') && { label: t('layout.removeFromFolder'), onClick: () => update(moveServer(l, sections, s.uuid, 'rest', 0)) },
      { label: t('layout.newFolderWith'), onClick: () => setNaming({ server: s.uuid }) },
    ]
    return items.filter(Boolean) as MenuItem[]
  }

  const card = (s: Server, pinned?: boolean) => (
    <ServerCard
      key={s.uuid}
      server={s}
      pinned={pinned}
      menu={layout ? cardMenu(layout, s) : undefined}
      onDragStart={searching ? undefined : start(s)}
      dragging={drag?.uuid === s.uuid}
    />
  )

  /** The cards of one section, with a line where a dragged card would land. */
  const cards = (sec: Section) => {
    const out: ReactNode[] = []
    const target = drag?.target?.place === sec.place ? drag.target.index : -1
    let k = 0
    for (const s of sec.servers) {
      if (s.uuid !== drag?.uuid) {
        if (k === target) out.push(<div key="drop" className="h-1 rounded-full bg-ember-500 shadow-[0_0_8px] shadow-ember-500/60" aria-hidden />)
        k++
      }
      out.push(card(s, sec.place === 'pinned'))
    }
    if (target >= k) out.push(<div key="drop" className="h-1 rounded-full bg-ember-500 shadow-[0_0_8px] shadow-ember-500/60" aria-hidden />)
    return out
  }

  /** A section's cards, or a dashed drop area when it has none besides the one being dragged. */
  const body = (sec: Section, hint: string) => (
    <div className="flex flex-col gap-2.5 md:gap-3">
      {sec.servers.some((s) => s.uuid !== drag?.uuid) ? (
        cards(sec)
      ) : (
        <>
          {sec.servers.map((s) => card(s, sec.place === 'pinned'))}
          <DropHint active={drag?.target?.place === sec.place}>{hint}</DropHint>
        </>
      )}
    </div>
  )

  const header = (icon: string, title: ReactNode, count: number, extra?: ReactNode, toggle?: () => void, collapsed?: boolean) => (
    <div className="mb-2 flex min-h-9 items-center gap-2">
      {toggle ? (
        <button
          type="button"
          onClick={toggle}
          aria-expanded={!collapsed}
          className="flex min-w-0 flex-1 items-center gap-2 rounded-lg py-1 text-start text-sm font-medium text-zinc-300 hover:text-fg"
        >
          <CardGlyph d={chevron} className={`size-4 shrink-0 text-zinc-500 transition-transform ${collapsed ? '' : 'rotate-90'}`} />
          <CardGlyph d={icon} className="size-4 shrink-0 text-ember-400" />
          <span className="truncate">{title}</span>
          <span className="shrink-0 text-xs font-normal text-zinc-500">{count}</span>
        </button>
      ) : (
        <p className="flex min-w-0 flex-1 items-center gap-2 py-1 text-sm font-medium text-zinc-300">
          <CardGlyph d={icon} className="size-4 shrink-0 text-ember-400" />
          <span className="truncate">{title}</span>
          <span className="shrink-0 text-xs font-normal text-zinc-500">{count}</span>
        </p>
      )}
      {extra}
    </div>
  )

  const arranged = () => {
    if (!layout) return null
    if (searching) {
      const found = sections.flatMap((sec) => sec.servers.map((s) => card(s, sec.place === 'pinned')))
      return <div className="flex flex-col gap-2.5 md:gap-3">{found}</div>
    }
    const pinned = sections[0]
    const rest = sections[sections.length - 1]
    const folders = sections.slice(1, -1)
    const grouped = pinned.servers.length > 0 || folders.length > 0
    const hover = (p: Place) => drag?.target?.place === p
    return (
      <div className="flex flex-col gap-6">
        {(pinned.servers.length > 0 || drag) && (
          <section data-drop-zone="pinned">
            {header(cardGlyphs.pin, t('layout.pinnedTitle'), pinned.servers.length)}
            {body(pinned, t('layout.dropToPin'))}
          </section>
        )}
        {folders.map((sec, i) => {
          const f = sec.folder!
          return (
            <section key={f.id} data-drop-zone={sec.place} data-collapsed={f.collapsed ? 'true' : undefined}>
              <div className={`rounded-xl transition-colors ${f.collapsed && hover(sec.place) ? 'bg-ember-500/10 ring-1 ring-ember-500/60' : ''}`}>
                {header(
                  folderIcon,
                  f.name,
                  sec.servers.length,
                  <RowMenu
                    label={t('layout.folderMenu', { name: f.name })}
                    items={[
                      { label: t('layout.rename'), onClick: () => setNaming({ folder: f }) },
                      i > 0 && { label: t('layout.moveUp'), onClick: () => update(moveFolder(layout, f.id, -1)) },
                      i < folders.length - 1 && { label: t('layout.moveDown'), onClick: () => update(moveFolder(layout, f.id, 1)) },
                      { label: t('layout.deleteFolder'), danger: true, onClick: () => update(deleteFolder(layout, sections, f.id)) },
                    ]}
                  />,
                  () => update(updateFolder(layout, f.id, { collapsed: !f.collapsed })),
                  f.collapsed,
                )}
              </div>
              {!f.collapsed && body(sec, t('layout.emptyFolder'))}
            </section>
          )
        })}
        {(rest.servers.length > 0 || (drag && grouped)) && (
          <section data-drop-zone="rest">
            {grouped && header(cardGlyphs.server, t('layout.otherTitle'), rest.servers.length)}
            {body(rest, t('layout.dropToUngroup'))}
          </section>
        )}
      </div>
    )
  }

  return (
    <div className="mx-auto max-w-6xl">
      {/* A compact toolbar instead of a big greeting, as in Pterodactyl. */}
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3 md:mb-6">
        <h1 className="text-lg font-semibold text-fg md:text-xl" title={user ? t('greetingName', { name: user.first_name || user.username }) : undefined}>
          {all ? t('titleAll') : t('title')}
        </h1>
        <div className="flex w-full flex-wrap items-center gap-3 sm:w-auto">
          <Input
            type="search"
            placeholder={t('search')}
            value={search}
            onChange={(e) => (setSearch(e.target.value), setPage(1))}
            className="min-w-0 max-sm:basis-full sm:w-64"
          />
          {!all && layout && (
            <Button onClick={() => setNaming({})}>
              <CardGlyph d={folderIcon} className="size-4" />
              {t('layout.newFolder')}
            </Button>
          )}
          {user?.admin && <Toggle checked={all} onChange={(v) => (setAll(v), setPage(1))} label={t('showAll')} />}
        </div>
      </div>
      <Slot name="dashboard.before" />
      <NodeHealth />
      <ErrorText>{error}</ErrorText>
      {!all && <ErrorText>{layoutError && t('layout.saveFailed', { error: layoutError })}</ErrorText>}
      {loading ? (
        <Loading />
      ) : servers.length === 0 ? (
        <div className="glass rounded-2xl">
          <Empty title={t('empty.title')} body={t('empty.body')} />
        </div>
      ) : all ? (
        <>
          <p className="mb-3 text-xs text-zinc-500">{t('serverCount', { count: pagination?.total ?? servers.length })}</p>
          <div className="flex flex-col gap-2.5 md:gap-3">
            {servers.map((s) => (
              <ServerCard key={s.uuid} server={s} />
            ))}
          </div>
          <Pager page={page} pages={pagination?.total_pages ?? 1} onPage={setPage} />
        </>
      ) : (
        <>
          <p className="mb-3 text-xs text-zinc-500">
            {t('serverCount', { count: servers.length })}
            {!searching && <span className="max-md:hidden"> · {t('layout.hint')}</span>}
          </p>
          {arranged()}
        </>
      )}
      {drag && (
        <div
          className="pointer-events-none fixed z-50 flex max-w-64 items-center gap-2 rounded-lg border border-ember-500/50 bg-ink-850 px-3 py-2 text-sm font-medium text-fg shadow-2xl"
          style={{ left: drag.x + 14, top: drag.y + 10 }}
        >
          <CardGlyph d={cardGlyphs.server} className="size-4 shrink-0 text-ember-400" />
          <span className="truncate">{drag.name}</span>
        </div>
      )}
      <NameModal
        open={!!naming}
        title={naming?.folder ? t('layout.renameTitle') : t('layout.newFolderTitle')}
        label={t('layout.folderName')}
        initial={naming?.folder?.name ?? ''}
        onClose={() => setNaming(undefined)}
        onSubmit={async (name) => {
          if (!layout || !naming) return
          if (name.length > 64) throw new Error(t('layout.nameTooLong'))
          if (naming.folder) return update(updateFolder(layout, naming.folder.id, { name }))
          const id = newFolderId()
          const next = { ...layout, folders: [...layout.folders, { id, name, collapsed: false, servers: [] }] }
          update(naming.server ? moveServer(next, sections, naming.server, `folder:${id}`, 0) : next)
        }}
      />
      <Slot name="dashboard.after" />
    </div>
  )
}
