import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Card } from '../../components/ui'
import { useQuery, type List } from '../../lib/api'
import { A, P, type Data } from './common'
import { Slot } from '../../extensions/Slot'
import { needsSetup, type SetupState } from './Setup'

function Stat({ label, url, to }: { label: string; url: string; to: string }) {
  const q = useQuery<List<unknown>>(`${url}?per_page=1`)
  return (
    <Link to={to} className="glass block rounded-2xl p-5 transition hover:border-ember-500/40">
      <p className="text-xs tracking-wide text-zinc-500 uppercase">{label}</p>
      <p className="mt-2 text-2xl font-semibold text-fg tabular-nums">{q.data?.meta?.pagination?.total ?? '–'}</p>
    </Link>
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
        <Stat label={t('tabs.servers')} url={`${A}/servers`} to="/admin/servers" />
        <Stat label={t('tabs.users')} url={`${A}/users`} to="/admin/users" />
        <Stat label={t('tabs.nodes')} url={`${A}/nodes`} to="/admin/nodes" />
        <Stat label={t('tabs.locations')} url={`${A}/locations`} to="/admin/locations" />
        <Stat label={t('tabs.nests')} url={`${A}/nests`} to="/admin/nests" />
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
