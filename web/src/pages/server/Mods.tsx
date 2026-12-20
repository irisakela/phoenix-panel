import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Pager, Select, Spinner, Table, Td, Toggle } from '../../components/ui'
import { api, useQuery } from '../../lib/api'
import { bytes, relative } from '../../lib/format'
import type { Resources } from '../../lib/types'
import { useServer } from './context'

// The Modrinth browser (Phoenix): search Modrinth for mods, plugins and
// modpacks that run on servers and install them in one click. Every
// install shows a warning and the exact files first; client-only content
// is never installed.

type KindID = 'mod' | 'plugin' | 'modpack'
type Tab = KindID | 'installed'

interface Kind {
  id: KindID
  dir: string
}

interface Install {
  id: number
  user: string | null
  kind: KindID | 'update'
  project_id: string
  title: string
  version_id: string
  version: string
  files_total: number
  files_done: number
  skipped: number
  backup_uuid: string | null
  status: 'backup' | 'installing' | 'done' | 'failed'
  error: string | null
  created_at: string
  finished_at: string | null
}

interface Info {
  server_type: string | null
  game_version: string | null
  types: Record<string, Kind[]>
  running: Install | null
  history: Install[]
  can_install: boolean
  can_install_packs: boolean
  can_update: boolean
  can_remove: boolean
  can_clean_mods: boolean
  can_backup: boolean
  backups: { limit: number; used: number }
  version_switcher: boolean
  can_switch_version: boolean
}

interface Hit {
  project_id: string
  slug: string
  title: string
  description: string
  author: string
  icon_url: string
  downloads: number
  server_side: string
  client_side: string
  display_categories: string[] | null
  date_modified: string
}

interface ModVersion {
  id: string
  name: string
  version_number: string
  version_type: 'release' | 'beta' | 'alpha'
  game_versions: string[]
  loaders: string[]
  date_published: string
}

interface GameVersion {
  version: string
  version_type: string
}

interface PlannedFile {
  title: string
  version?: string
  path: string
  size: number
  dependency: boolean
  optional: boolean
}

interface Plan {
  kind: KindID
  project: { id: string; title: string; icon_url: string }
  version: { id: string; version_number: string; game_versions: string[]; loaders: string[] }
  files: PlannedFile[]
  skipped: { name: string; path?: string; reason: string }[]
  pack: { minecraft: string; loader: string; loader_version: string; overrides: number; override_bytes: number } | null
  total_size: number
}

const typeNames: Record<string, string> = { PAPER: 'Paper', PURPUR: 'Purpur', FABRIC: 'Fabric', FORGE: 'Forge', NEOFORGE: 'NeoForge', VANILLA: 'Vanilla' }
const packLoaders: Record<string, string> = { fabric: 'FABRIC', forge: 'FORGE', neoforge: 'NEOFORGE' }

const compact = (n: number) => new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 }).format(n)

export function Mods() {
  const { base } = useServer()
  const q = useQuery<{ data: Info }>(`${base}/mods`)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  return <Browser info={q.data.data} reload={q.reload} />
}

