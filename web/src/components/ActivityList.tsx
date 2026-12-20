import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { qs, useQuery, type List } from '../lib/api'
import { dateTime, relative } from '../lib/format'
import { Sensitive, useMaskIps } from '../lib/privacy'
import type { ActivityLog } from '../lib/types'
import { Badge, Card, Empty, ErrorText, Loading, Pager } from './ui'

function value(v: unknown): string {
  if (Array.isArray(v)) return v.map(value).join(', ')
  if (v && typeof v === 'object') return JSON.stringify(v)
  return String(v ?? '')
}

/** A paginated activity log from a Client API activity endpoint. */
export function ActivityList({ url }: { url: string }) {
  const { t } = useTranslation()
  const mask = useMaskIps()
  const [page, setPage] = useState(1)
  const q = useQuery<List<ActivityLog>>(`${url}${qs({ page, per_page: 25, include: 'actor' })}`)
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <Card>
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('activity.empty')} />
      ) : (
        <ul className="-my-2 divide-y divide-tint/[0.04]">
          {list.map((a) => {
            const actor = a.relationships?.actor?.attributes
            const props = Object.entries(a.properties ?? {}).filter(([k]) => k !== 'useragent')
            return (
              <li key={a.id} className="flex gap-3 py-3">
                {actor ? <img src={actor.image} alt="" className="mt-0.5 size-8 rounded-full" /> : <div className="mt-0.5 size-8 rounded-full bg-ink-700" />}
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 text-sm">
                    <span className="text-zinc-100">{actor?.username ?? t('activity.system')}</span>
                    <span className="font-mono text-xs text-ember-400">{a.event}</span>
                    {a.is_api && <Badge>API</Badge>}
                  </div>
                  {props.length > 0 && (
                    <div className="mt-1 flex flex-wrap gap-1.5">
                      {props.map(([k, v]) => (
                        <span key={k} className="max-w-full truncate rounded-md bg-tint/[0.04] px-1.5 py-0.5 font-mono text-xs text-zinc-400">
                          {k}: {mask(value(v))}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
                <div className="shrink-0 text-end text-xs text-zinc-500" title={dateTime(a.timestamp)}>
                  <p>{relative(a.timestamp)}</p>
                  {a.ip && (
                    <p className="font-mono">
                      <Sensitive value={a.ip} />
                    </p>
                  )}
                </div>
              </li>
            )
          })}
        </ul>
      )}
      <Pager page={page} pages={q.data?.meta?.pagination?.total_pages ?? 1} onPage={setPage} />
    </Card>
  )
}
