import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, Modal, Select } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import { A, P, type Data, type Egg, type Nest } from './common'
import { ImportModal } from './Nests'

/** One egg from eggs.pterodactyl.io (internal/eggcatalog.Entry). */
export interface CatalogEgg {
  id: string
  repo: string
  path: string
  category: 'games' | 'applications' | 'generic'
  group: string
  name: string
  description: string
  author: string
  images: string[]
  features: string[]
  variables: number
  site_url: string
  source_url: string
}

interface Catalog {
  eggs: CatalogEgg[]
  fetched_at: string
  failed: string[]
}

const CATEGORIES = ['games', 'applications', 'generic'] as const
const PAGE = 60

/** Loads the catalog; refresh() asks the panel to read it from GitHub again. */
function useCatalog() {
  const q = useQuery<Data<Catalog>>(`${P}/eggs/catalog`)
  const a = useAction()
  const refresh = () => a.run(async () => q.setData(await api.get<Data<Catalog>>(`${P}/eggs/catalog?refresh=1`)))
  return { catalog: q.data?.data, error: q.error?.message ?? a.error, loading: q.loading, refreshing: a.busy, refresh }
}

/** Orders search results: exact name, then names that start with the search, then the rest. */
function rank(list: CatalogEgg[], search: string) {
  const s = search.trim().toLowerCase()
  if (!s) return list
  const score = (e: CatalogEgg) => (e.name.toLowerCase() === s ? 0 : e.name.toLowerCase().startsWith(s) ? 1 : e.name.toLowerCase().includes(s) ? 2 : 3)
  return [...list].sort((a, b) => score(a) - score(b))
}

/** Case-insensitive match on name, description, folder and author. */
function matches(e: CatalogEgg, search: string) {
  const s = search.trim().toLowerCase()
  if (!s) return true
  return [e.name, e.description, e.group, e.path, e.author].some((v) => v.toLowerCase().includes(s))
}

