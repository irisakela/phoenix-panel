import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Badge, Card, Empty, Loading } from '../../components/ui'
import { useQuery, type List } from '../../lib/api'
import { mib } from '../../lib/format'
import { A, ManageServerLink, P, type AdminServer, type Data } from './common'
import { Slot } from '../../extensions/Slot'
import { needsSetup, type SetupState } from './Setup'

const icons = {
  servers: 'M4 5h16v5H4zM4 14h16v5H4zM8 7.5h.01M8 16.5h.01',
  users: 'M16 19v-1a4 4 0 00-4-4H7a4 4 0 00-4 4v1M9.5 10a3 3 0 100-6 3 3 0 000 6zM21 19v-1a4 4 0 00-3-3.85M15.5 4.15a3 3 0 010 5.7',
  nodes: 'M12 3l8 4.5v9L12 21l-8-4.5v-9zM12 12l8-4.5M12 12v9M12 12L4 7.5',
  locations: 'M12 21s-7-6.2-7-11.5a7 7 0 0114 0C19 14.8 12 21 12 21zM12 12a2.5 2.5 0 100-5 2.5 2.5 0 000 5z',
  nests: 'M12 3c4 0 7 4.5 7 9.5S16 21 12 21s-7-3.5-7-8.5S8 3 12 3z',
  plus: 'M12 5v14M5 12h14',
}

function Icon({ d, className = 'size-4' }: { d: string; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  )
}

function Stat({ label, url, to, icon }: { label: string; url: string; to: string; icon: string }) {
  const q = useQuery<List<unknown>>(`${url}?per_page=1`)
  return (
    <Link to={to} className="glass group flex items-center gap-4 rounded-2xl p-4 transition hover:border-ember-500/40">
      <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-ember-500/10 text-ember-400 transition group-hover:bg-ember-500/20">
        <Icon d={icon} className="size-5" />
      </span>
      <span className="min-w-0">
        <span className="block truncate text-xs tracking-wide text-zinc-500 uppercase">{label}</span>
        <span className="mt-0.5 block text-2xl font-semibold text-fg tabular-nums">{q.data?.meta?.pagination?.total ?? '–'}</span>
      </span>
    </Link>
  )
}

function QuickAction({ to, label }: { to: string; label: string }) {
  return (
    <Link
      to={to}
      className="flex items-center gap-2 rounded-xl border border-tint/[0.06] bg-tint/[0.03] px-3.5 py-2.5 text-sm text-zinc-200 transition hover:border-ember-500/40 hover:bg-tint/[0.06] max-md:min-h-11"
    >
      <Icon d={icons.plus} className="size-4 text-ember-400" />
      {label}
    </Link>
  )
}

/** The newest servers, each with a shortcut into its own management page. */
function RecentServers() {
  const { t } = useTranslation('admin')
  const q = useQuery<List<AdminServer>>(`${A}/servers?per_page=6&sort=-id&include=user,node`)
  const list = (q.data?.data.map((d) => d.attributes) ?? []).sort((a, b) => b.id - a.id)
  return (
    <Card
      title={t('overview.recentServers')}
      actions={
        <Link to="/admin/servers" className="text-xs text-ember-400 hover:underline">
          {t('overview.viewAll')}
        </Link>
      }
    >
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('servers.empty')} />
      ) : (
        <ul className="-mx-5 -my-5 divide-y divide-tint/[0.04]">
          {list.map((s) => (
            <li key={s.id} className="flex flex-wrap items-center gap-3 px-5 py-3">
              <div className="min-w-0 flex-1">
                <Link to={`/admin/servers/${s.id}`} className="flex items-center gap-2 font-medium text-zinc-100 hover:text-ember-400">
                  <span className="truncate">{s.name}</span>
                  {s.suspended && <Badge tone="red">{t('servers.suspended')}</Badge>}
                </Link>
                <p className="truncate text-xs text-zinc-500">
                  {[s.relationships?.user?.attributes.username, s.relationships?.node?.attributes.name, `${mib(s.limits.memory, '∞')} · ${mib(s.limits.disk, '∞')}`].filter(Boolean).join(' · ')}
                </p>
              </div>
              <ManageServerLink identifier={s.identifier} label={t('servers.manageShort')} />
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

export function AdminOverview() {
  const { t } = useTranslation('admin')
  const meta = useQuery<{ version: string }>('/api/phoenix/meta')
  const v = useQuery<Data<{ current: string; latest: string | null; update_available: boolean; url: string | null }>>(`${P}/version`)
  const latest = v.data?.data
  const setup = useQuery<Data<SetupState>>(`${P}/setup`)
  return (
    <div className="space-y-6">
      <Slot name="admin.overview.before" />
      {needsSetup(setup.data?.data) && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-ember-500/30 bg-ember-500/10 px-5 py-4 text-sm">
          <div>
            <p className="font-medium text-fg">{t('setup.bannerTitle')}</p>
            <p className="text-zinc-300">{t('setup.bannerBody')}</p>
          </div>
          <Link to="/admin/setup" className="phoenix-gradient rounded-xl px-4 py-2 text-sm font-medium text-white">
            {t('setup.start')}
          </Link>
        </div>
      )}
      {latest?.update_available && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-ember-500/30 bg-ember-500/10 px-5 py-4 text-sm">
          <p className="text-zinc-200">{t('overview.updateAvailable', { latest: latest.latest, current: latest.current })}</p>
          <div className="flex items-center gap-4">
            <Link to="/admin/updates" className="rounded-lg bg-ember-500/20 px-3 py-1 text-xs font-medium text-ember-300 hover:bg-ember-500/30">
              {t('overview.updateNow')}
            </Link>
            {latest.url && (
              <a href={latest.url} target="_blank" rel="noreferrer" className="text-ember-400 hover:underline">
                {t('overview.releaseNotes')}
              </a>
            )}
          </div>
        </div>
      )}
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-5">
        <Stat label={t('tabs.servers')} url={`${A}/servers`} to="/admin/servers" icon={icons.servers} />
        <Stat label={t('tabs.users')} url={`${A}/users`} to="/admin/users" icon={icons.users} />
        <Stat label={t('tabs.nodes')} url={`${A}/nodes`} to="/admin/nodes" icon={icons.nodes} />
        <Stat label={t('tabs.locations')} url={`${A}/locations`} to="/admin/locations" icon={icons.locations} />
        <Stat label={t('tabs.nests')} url={`${A}/nests`} to="/admin/nests" icon={icons.nests} />
      </div>
      <div className="grid gap-6 lg:grid-cols-3">
        <div className="lg:col-span-2">
          <RecentServers />
        </div>
        <Card title={t('overview.quickActions')}>
          <div className="grid gap-2">
            <QuickAction to="/admin/servers?new" label={t('servers.create')} />
            <QuickAction to="/admin/users?new" label={t('users.create')} />
            <QuickAction to="/admin/nodes?new" label={t('overview.addNode')} />
          </div>
        </Card>
      </div>
      <Card title={t('overview.system')}>
        <dl className="grid gap-4 text-sm sm:grid-cols-2">
          <div>
            <dt className="text-xs text-zinc-500">{t('overview.version')}</dt>
            <dd className="font-mono text-zinc-200">
              {meta.data?.version ?? '–'}
              {latest?.latest && !latest.update_available && <span className="ms-2 font-sans text-xs text-emerald-400">{t('overview.upToDate')}</span>}
            </dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('overview.compat')}</dt>
            <dd className="text-zinc-200">{t('overview.compatBody')}</dd>
          </div>
        </dl>
      </Card>
      <Slot name="admin.overview.after" />
    </div>
  )
}
