import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Badge, Card, ConfirmButton, Empty, ErrorText, Field, Loading, Select, Spinner, Table, Td, Toggle } from '../../components/ui'
import { api, useQuery } from '../../lib/api'
import { relative } from '../../lib/format'
import type { Resources } from '../../lib/types'
import { useServer } from './context'

// The Minecraft version switcher (Phoenix): pick a server type and game
// version and Wings swaps the jar in place, optionally after a backup.

interface Loader {
  id: string
  name: string
  modded: boolean
}

interface Change {
  id: number
  user: string | null
  loader: string
  version: string
  build_id: number | null
  build: string
  java: number | null
  image: string | null
  backup_uuid: string | null
  status: 'backup' | 'installing' | 'done' | 'failed'
  error: string | null
  created_at: string
  finished_at: string | null
}

interface Info {
  supported: boolean
  reason: string | null
  jar_file: string
  loaders: Loader[]
  current: Change | null
  running: Change | null
  history: Change[]
  can_switch: boolean
  can_backup: boolean
  backups: { limit: number; used: number }
}

interface GameVersion {
  id: string
  type: string
  supported: boolean
  java: number
  builds: number
  latest_build_id: number
  latest_build: string
}

interface GameBuild {
  id: number
  name: string
  experimental: boolean
  created: string | null
}

export function Version() {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const q = useQuery<{ data: Info }>(`${base}/versions`)
  const [watching, setWatching] = useState<number | null>(null)
  const [javaWarning, setJavaWarning] = useState<string | null>(null)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  const runningID = watching ?? d.running?.id ?? null
  return (
    <div className="space-y-6">
      <Current info={d} />
      {javaWarning && (
        <div className="rounded-2xl border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm text-amber-200">
          {javaWarning}{' '}
          <Link to="../startup" relative="path" className="underline">
            {t('version.openStartup')}
          </Link>
        </div>
      )}
      {runningID !== null && (
        <Progress
          id={runningID}
          info={d}
          onFinished={async () => {
            setWatching(null)
            await q.reload()
          }}
        />
      )}
      {!d.supported ? (
        <Card title={t('version.switchTitle')}>
          <p className="text-sm text-zinc-400">{d.reason}</p>
        </Card>
      ) : d.can_switch ? (
        runningID === null && (
          <SwitchForm
            info={d}
            onStarted={(id, warning) => {
              setJavaWarning(warning)
              setWatching(id)
            }}
          />
        )
      ) : (
        <Card title={t('version.switchTitle')}>
          <p className="text-sm text-zinc-400">{t('version.noPermission')}</p>
        </Card>
      )}
      <History info={d} />
    </div>
  )
}

function loaderName(info: Info, id: string) {
  return info.loaders.find((l) => l.id === id)?.name ?? id
}

function Current({ info }: { info: Info }) {
  const { t } = useTranslation('server')
  const c = info.current
  return (
    <Card>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
        <div className="flex size-12 shrink-0 items-center justify-center rounded-2xl bg-ember-500/15 text-ember-400" aria-hidden>
          <svg viewBox="0 0 24 24" className="size-6" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinejoin="round">
            <path d="M12 3l8 4.5v9L12 21l-8-4.5v-9L12 3z" />
            <path d="M12 12l8-4.5M12 12v9M12 12L4 7.5" />
          </svg>
        </div>
        <div className="min-w-0 flex-1">
          <p className="text-xs font-medium tracking-wide text-zinc-500 uppercase">{t('version.current')}</p>
          {c ? (
            <p className="mt-0.5 text-lg font-semibold text-fg">
              {loaderName(info, c.loader)} {c.version}
              <span className="ms-2 text-sm font-normal text-zinc-400">{t('version.buildName', { build: c.build })}</span>
            </p>
          ) : (
            <p className="mt-0.5 text-sm text-zinc-300">{t('version.unknown')}</p>
          )}
        </div>
        <dl className="grid grid-cols-2 gap-x-6 gap-y-1 text-sm max-sm:w-full">
          <dt className="text-xs text-zinc-500">{t('version.jarFile')}</dt>
          <dd className="font-mono text-xs text-zinc-300">{info.jar_file || '—'}</dd>
          {c?.java ? (
            <>
              <dt className="text-xs text-zinc-500">{t('version.java')}</dt>
              <dd className="text-zinc-300">{c.java}</dd>
            </>
          ) : null}
          {c && (
            <>
              <dt className="text-xs text-zinc-500">{t('version.switched')}</dt>
              <dd className="text-zinc-300">{relative(c.finished_at ?? c.created_at)}</dd>
            </>
          )}
        </dl>
      </div>
    </Card>
  )
}