export function AdminEggCatalog() {
  const { t } = useTranslation('admin')
  const { catalog, error, loading, refreshing, refresh } = useCatalog()
  const nests = useQuery<List<Nest & { relationships?: { eggs?: List<Egg> } }>>(`${A}/nests?per_page=100&include=eggs`)
  const [search, setSearch] = useState('')
  const [category, setCategory] = useState<'all' | (typeof CATEGORIES)[number]>('all')
  const [shown, setShown] = useState(PAGE)
  const [importing, setImporting] = useState<CatalogEgg>()
  const [uploading, setUploading] = useState(false)

  const nestList = nests.data?.data.map((d) => d.attributes) ?? []
  // Names of eggs the panel already has, to mark them as installed.
  const installed = new Set(nestList.flatMap((n) => (n.relationships?.eggs?.data ?? []).map((e) => e.attributes.name.toLowerCase())))

  const all = catalog?.eggs ?? []
  const found = all.filter((e) => matches(e, search))
  const list = rank(
    found.filter((e) => category === 'all' || e.category === category),
    search,
  )
  const count = (c: string) => found.filter((e) => c === 'all' || e.category === c).length

  return (
    <div className="space-y-4">
      <Card
        title={
          <span className="flex items-center gap-2">
            <Link to="/admin/nests" className="text-zinc-500 hover:text-zinc-300">
              {t('tabs.nests')}
            </Link>
            <span className="text-zinc-600">/</span>
            {t('catalog.title')}
          </span>
        }
        actions={
          <>
            <Button size="sm" onClick={() => setUploading(true)} disabled={nestList.length === 0}>
              {t('catalog.upload')}
            </Button>
            <Button size="sm" busy={refreshing} onClick={refresh}>
              {t('catalog.refresh')}
            </Button>
          </>
        }
      >
        <p className="text-sm text-zinc-400">
          {t('catalog.hint')}{' '}
          <a href="https://eggs.pterodactyl.io/" target="_blank" rel="noreferrer" className="text-ember-400 hover:underline">
            eggs.pterodactyl.io
          </a>
        </p>
        <div className="mt-4 flex flex-col gap-3 md:flex-row md:items-center">
          <Input
            type="search"
            placeholder={t('catalog.search')}
            aria-label={t('catalog.search')}
            value={search}
            onChange={(e) => (setSearch(e.target.value), setShown(PAGE))}
            className="md:max-w-sm"
          />
          <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label={t('catalog.category')}>
            {(['all', ...CATEGORIES] as const).map((c) => (
              <button
                key={c}
                type="button"
                role="radio"
                aria-checked={category === c}
                onClick={() => (setCategory(c), setShown(PAGE))}
                className={`rounded-full px-3 py-1 text-xs font-medium ring-1 transition max-md:min-h-9 ${
                  category === c ? 'bg-ember-500/15 text-ember-400 ring-ember-500/40' : 'text-zinc-400 ring-tint/10 hover:bg-tint/5'
                }`}
              >
                {t(`catalog.categories.${c}`)} <span className="ms-1 opacity-60">{catalog ? count(c) : ''}</span>
              </button>
            ))}
          </div>
        </div>
        {catalog && catalog.failed.length > 0 && <p className="mt-3 text-xs text-amber-300">{t('catalog.partial', { repos: catalog.failed.join(', ') })}</p>}
        {catalog && (
          <p className="mt-2 text-xs text-zinc-500">{t('catalog.updated', { count: all.length, time: new Date(catalog.fetched_at).toLocaleString() })}</p>
        )}
      </Card>

      <ErrorText>{error}</ErrorText>
      {loading && !catalog ? (
        <Card>
          <div className="flex flex-col items-center gap-2 py-6 text-sm text-zinc-400">
            <Loading />
            {t('catalog.loading')}
          </div>
        </Card>
      ) : catalog && list.length === 0 ? (
        <Card>
          <Empty title={t('catalog.empty')} />
        </Card>
      ) : (
        <>
          <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
            {list.slice(0, shown).map((e) => (
              <CatalogCard key={e.id} egg={e} installed={installed.has(e.name.toLowerCase())} onImport={() => setImporting(e)} />
            ))}
          </div>
          {list.length > shown && (
            <div className="flex justify-center">
              <Button onClick={() => setShown(shown + PAGE)}>{t('catalog.more', { count: list.length - shown })}</Button>
            </div>
          )}
        </>
      )}

      {importing && <CatalogImportModal egg={importing} nests={nestList} onClose={() => setImporting(undefined)} />}
      {uploading && <ImportModal nests={nestList} onClose={() => setUploading(false)} />}
    </div>
  )
}

function CatalogCard({ egg: e, installed, onImport }: { egg: CatalogEgg; installed: boolean; onImport: () => void }) {
  const { t } = useTranslation('admin')
  return (
    <div className="glass flex min-w-0 flex-col rounded-2xl p-4">
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <p className="truncate font-medium text-fg" title={e.name}>
            {e.name}
          </p>
          <p className="truncate font-mono text-xs text-zinc-500" title={`${e.repo}/${e.path}`}>
            {e.path.replace(/\/[^/]+$/, '')}
          </p>
        </div>
        {installed ? <Badge tone="green">{t('catalog.installed')}</Badge> : <Badge>{t(`catalog.categories.${e.category}`)}</Badge>}
      </div>
      <p className="mt-2 line-clamp-3 flex-1 text-sm text-zinc-400">{e.description || t('catalog.noDescription')}</p>
      <p className="mt-3 text-xs text-zinc-500">
        {t('catalog.images', { count: e.images.length })} · {t('nests.variables', { count: e.variables })}
      </p>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button size="sm" variant="primary" onClick={onImport}>
          {t('catalog.import')}
        </Button>
        <a href={e.site_url} target="_blank" rel="noreferrer" className="rounded-xl px-2.5 py-1 text-xs text-zinc-400 hover:bg-tint/5 hover:text-zinc-200">
          {t('catalog.details')}
        </a>
        <a href={e.source_url} target="_blank" rel="noreferrer" className="rounded-xl px-2.5 py-1 text-xs text-zinc-400 hover:bg-tint/5 hover:text-zinc-200">
          {t('catalog.source')}
        </a>
      </div>
    </div>
  )
}

