import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { NodeHealth } from '../components/NodeHealth'
import { ServerCard } from '../components/ServerCard'
import { Empty, ErrorText, Input, Loading, Pager, Toggle } from '../components/ui'
import { qs, useQuery, type List } from '../lib/api'
import type { Server } from '../lib/types'
import { useUser } from '../lib/user'
import { Slot } from '../extensions/Slot'

export function Dashboard() {
  const { t } = useTranslation('dashboard')
  const { user } = useUser()
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const [all, setAll] = useState(false)
  const q = useQuery<List<Server>>(
    `/api/client${qs({ page, per_page: 24, 'filter[*]': search.trim() || undefined, type: all ? 'admin-all' : undefined, include: 'allocations' })}`,
  )
  const servers = q.data?.data.map((d) => d.attributes) ?? []
  const pagination = q.data?.meta?.pagination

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
          {user?.admin && <Toggle checked={all} onChange={(v) => (setAll(v), setPage(1))} label={t('showAll')} />}
        </div>
      </div>
      <Slot name="dashboard.before" />
      <NodeHealth />
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : servers.length === 0 ? (
        <div className="glass rounded-2xl">
          <Empty title={t('empty.title')} body={t('empty.body')} />
        </div>
      ) : (
        <>
          <p className="mb-3 text-xs text-zinc-500">{t('serverCount', { count: pagination?.total ?? servers.length })}</p>
          <div className="flex flex-col gap-2.5 md:gap-3">
            {servers.map((s) => (
              <ServerCard key={s.uuid} server={s} />
            ))}
          </div>
          <Pager page={page} pages={pagination?.total_pages ?? 1} onPage={setPage} />
        </>
      )}
      <Slot name="dashboard.after" />
    </div>
  )
}