function Browser({ info, reload }: { info: Info; reload: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const types = Object.keys(info.types)
  const known = info.server_type && info.types[info.server_type] ? info.server_type : null
  const [serverType, setServerType] = useState(known ?? 'PAPER')
  const [gameVersion, setGameVersion] = useState(info.game_version ?? '')
  const kinds = info.types[serverType] ?? []
  const [tab, setTab] = useState<Tab>(kinds[0]?.id ?? 'plugin')
  const kind = kinds.find((k) => k.id === tab) ?? kinds[0]
  // The folder the Installed tab lists: mods/ or plugins/.
  const folder = kinds.find((k) => k.dir)
  const [watching, setWatching] = useState<number | null>(null)
  const runningID = watching ?? info.running?.id ?? null
  // Bumped after an install, update or removal, to read the folder again.
  const [changes, setChanges] = useState(0)

  return (
    <div className="space-y-6">
      <Card title={t('mods.title')}>
        <div className="space-y-5">
          <p className="text-sm text-zinc-400">{t('mods.hint')}</p>
          {info.server_type === 'VANILLA' ? (
            <Notice>
              {t('mods.vanilla')} <VersionLink info={info} />
            </Notice>
          ) : !known ? (
            <p className="text-xs text-zinc-500">
              {t('mods.unknownType')} <VersionLink info={info} />
            </p>
          ) : null}
          <div>
            <p className="mb-2 text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('mods.serverType')}</p>
            <div role="radiogroup" aria-label={t('mods.serverType')} className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-5">
              {types.map((id) => (
                <button
                  key={id}
                  type="button"
                  role="radio"
                  aria-checked={serverType === id}
                  onClick={() => {
                    setServerType(id)
                    setTab(info.types[id][0]?.id ?? 'mod')
                  }}
                  className={`rounded-xl border px-3 py-2.5 text-start transition-colors max-md:min-h-14 ${
                    serverType === id ? 'border-ember-500/60 bg-ember-500/10' : 'border-tint/[0.08] bg-tint/[0.02] hover:bg-tint/[0.05]'
                  }`}
                >
                  <span className="block text-sm font-medium text-fg">
                    {typeNames[id] ?? id}
                    {id === known && <span className="ms-1.5 text-xs font-normal text-emerald-300">{t('mods.thisServer')}</span>}
                  </span>
                  <span className="block text-xs text-zinc-500">{info.types[id].some((k) => k.id === 'plugin') ? t('version.plugins') : t('mods.modsAndPacks')}</span>
                </button>
              ))}
            </div>
          </div>
          <GameVersionField value={gameVersion} onChange={setGameVersion} detected={info.game_version} />
        </div>
      </Card>

      {runningID !== null && (
        <Progress
          id={runningID}
          onFinished={async () => {
            setWatching(null)
            setChanges((n) => n + 1)
            await reload()
          }}
        />
      )}

      {tab === 'installed' && folder ? (
        <Installed
          key={`${serverType}-${folder.id}-${gameVersion}-${changes}`}
          info={info}
          serverType={serverType}
          tabs={<KindTabs kinds={kinds} tab={tab} onTab={setTab} />}
          kind={folder}
          gameVersion={gameVersion}
          busy={runningID !== null}
          onStarted={setWatching}
          onRemoved={() => setChanges((n) => n + 1)}
        />
      ) : (
        kind && (
          <Results
            key={`${serverType}-${kind.id}-${gameVersion}`}
            info={info}
            serverType={serverType}
            tabs={<KindTabs kinds={kinds} tab={tab} onTab={setTab} />}
            kind={kind}
            gameVersion={gameVersion}
            busy={runningID !== null}
            onStarted={setWatching}
          />
        )
      )}
      <History info={info} />
    </div>
  )
}

function Notice({ children }: { children: ReactNode }) {
  return <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm text-amber-200">{children}</div>
}

function VersionLink({ info }: { info: Info }) {
  const { t } = useTranslation('server')
  if (!info.version_switcher) return null
  return (
    <Link to="../version" relative="path" className="underline">
      {t('mods.openVersion')}
    </Link>
  )
}

function GameVersionField({ value, onChange, detected }: { value: string; onChange: (v: string) => void; detected: string | null }) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const list = useQuery<{ data: GameVersion[] }>(`${base}/mods/game-versions`)
  const releases = useMemo(() => (list.data?.data ?? []).filter((v) => v.version_type === 'release' || v.version === value), [list.data, value])
  return (
    <div className="max-w-sm">
      <Field label={t('version.version')} hint={detected && value === detected ? t('mods.detected') : t('mods.versionHint')} error={list.error?.message}>
        <Select value={value} onChange={(e) => onChange(e.target.value)}>
          <option value="">{t('mods.anyVersion')}</option>
          {value && !releases.some((v) => v.version === value) && <option value={value}>{value}</option>}
          {releases.map((v) => (
            <option key={v.version} value={v.version}>
              {v.version}
            </option>
          ))}
        </Select>
      </Field>
    </div>
  )
}

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms)
    return () => clearTimeout(id)
  }, [value, ms])
  return v
}

/** Tabs for each kind of content, plus Installed for the mods or plugins folder. */
function KindTabs({ kinds, tab, onTab }: { kinds: Kind[]; tab: Tab; onTab: (t: Tab) => void }) {
  const { t } = useTranslation('server')
  const tabs: Tab[] = [...kinds.map((k) => k.id), ...(kinds.some((k) => k.dir) ? (['installed'] as const) : [])]
  return (
    <div role="tablist" className="flex gap-1 rounded-xl bg-tint/[0.04] p-1">
      {tabs.map((id) => (
        <button
          key={id}
          type="button"
          role="tab"
          aria-selected={id === tab}
          onClick={() => onTab(id)}
          className={`rounded-lg px-3 py-1 text-xs font-medium transition-colors max-md:min-h-9 ${id === tab ? 'bg-ember-500/15 text-ember-400' : 'text-zinc-400 hover:text-zinc-200'}`}
        >
          {id === 'installed' ? t('mods.installedTab') : t(`mods.kinds.${id}`)}
        </button>
      ))}
    </div>
  )
}