/** The nest an egg most likely belongs in: one named after its folder or category. */
function guessNest(egg: CatalogEgg, nests: Nest[]) {
  const norm = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, '')
  const keys = [egg.group, egg.category === 'generic' ? 'generic' : egg.category].map(norm)
  for (const k of keys) {
    const n = nests.find((n) => norm(n.name) === k || norm(n.name) === k.replace(/s$/, ''))
    if (n) return n
  }
  return nests[0]
}

function CatalogImportModal({ egg, nests, onClose }: { egg: CatalogEgg; nests: Nest[]; onClose: () => void }) {
  const { t } = useTranslation('admin')
  const navigate = useNavigate()
  const [nest, setNest] = useState(() => String(guessNest(egg, nests)?.id ?? ''))
  const a = useAction()
  return (
    <Modal open title={t('catalog.importTitle', { name: egg.name })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (ev) => {
          ev.preventDefault()
          let id = 0
          const ok = await a.run(async () => (id = (await api.post<Data<{ id: number }>>(`${P}/eggs/catalog/import`, { id: egg.id, import_to_nest: Number(nest) })).data.id))
          if (ok) navigate(`/admin/eggs/${id}`)
        }}
      >
        <p className="text-sm text-zinc-400">{egg.description}</p>
        {egg.images.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {egg.images.map((i) => (
              <Badge key={i}>{i}</Badge>
            ))}
          </div>
        )}
        {nests.length === 0 ? (
          <p className="text-sm text-amber-300">
            {t('catalog.noNests')}{' '}
            <Link to="/admin/nests" className="underline">
              {t('nests.create')}
            </Link>
          </p>
        ) : (
          <Field label={t('eggs.nest')} hint={t('catalog.nestHint')}>
            <Select value={nest} onChange={(e) => setNest(e.target.value)}>
              {nests.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy} disabled={!nest}>
            {t('catalog.import')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

/** Picks a catalog egg, for "Update from catalog" on an egg's page. */
export function CatalogPicker({ initial, value, onChange }: { initial: string; value?: CatalogEgg; onChange: (e: CatalogEgg) => void }) {
  const { t } = useTranslation('admin')
  const { catalog, error, loading } = useCatalog()
  const [search, setSearch] = useState(initial)
  if (loading && !catalog) return <Loading />
  if (!catalog) return <ErrorText>{error}</ErrorText>
  const list = rank(
    catalog.eggs.filter((e) => matches(e, search)),
    search,
  ).slice(0, 30)
  return (
    <div className="space-y-2">
      <Input type="search" placeholder={t('catalog.search')} aria-label={t('catalog.search')} value={search} onChange={(e) => setSearch(e.target.value)} />
      <div className="max-h-64 space-y-1 overflow-y-auto" role="listbox" aria-label={t('catalog.title')}>
        {list.length === 0 && <p className="py-3 text-center text-sm text-zinc-500">{t('catalog.empty')}</p>}
        {list.map((e) => (
          <button
            key={e.id}
            type="button"
            role="option"
            aria-selected={value?.id === e.id}
            onClick={() => onChange(e)}
            className={`block w-full rounded-xl px-3 py-2 text-start ring-1 transition ${value?.id === e.id ? 'bg-ember-500/10 ring-ember-500/40' : 'ring-transparent hover:bg-tint/5'}`}
          >
            <span className="block text-sm text-fg">{e.name}</span>
            <span className="block truncate font-mono text-xs text-zinc-500">
              {e.repo}/{e.path}
            </span>
          </button>
        ))}
      </div>
    </div>
  )
}
