import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, ConfirmButton, ErrorText, Loading } from '../../components/ui'
import { api, useQuery } from '../../lib/api'
import { dateTime } from '../../lib/format'
import { P, type Data } from './common'

interface UpdateInfo {
  current: string
  latest: string | null
  update_available: boolean
  url: string | null
  supported: boolean
  pending: boolean
  status: { state: 'running' | 'succeeded' | 'failed'; version: string; started_at: string; finished_at: string; exit_code: number | null } | null
  log: string
}

const tone = { running: 'amber', succeeded: 'green', failed: 'red' } as const

/** Admin → Updates: install a new Phoenix release without a terminal. */
export function AdminUpdates() {
  const { t } = useTranslation('admin')
  // Poll while an update is queued or running, a little longer while
  // Phoenix restarts and the requests fail.
  const q = useQuery<Data<UpdateInfo>>(`${P}/updates`, { interval: 2500 })
  const info = q.data?.data
  const busy = !!info && (info.pending || info.status?.state === 'running')
  const log = useRef<HTMLPreElement>(null)
  useEffect(() => {
    if (log.current) log.current.scrollTop = log.current.scrollHeight
  }, [info?.log])

  if (!info) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const restarting = busy && !!q.error
  const finishedNewer = info.status?.state === 'succeeded' && info.status.version !== 'latest' && info.status.version.replace(/^v/, '') !== info.current.replace(/^v/, '')

  return (
    <div className="space-y-6">
      <Card title={t('updates.title')}>
        <dl className="grid gap-4 text-sm sm:grid-cols-3">
          <div>
            <dt className="text-xs text-zinc-500">{t('updates.current')}</dt>
            <dd className="font-mono text-zinc-200">{info.current}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('updates.latest')}</dt>
            <dd className="font-mono text-zinc-200">
              {info.latest ?? '–'}
              {info.latest && !info.update_available && <span className="ms-2 font-sans text-xs text-emerald-400">{t('overview.upToDate')}</span>}
            </dd>
          </div>
          <div className="flex items-end sm:justify-end">
            {info.url && (
              <a href={info.url} target="_blank" rel="noreferrer" className="text-sm text-ember-400 hover:underline">
                {t('overview.releaseNotes')}
              </a>
            )}
          </div>
        </dl>
        <div className="mt-5 border-t border-tint/[0.06] pt-5">
          {info.supported ? (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="max-w-xl text-sm text-zinc-400">{t('updates.how')}</p>
              <ConfirmButton
                variant="primary"
                size="md"
                disabled={busy}
                label={info.update_available ? t('updates.install', { version: info.latest }) : t('updates.reinstall')}
                title={t('updates.confirmTitle', { version: info.latest ?? t('updates.latestName') })}
                body={t('updates.confirmBody')}
                confirm={t('updates.confirm')}
                onConfirm={async () => {
                  await api.post(`${P}/updates`, { version: info.latest ?? 'latest' })
                  await q.reload()
                }}
              />
            </div>
          ) : (
            <div className="space-y-2 text-sm text-zinc-400">
              <p>{t('updates.unsupported')}</p>
              <code className="block rounded-lg bg-black/30 px-3 py-2 text-xs break-all text-zinc-300">
                curl -sSL https://raw.githubusercontent.com/sylphiras/phoenix-panel/main/install.sh | sudo bash -s -- --install
              </code>
            </div>
          )}
        </div>
      </Card>

      {(info.status || info.pending) && (
        <Card
          title={t('updates.lastRun')}
          actions={
            info.pending && !info.status?.state ? (
              <Badge tone="amber">{t('updates.queued')}</Badge>
            ) : info.status ? (
              <Badge tone={tone[info.status.state]}>{t(`updates.state.${info.status.state}`)}</Badge>
            ) : undefined
          }
        >
          {info.status && (
            <p className="mb-3 text-xs text-zinc-500">
              {info.status.version} · {t('updates.started', { when: dateTime(info.status.started_at) })}
              {info.status.finished_at && ` · ${t('updates.finished', { when: dateTime(info.status.finished_at) })}`}
            </p>
          )}
          {info.pending && <p className="mb-3 text-sm text-amber-200">{t('updates.waiting')}</p>}
          {restarting && <p className="mb-3 text-sm text-amber-200">{t('updates.restarting')}</p>}
          {info.status?.state === 'failed' && <p className="mb-3 text-sm text-rose-300">{t('updates.failed')}</p>}
          {finishedNewer && (
            <div className="mb-3 flex items-center justify-between gap-3 text-sm text-emerald-300">
              {t('updates.reloadHint')}
              <Button size="sm" onClick={() => window.location.reload()}>
                {t('updates.reload')}
              </Button>
            </div>
          )}
          {info.log && (
            <pre ref={log} className="max-h-96 overflow-auto rounded-xl bg-black/40 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-zinc-300">
              {info.log}
            </pre>
          )}
        </Card>
      )}
    </div>
  )
}