function Results({
  info,
  serverType,
  tabs,
  kind,
  gameVersion,
  busy,
  onStarted,
}: {
  info: Info
  serverType: string
  tabs: ReactNode
  kind: Kind
  gameVersion: string
  busy: boolean
  onStarted: (id: number) => void
}) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const [text, setText] = useState('')
  const [sort, setSort] = useState('relevance')
  const [page, setPage] = useState(1)
  const [picked, setPicked] = useState<Hit | null>(null)
  const query = useDebounced(text, 350)
  const params = new URLSearchParams({ server_type: serverType, kind: kind.id, game_version: gameVersion, query, sort, page: String(page) })
  const res = useQuery<{ data: Hit[]; meta: { page: number; pages: number; total: number; hidden: number } }>(`${base}/mods/search?${params}`)
  const canInstall = kind.id === 'modpack' ? info.can_install_packs : info.can_install

  return (
    <Card title={t('mods.browse')} actions={tabs}>
      <div className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-[1fr_12rem]">
          <Input
            type="search"
            value={text}
            onChange={(e) => (setText(e.target.value), setPage(1))}
            placeholder={t(`mods.search.${kind.id}`)}
            aria-label={t(`mods.search.${kind.id}`)}
          />
          <Select value={sort} onChange={(e) => (setSort(e.target.value), setPage(1))} aria-label={t('mods.sort')}>
            {(['relevance', 'downloads', 'follows', 'updated', 'newest'] as const).map((s) => (
              <option key={s} value={s}>
                {t(`mods.sorts.${s}`)}
              </option>
            ))}
          </Select>
        </div>
        <ErrorText>{res.error?.message}</ErrorText>
        {!res.data ? (
          !res.error && <Loading />
        ) : res.data.data.length === 0 ? (
          <Empty title={t('mods.noResults')} body={t('mods.noResultsBody')} />
        ) : (
          <ul className="divide-y divide-tint/[0.06]">
            {res.data.data.map((h) => (
              <li key={h.project_id} className="flex gap-3 py-3 first:pt-0 last:pb-0">
                {h.icon_url ? (
                  <img src={h.icon_url} alt="" loading="lazy" referrerPolicy="no-referrer" className="size-12 shrink-0 rounded-xl bg-tint/[0.04] object-cover" />
                ) : (
                  <div className="phoenix-gradient size-12 shrink-0 rounded-xl opacity-60" aria-hidden />
                )}
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-baseline gap-x-2">
                    <a href={`https://modrinth.com/project/${h.slug || h.project_id}`} target="_blank" rel="noreferrer" className="font-medium text-fg hover:underline">
                      {h.title}
                    </a>
                    <span className="text-xs text-zinc-500">{t('mods.by', { author: h.author })}</span>
                  </div>
                  <p className="mt-0.5 line-clamp-2 text-sm text-zinc-400">{h.description}</p>
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs text-zinc-500">
                    <span>{t('mods.downloads', { count: h.downloads, n: compact(h.downloads) })}</span>
                    <span aria-hidden>·</span>
                    <span>{t('mods.updated', { when: relative(h.date_modified) })}</span>
                    {h.server_side === 'required' && <Badge tone="green">{t('mods.serverRequired')}</Badge>}
                    {h.server_side === 'optional' && <Badge>{t('mods.serverOptional')}</Badge>}
                  </div>
                </div>
                {canInstall && (
                  <div className="shrink-0 self-center">
                    <Button size="sm" variant="primary" disabled={busy} onClick={() => setPicked(h)}>
                      {t('mods.install')}
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}
        {res.data && res.data.meta.hidden > 0 && <p className="text-xs text-zinc-500">{t('mods.hidden', { count: res.data.meta.hidden })}</p>}
        {res.data && <Pager page={page} pages={res.data.meta.pages} onPage={setPage} />}
        <p className="text-xs text-zinc-500">{t('mods.source')}</p>
      </div>
      {picked && (
        <InstallModal
          hit={picked}
          info={info}
          serverType={serverType}
          kind={kind}
          gameVersion={gameVersion}
          onClose={() => setPicked(null)}
          onStarted={(id) => {
            setPicked(null)
            onStarted(id)
          }}
        />
      )}
    </Card>
  )
}

function InstallModal({
  hit,
  info,
  serverType,
  kind,
  gameVersion,
  onClose,
  onStarted,
}: {
  hit: Hit
  info: Info
  serverType: string
  kind: Kind
  gameVersion: string
  onClose: () => void
  onStarted: (id: number) => void
}) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const params = new URLSearchParams({ server_type: serverType, kind: kind.id, game_version: gameVersion })
  const versions = useQuery<{ data: ModVersion[] }>(`${base}/mods/projects/${encodeURIComponent(hit.project_id)}/versions?${params}`)
  const [versionID, setVersionID] = useState('')
  // The plan and the confirmation belong to the version they were made
  // for, so picking another version asks again.
  const [result, setResult] = useState<{ for: string; plan?: Plan; error?: string }>()
  const plan = result?.for === versionID ? (result.plan ?? null) : null
  const planError = result?.for === versionID ? result.error : undefined
  const [acceptedFor, setAcceptedFor] = useState<string | null>(null)
  const accepted = !!plan && acceptedFor === versionID
  const setAccepted = (v: boolean) => setAcceptedFor(v ? versionID : null)
  const backupRoom = info.backups.limit > info.backups.used
  const pack = kind.id === 'modpack'
  const [backup, setBackup] = useState(info.can_backup && backupRoom && pack)
  const [clean, setClean] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const resources = useQuery<{ attributes: Resources }>(pack ? `${base}/resources` : null, { interval: 5000 })
  const stopped = resources.data?.attributes.current_state === 'offline'

  const body = { server_type: serverType, kind: kind.id, project: hit.project_id, version_id: versionID || null, game_version: gameVersion || null }
  useEffect(() => {
    let live = true
    const v = versionID
    api
      .post<{ data: Plan }>(`${base}/mods/plan`, body)
      .then((r) => live && setResult({ for: v, plan: r.data }))
      .catch((e: Error) => live && setResult({ for: v, error: e.message }))
    return () => {
      live = false
    }
  }, [versionID]) // eslint-disable-line react-hooks/exhaustive-deps

  const install = async () => {
    setBusy(true)
    setError(undefined)
    try {
      const res = await api.post<{ data: { install: Install } }>(`${base}/mods`, { ...body, version_id: plan?.version.id ?? null, accept_warning: accepted, backup, clean_mods: clean })
      onStarted(res.data.install.id)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const packType = plan?.pack ? packLoaders[plan.pack.loader] : undefined
  const mismatch =
    plan?.pack && info.server_type && ((packType && packType !== info.server_type) || (info.game_version && plan.pack.minecraft !== info.game_version))
  const nothing = plan && plan.files.length === 0 && !(plan.pack && plan.pack.overrides > 0)

  return (
    <Modal open title={t('mods.installTitle', { title: hit.title })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <Field label={t('mods.version')} error={versions.error?.message}>
          <Select value={versionID} onChange={(e) => setVersionID(e.target.value)} disabled={!versions.data}>
            <option value="">{t('mods.bestVersion')}</option>
            {(versions.data?.data ?? []).map((v) => (
              <option key={v.id} value={v.id}>
                {v.version_number}
                {v.version_type !== 'release' ? ` (${t(`mods.channels.${v.version_type}`)})` : ''} · {v.game_versions.slice(-3).join(', ')}
              </option>
            ))}
          </Select>
        </Field>

        {/* The warning is always shown, before anything can be downloaded. */}
        <div role="alert" className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-4 text-amber-100">
          <p className="flex items-center gap-2 font-semibold text-amber-200">
            <svg viewBox="0 0 24 24" className="size-5 shrink-0" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
              <path d="M12 3l9.5 17h-19L12 3z" />
              <path d="M12 10v4M12 17.5v.01" />
            </svg>
            {t('mods.warning.title')}
          </p>
          <ul className="mt-2 list-disc space-y-1 ps-5 text-amber-100/90">
            <li>{t('mods.warning.thirdParty')}</li>
            <li>{t('mods.warning.code')}</li>
            <li>{t('mods.warning.trust')}</li>
            <li>{t('mods.warning.serverOnly')}</li>
            <li>{pack ? t('mods.warning.pack') : t('mods.warning.restart')}</li>
          </ul>
        </div>

        <ErrorText>{planError}</ErrorText>
        {!plan && !planError && (
          <p className="flex items-center gap-2 text-zinc-400">
            <Spinner small /> {pack ? t('mods.readingPack') : t('mods.planning')}
          </p>
        )}
        {plan && (
          <>
            {plan.pack && (
              <div className="rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-3 text-zinc-300">
                {t('mods.packNeeds', { loader: typeNames[packType ?? ''] ?? plan.pack.loader, loaderVersion: plan.pack.loader_version, minecraft: plan.pack.minecraft })}
                {mismatch && (
                  <p className="mt-1 text-amber-300">
                    {t('mods.packMismatch')} <VersionLink info={info} />
                  </p>
                )}
                {plan.pack.overrides > 0 && <p className="mt-1 text-xs text-zinc-500">{t('mods.overrides', { count: plan.pack.overrides, size: bytes(plan.pack.override_bytes) })}</p>}
              </div>
            )}
            <div>
              <p className="mb-1.5 text-xs font-medium tracking-wide text-zinc-400 uppercase">
                {t('mods.willInstall', { count: plan.files.length, size: bytes(plan.total_size) })}
              </p>
              {plan.files.length > 0 ? (
                <ul className="max-h-48 space-y-1 overflow-y-auto rounded-xl border border-tint/[0.06] p-2">
                  {plan.files.map((f) => (
                    <li key={f.path} className="flex flex-wrap items-center gap-2 px-1">
                      <span className="min-w-0 truncate font-mono text-xs text-zinc-200">{f.path}</span>
                      {f.dependency && <Badge tone="ember">{t('mods.dependency', { title: f.title })}</Badge>}
                      {f.optional && <Badge>{t('mods.optional')}</Badge>}
                      <span className="ms-auto text-xs text-zinc-500 tabular-nums">{f.size ? bytes(f.size) : ''}</span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-zinc-400">{nothing ? t('mods.nothing') : t('mods.onlyConfig')}</p>
              )}
            </div>
            {plan.skipped.length > 0 && (
              <details className="rounded-xl border border-tint/[0.06] p-3" open={plan.skipped.length <= 6}>
                <summary className="cursor-pointer text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('mods.skipped', { count: plan.skipped.length })}</summary>
                <ul className="mt-2 max-h-40 space-y-1 overflow-y-auto">
                  {plan.skipped.map((s, i) => (
                    <li key={i} className="flex flex-wrap items-center gap-2">
                      <span className="text-zinc-300">{s.name}</span>
                      <Badge tone={s.reason === 'client_only' ? 'zinc' : s.reason === 'installed' ? 'green' : 'amber'}>
                        {t(`mods.reasons.${s.reason}`, { defaultValue: s.reason })}
                      </Badge>
                    </li>
                  ))}
                </ul>
              </details>
            )}
            <div className="flex flex-col gap-1">
              <Toggle checked={backup} onChange={setBackup} label={t('version.backup')} />
              {!info.can_backup ? (
                <p className="ms-12 text-xs text-zinc-500">{t('version.backupNoPermission')}</p>
              ) : !backupRoom ? (
                <p className="ms-12 text-xs text-amber-300">{info.backups.limit === 0 ? t('version.backupNone') : t('version.backupFull')}</p>
              ) : (
                <p className="ms-12 text-xs text-zinc-500">{t('mods.backupHint')}</p>
              )}
              {pack && info.can_clean_mods && (
                <>
                  <Toggle checked={clean} onChange={setClean} label={t('mods.clean')} />
                  <p className="ms-12 text-xs text-zinc-500">{t('mods.cleanHint')}</p>
                </>
              )}
            </div>
            <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-tint/[0.08] bg-tint/[0.02] p-3 text-zinc-200">
              <input type="checkbox" className="mt-0.5 size-4 accent-ember-500" checked={accepted} onChange={(e) => setAccepted(e.target.checked)} />
              <span>{t('mods.accept')}</span>
            </label>
          </>
        )}
        <ErrorText>{error}</ErrorText>
        <div className="flex flex-wrap items-center justify-end gap-2 max-sm:[&>*]:flex-1">
          {pack && resources.data && !stopped && <span className="text-xs text-amber-300">{t('mods.stopFirst')}</span>}
          <Button variant="ghost" onClick={onClose}>
            {t('ui.cancel', { ns: 'common' })}
          </Button>
          <Button
            variant="primary"
            busy={busy}
            disabled={!plan || !accepted || !!nothing || (pack && !stopped) || (backup && (!info.can_backup || !backupRoom))}
            onClick={() => void install()}
          >
            {t('mods.download')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}

interface InstalledVersion {
  id: string
  version_number: string
  version_type: 'release' | 'beta' | 'alpha'
  game_versions: string[]
  date_published: string
  file?: string
}

interface InstalledFile {
  file: string
  size: number
  modified: string
  project: { id: string; slug: string; title: string; icon_url: string } | null
  version: InstalledVersion | null
  update: InstalledVersion | null
  unread?: boolean
}

interface UpdatePlan {
  updates: { title: string; from: string; to: string; file: string }[]
  files: PlannedFile[]
  skipped: { name: string; path?: string; reason: string }[]
}

/** What is in the mods or plugins folder, with updates from Modrinth. */
function Installed({
  info,
  serverType,
  tabs,
  kind,
  gameVersion,
  busy,
  onStarted,
  onRemoved,
}: {
  info: Info
  serverType: string
  tabs: ReactNode
  kind: Kind
  gameVersion: string
  busy: boolean
  onStarted: (id: number) => void
  onRemoved: () => void
}) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const params = new URLSearchParams({ server_type: serverType, kind: kind.id, game_version: gameVersion })
  const res = useQuery<{ data: { dir: string; files: InstalledFile[]; more: number } }>(`${base}/mods/installed?${params}`)
  const [text, setText] = useState('')
  const [updating, setUpdating] = useState<InstalledFile[] | null>(null)
  const files = res.data?.data.files ?? []
  const outdated = files.filter((f) => f.update)
  const needle = text.trim().toLowerCase()
  const shown = needle ? files.filter((f) => f.file.toLowerCase().includes(needle) || f.project?.title.toLowerCase().includes(needle)) : files
  const remove = async (f: InstalledFile) => {
    await api.post(`${base}/mods/remove`, { server_type: serverType, kind: kind.id, files: [f.file] })
    onRemoved()
  }

  return (
    <Card title={t('mods.installedTitle', { dir: kind.dir })} actions={tabs}>
      <div className="space-y-4">
        <ErrorText>{res.error?.message}</ErrorText>
        {!res.data ? (
          !res.error && (
            <p className="flex items-center gap-2 text-sm text-zinc-400">
              <Spinner small /> {t('mods.checking')}
            </p>
          )
        ) : files.length === 0 ? (
          <Empty title={t(kind.id === 'plugin' ? 'mods.installedEmpty.plugin' : 'mods.installedEmpty.mod')} body={t('mods.installedEmptyBody', { dir: kind.dir })} />
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-3">
              <p className="text-sm text-zinc-300">
                {t(kind.id === 'plugin' ? 'mods.installedCount.plugin' : 'mods.installedCount.mod', { count: files.length })}
                <span className="mx-1.5 text-zinc-600" aria-hidden>
                  ·
                </span>
                {outdated.length > 0 ? (
                  <span className="text-amber-300">{t('mods.updatesAvailable', { count: outdated.length })}</span>
                ) : (
                  <span className="text-emerald-300">{t('mods.allUpToDate')}</span>
                )}
              </p>
              {info.can_update && outdated.length > 0 && (
                <Button size="sm" variant="primary" className="ms-auto max-sm:w-full" disabled={busy} onClick={() => setUpdating(outdated)}>
                  {t('mods.updateAll', { count: outdated.length })}
                </Button>
              )}
            </div>
            {files.length > 8 && (
              <Input type="search" value={text} onChange={(e) => setText(e.target.value)} placeholder={t('mods.filterInstalled')} aria-label={t('mods.filterInstalled')} />
            )}
            <ul className="divide-y divide-tint/[0.06]">
              {shown.map((f) => (
                <li key={f.file} className="flex flex-wrap items-center gap-3 py-3 first:pt-0 last:pb-0 sm:flex-nowrap">
                  {f.project?.icon_url ? (
                    <img src={f.project.icon_url} alt="" loading="lazy" referrerPolicy="no-referrer" className="size-10 shrink-0 rounded-xl bg-tint/[0.04] object-cover" />
                  ) : (
                    <div className={`size-10 shrink-0 rounded-xl ${f.project ? 'phoenix-gradient opacity-60' : 'bg-tint/[0.06]'}`} aria-hidden />
                  )}
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      {f.project ? (
                        <a
                          href={`https://modrinth.com/project/${f.project.slug || f.project.id}`}
                          target="_blank"
                          rel="noreferrer"
                          className="font-medium text-fg hover:underline"
                        >
                          {f.project.title}
                        </a>
                      ) : (
                        <span className="font-medium break-all text-fg">{f.file}</span>
                      )}
                      {f.version && <span className="text-xs text-zinc-400 tabular-nums">{f.version.version_number}</span>}
                      {f.update ? (
                        <Badge tone="amber">
                          <span className="inline-flex items-center gap-1">
                            <svg viewBox="0 0 24 24" className="size-3" fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
                              <path d="M12 19V5M5 12l7-7 7 7" />
                            </svg>
                            {t('mods.updateTo', { version: f.update.version_number })}
                          </span>
                        </Badge>
                      ) : f.version ? (
                        <Badge tone="green">{t('mods.upToDate')}</Badge>
                      ) : (
                        <Badge>{f.unread ? t('mods.unread') : t('mods.notOnModrinth')}</Badge>
                      )}
                    </div>
                    <p className="mt-0.5 truncate font-mono text-xs text-zinc-500">
                      {f.project ? `${f.file} · ` : ''}
                      {bytes(f.size)}
                    </p>
                  </div>
                  <div className="flex shrink-0 gap-2 max-sm:w-full max-sm:[&>*]:flex-1">
                    {info.can_update && f.update && (
                      <Button size="sm" variant="secondary" disabled={busy} onClick={() => setUpdating([f])}>
                        {t('mods.update')}
                      </Button>
                    )}
                    {info.can_remove && (
                      <ConfirmButton
                        label={t('mods.remove')}
                        title={t('mods.removeTitle', { title: f.project?.title ?? f.file })}
                        body={
                          <>
                            <p>{t('mods.removeBody', { path: `${kind.dir}/${f.file}` })}</p>
                            <p className="mt-2 text-xs text-zinc-500">{t('mods.removeHint')}</p>
                          </>
                        }
                        confirm={t('mods.remove')}
                        disabled={busy}
                        onConfirm={() => remove(f)}
                      />
                    )}
                  </div>
                </li>
              ))}
            </ul>
            {needle && shown.length === 0 && <p className="text-sm text-zinc-500">{t('mods.noMatch')}</p>}
            {res.data.data.more > 0 && <p className="text-xs text-zinc-500">{t('mods.more', { count: res.data.data.more })}</p>}
          </>
        )}
        <p className="text-xs text-zinc-500">{t('mods.installedSource')}</p>
      </div>
      {updating && (
        <UpdateModal
          files={updating}
          info={info}
          serverType={serverType}
          kind={kind}
          gameVersion={gameVersion}
          onClose={() => setUpdating(null)}
          onStarted={(id) => {
            setUpdating(null)
            onStarted(id)
          }}
        />
      )}
    </Card>
  )
}

function UpdateModal({
  files,
  info,
  serverType,
  kind,
  gameVersion,
  onClose,
  onStarted,
}: {
  files: InstalledFile[]
  info: Info
  serverType: string
  kind: Kind
  gameVersion: string
  onClose: () => void
  onStarted: (id: number) => void
}) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const backupRoom = info.backups.limit > info.backups.used
  const [backup, setBackup] = useState(info.can_backup && backupRoom && files.length > 1)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const [skipped, setSkipped] = useState<UpdatePlan['skipped']>([])

  const update = async () => {
    setBusy(true)
    setError(undefined)
    try {
      const res = await api.post<{ data: { install: Install; plan: UpdatePlan } }>(`${base}/mods/update`, {
        server_type: serverType,
        kind: kind.id,
        game_version: gameVersion || null,
        files: files.map((f) => f.file),
        backup,
      })
      setSkipped(res.data.plan.skipped)
      onStarted(res.data.install.id)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const title = files.length === 1 ? t('mods.updateTitle', { title: files[0].project?.title ?? files[0].file }) : t('mods.updateAllTitle', { count: files.length })
  return (
    <Modal open title={title} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <ul className="max-h-64 space-y-1 overflow-y-auto rounded-xl border border-tint/[0.06] p-2">
          {files.map((f) => (
            <li key={f.file} className="flex flex-wrap items-center gap-x-2 gap-y-0.5 px-1 py-0.5">
              <span className="font-medium text-zinc-100">{f.project?.title ?? f.file}</span>
              <span className="text-xs text-zinc-400 tabular-nums">
                {f.version?.version_number} <span aria-hidden>→</span>
                <span className="sr-only">{t('mods.to')}</span> <span className="text-emerald-300">{f.update?.version_number}</span>
              </span>
              {f.update && f.update.version_type !== 'release' && <Badge tone="amber">{t(`mods.channels.${f.update.version_type}`)}</Badge>}
              <span className="ms-auto font-mono text-xs text-zinc-500 max-sm:w-full">{f.update?.file ?? f.file}</span>
            </li>
          ))}
        </ul>
        <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-amber-100/90">
          <p>{t('mods.updateWarning')}</p>
        </div>
        {skipped.length > 0 && <p className="text-xs text-zinc-500">{t('mods.skipped', { count: skipped.length })}</p>}
        <div className="flex flex-col gap-1">
          <Toggle checked={backup} onChange={setBackup} label={t('version.backup')} />
          {!info.can_backup ? (
            <p className="ms-12 text-xs text-zinc-500">{t('version.backupNoPermission')}</p>
          ) : !backupRoom ? (
            <p className="ms-12 text-xs text-amber-300">{info.backups.limit === 0 ? t('version.backupNone') : t('version.backupFull')}</p>
          ) : (
            <p className="ms-12 text-xs text-zinc-500">{t('mods.updateBackupHint')}</p>
          )}
        </div>
        <ErrorText>{error}</ErrorText>
        <div className="flex flex-wrap items-center justify-end gap-2 max-sm:[&>*]:flex-1">
          <Button variant="ghost" onClick={onClose}>
            {t('ui.cancel', { ns: 'common' })}
          </Button>
          <Button variant="primary" busy={busy} disabled={backup && (!info.can_backup || !backupRoom)} onClick={() => void update()}>
            {files.length === 1 ? t('mods.update') : t('mods.updateAll', { count: files.length })}
          </Button>
        </div>
      </div>
    </Modal>
  )
}

const steps = ['backup', 'installing', 'done'] as const

function Progress({ id, onFinished }: { id: number; onFinished: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const q = useQuery<{ data: Install }>(`${base}/mods/installs/${id}`, { interval: 2000 })
  const c = q.data?.data
  const finished = c?.status === 'done' || c?.status === 'failed'
  // onFinished changes every render; only the status change matters.
  useEffect(() => {
    if (finished) void onFinished()
  }, [finished]) // eslint-disable-line react-hooks/exhaustive-deps
  if (!c) return null
  const shown = steps.filter((s) => s !== 'backup' || c.backup_uuid)
  const at = shown.indexOf(c.status === 'failed' ? 'installing' : c.status)
  return (
    <Card title={t(c.kind === 'update' ? 'mods.updatingTitle' : 'mods.progressTitle', { title: c.title, version: c.version })}>
      <ol className="flex flex-col gap-3 sm:flex-row sm:items-center sm:gap-6">
        {shown.map((s, i) => {
          const done = i < at || c.status === 'done'
          const active = i === at && !finished
          return (
            <li key={s} className="flex items-center gap-2.5 text-sm">
              <span
                className={`flex size-7 shrink-0 items-center justify-center rounded-full text-xs font-semibold ${
                  done ? 'bg-emerald-500/20 text-emerald-300' : active ? 'bg-ember-500/20 text-ember-400' : 'bg-tint/[0.06] text-zinc-500'
                }`}
              >
                {done ? '✓' : active ? <Spinner small /> : i + 1}
              </span>
              <span className={done || active ? 'text-zinc-100' : 'text-zinc-500'}>
                {s === 'installing' && c.status === 'installing' ? t('mods.filesProgress', { done: c.files_done, total: c.files_total }) : t(`version.steps.${s}`)}
              </span>
            </li>
          )
        })}
      </ol>
      {c.status === 'failed' && <ErrorText>{c.error ?? t('mods.failed')}</ErrorText>}
      {c.status === 'done' && <p className="mt-4 text-xs text-zinc-400">{t('mods.doneHint')}</p>}
      {!finished && <p className="mt-4 text-xs text-zinc-500">{t('mods.progressHint')}</p>}
    </Card>
  )
}

const tones = { done: 'green', failed: 'red', backup: 'amber', installing: 'amber' } as const

function History({ info }: { info: Info }) {
  const { t } = useTranslation('server')
  return (
    <Card title={t('mods.history')}>
      {info.history.length === 0 ? (
        <Empty title={t('mods.noHistory')} body={t('mods.noHistoryBody')} />
      ) : (
        <Table head={[t('mods.installed'), t('version.status'), t('version.by'), t('version.when')]}>
          {info.history.map((c) => (
            <tr key={c.id}>
              <Td>
                <span className="font-medium text-zinc-100">{c.title}</span>
                <span className="ms-2 text-xs text-zinc-500">{c.version}</span>
                <span className="ms-2 text-xs text-zinc-500">{t(`mods.kinds.${c.kind}`)}</span>
              </Td>
              <Td>
                <Badge tone={tones[c.status]}>{t(`version.statuses.${c.status}`)}</Badge>
                {c.skipped > 0 && <span className="ms-2 text-xs text-zinc-500">{t('mods.skippedShort', { count: c.skipped })}</span>}
                {c.status === 'failed' && c.error && <p className="mt-1 text-xs text-rose-300">{c.error}</p>}
              </Td>
              <Td>{c.user ?? '—'}</Td>
              <Td>{relative(c.created_at)}</Td>
            </tr>
          ))}
        </Table>
      )}
    </Card>
  )
}