const steps = ['backup', 'installing', 'done'] as const

function Progress({ id, info, onFinished }: { id: number; info: Info; onFinished: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const q = useQuery<{ data: Change }>(`${base}/versions/changes/${id}`, { interval: 2000 })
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
    <Card title={t('version.progressTitle', { loader: loaderName(info, c.loader), version: c.version })}>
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
              <span className={done || active ? 'text-zinc-100' : 'text-zinc-500'}>{t(`version.steps.${s}`)}</span>
            </li>
          )
        })}
      </ol>
      {c.status === 'failed' && <ErrorText>{c.error ?? t('version.failed')}</ErrorText>}
      {!finished && <p className="mt-4 text-xs text-zinc-500">{t('version.progressHint')}</p>}
    </Card>
  )
}

function SwitchForm({ info, onStarted }: { info: Info; onStarted: (id: number, javaWarning: string | null) => void }) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const [loader, setLoader] = useState(info.current?.loader ?? 'PAPER')
  const [picked, setVersion] = useState('')
  const [build, setBuild] = useState('')
  const [snapshots, setSnapshots] = useState(false)
  const backupRoom = info.backups.limit > info.backups.used
  const [backup, setBackup] = useState(info.can_backup && backupRoom)
  const versions = useQuery<{ data: GameVersion[] }>(`${base}/versions/loaders/${loader}`)
  const resources = useQuery<{ attributes: Resources }>(`${base}/resources`, { interval: 5000 })
  const state = resources.data?.attributes.current_state

  const list = useMemo(() => (versions.data?.data ?? []).filter((v) => snapshots || v.type === 'RELEASE'), [versions.data, snapshots])
  // The newest release until the user picks one.
  const version = list.some((v) => v.id === picked) ? picked : (list[0]?.id ?? '')
  const builds = useQuery<{ data: GameBuild[] }>(version ? `${base}/versions/loaders/${loader}/${encodeURIComponent(version)}` : null)
  const selected = list.find((v) => v.id === version)
  const buildName = build ? builds.data?.data.find((b) => String(b.id) === build)?.name : selected?.latest_build
  const name = loaderName(info, loader)
  const stopped = state === 'offline'

  const start = async () => {
    const res = await api.post<{ data: { change: Change; java_warning: string | null } }>(`${base}/versions`, {
      loader,
      version,
      build_id: build ? Number(build) : null,
      backup,
    })
    onStarted(res.data.change.id, res.data.java_warning)
  }

  return (
    <Card title={t('version.switchTitle')}>
      <div className="space-y-5">
        <p className="text-sm text-zinc-400">{t('version.hint')}</p>
        <div>
          <p className="mb-2 text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('version.type')}</p>
          <div role="radiogroup" aria-label={t('version.type')} className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
            {info.loaders.map((l) => (
              <button
                key={l.id}
                type="button"
                role="radio"
                aria-checked={loader === l.id}
                onClick={() => {
                  setLoader(l.id)
                  setVersion('')
                  setBuild('')
                }}
                className={`rounded-xl border px-3 py-2.5 text-start transition-colors max-md:min-h-14 ${
                  loader === l.id ? 'border-ember-500/60 bg-ember-500/10' : 'border-tint/[0.08] bg-tint/[0.02] hover:bg-tint/[0.05]'
                }`}
              >
                <span className="block text-sm font-medium text-fg">{l.name}</span>
                <span className="block text-xs text-zinc-500">{t(`version.loaders.${l.id}`, { defaultValue: l.modded ? t('version.mods') : t('version.plugins') })}</span>
              </button>
            ))}
          </div>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={t('version.version')}
            hint={selected ? (selected.java ? t('version.needsJava', { java: selected.java }) : undefined) : undefined}
            error={versions.error?.message}
          >
            <Select value={version} onChange={(e) => (setVersion(e.target.value), setBuild(''))} disabled={!versions.data}>
              {!versions.data && <option>{t('version.loading')}</option>}
              {list.map((v) => (
                <option key={v.id} value={v.id}>
                  {v.id}
                  {v.type !== 'RELEASE' ? ` (${v.type.toLowerCase()})` : ''}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('version.build')} error={builds.error?.message}>
            <Select value={build} onChange={(e) => setBuild(e.target.value)} disabled={!selected}>
              <option value="">{selected ? t('version.latestBuild', { build: selected.latest_build }) : '—'}</option>
              {(builds.data?.data ?? [])
                .filter((b) => b.id !== selected?.latest_build_id)
                .map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name}
                    {b.experimental ? ` (${t('version.experimental')})` : ''}
                  </option>
                ))}
            </Select>
          </Field>
        </div>
        <div className="flex flex-col gap-1">
          <Toggle checked={snapshots} onChange={setSnapshots} label={t('version.snapshots')} />
          <Toggle checked={backup} onChange={setBackup} label={t('version.backup')} />
          {!info.can_backup ? (
            <p className="ms-12 text-xs text-zinc-500">{t('version.backupNoPermission')}</p>
          ) : !backupRoom ? (
            <p className="ms-12 text-xs text-amber-300">{info.backups.limit === 0 ? t('version.backupNone') : t('version.backupFull')}</p>
          ) : (
            <p className="ms-12 text-xs text-zinc-500">{t('version.backupHint')}</p>
          )}
        </div>
        <div className="rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-3 text-xs text-zinc-400">{t('version.keeps')}</div>
        <div className="flex flex-wrap items-center justify-end gap-3">
          {state && !stopped && <span className="text-xs text-amber-300">{t('version.stopFirst')}</span>}
          <ConfirmButton
            variant="primary"
            size="md"
            disabled={!selected || !stopped || (backup && (!info.can_backup || !backupRoom))}
            label={t('version.submit')}
            title={t('version.confirmTitle', { loader: name, version })}
            body={
              <div className="space-y-2">
                <p>{t('version.confirmBody', { loader: name, version, build: buildName ?? '' })}</p>
                <p className="text-zinc-400">{backup ? t('version.confirmBackup') : t('version.confirmNoBackup')}</p>
              </div>
            }
            confirm={t('version.submit')}
            onConfirm={start}
          />
        </div>
      </div>
    </Card>
  )
}

const tones = { done: 'green', failed: 'red', backup: 'amber', installing: 'amber' } as const

function History({ info }: { info: Info }) {
  const { t } = useTranslation('server')
  return (
    <Card title={t('version.history')}>
      {info.history.length === 0 ? (
        <Empty title={t('version.noHistory')} body={t('version.noHistoryBody')} />
      ) : (
        <Table head={[t('version.switchedTo'), t('version.status'), t('version.by'), t('version.when')]}>
          {info.history.map((c) => (
            <tr key={c.id}>
              <Td>
                <span className="font-medium text-zinc-100">
                  {loaderName(info, c.loader)} {c.version}
                </span>
                <span className="ms-2 text-xs text-zinc-500">{c.build}</span>
              </Td>
              <Td>
                <Badge tone={tones[c.status]}>{t(`version.statuses.${c.status}`)}</Badge>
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
