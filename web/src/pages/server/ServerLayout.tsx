import { useTranslation } from 'react-i18next'
import { Link, Outlet, useLocation, useParams } from 'react-router'
import { Badge, ErrorText, Loading, Tabs } from '../../components/ui'
import { useQuery, type Item } from '../../lib/api'
import { useSite } from '../../lib/site'
import type { Server } from '../../lib/types'
import { useUser } from '../../lib/user'
import { ServerContext } from './context'
import { isMinecraftJava } from './minecraft'
import { Slot } from '../../extensions/Slot'
import { extensionPath, useExtensionRoutes } from '../../extensions/registry'
import { serverPages } from '../../extensions/slots'

interface ServerResponse extends Item<Server> {
  meta: { is_server_owner: boolean; user_permissions: string[] }
}

export function ServerLayout() {
  const { t } = useTranslation('server')
  const { t: tm } = useTranslation('monitoring')
  const { t: td } = useTranslation('domains')
  const { id = '' } = useParams()
  const location = useLocation()
  const extRoutes = useExtensionRoutes('server')
  const base = `/api/client/servers/${id}`
  const q = useQuery<ServerResponse>(base)
  const site = useSite()
  const { user } = useUser()
  if (q.error && !q.data) {
    return (
      <div className="mx-auto max-w-6xl space-y-4">
        <ErrorText>{q.error.message}</ErrorText>
        <Link to="/" className="text-sm text-ember-400 hover:underline">
          {t('backToServers')}
        </Link>
      </div>
    )
  }
  if (!q.data) return <Loading />
  const server = q.data.attributes
  const permissions = q.data.meta.user_permissions
  const can = (p: string) => permissions.includes('*') || permissions.includes(p)
  const tabs = [
    { to: '', label: t('tabs.console'), end: true, show: true },
    { to: 'graphs', label: tm('tabs.graphs'), show: site?.features.graphs !== false },
    { to: 'files', label: t('tabs.files'), show: can('file.read') || can('file.read-content') },
    { to: 'databases', label: t('tabs.databases'), show: can('database.read') && server.feature_limits.databases !== 0 },
    { to: 'schedules', label: t('tabs.schedules'), show: can('schedule.read') },
    { to: 'users', label: t('tabs.users'), show: can('user.read') },
    { to: 'backups', label: t('tabs.backups'), show: can('backup.read') && server.feature_limits.backups !== 0 },
    { to: 'network', label: t('tabs.network'), show: can('allocation.read') },
    { to: 'domains', label: td('tabs.server'), show: !!site?.features.domains && can('allocation.read') },
    { to: 'startup', label: t('tabs.startup'), show: can('startup.read') },
    { to: 'players', label: t('tabs.players'), show: (can('player.read') || can('control.console')) && isMinecraftJava(server) },
    { to: 'version', label: t('tabs.version'), show: !!site?.features.version_switcher && can('startup.read') && isMinecraftJava(server) },
    { to: 'mods', label: t('tabs.mods'), show: !!site?.features.mod_browser && can('file.read') && isMinecraftJava(server) },
    { to: 'settings', label: t('tabs.settings'), show: true },
    { to: 'split', label: t('tabs.split'), show: !!site?.features.server_splitting && (q.data.meta.is_server_owner || !!user?.admin) },
    { to: 'alerts', label: tm('tabs.alerts'), show: (!!site?.features.server_alerts && q.data.meta.is_server_owner) || !!user?.admin },
    { to: 'activity', label: t('tabs.activity'), show: can('activity.read') },
    ...extRoutes
      .filter(({ route }) => route.name)
      .map(({ ext, route }) => ({
        to: extensionPath('', ext.identifier, route.path).slice(1),
        label: route.name!,
        end: false,
        show: (!route.permission || can(route.permission)) && (!route.adminOnly || permissions.includes('*')),
      })),
  ]
  const slotProps = { server, permissions, can }
  // "server.<page>.before/after" for the built-in page being shown.
  const sub = location.pathname.split('/')[3] ?? ''
  const page = sub === '' ? 'console' : (serverPages as readonly string[]).includes(sub) ? sub : null
  return (
    <ServerContext.Provider value={{ server, permissions, isOwner: q.data.meta.is_server_owner, reload: q.reload, base }}>
      <div className="mx-auto max-w-6xl">
        <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 md:mb-4">
          <Link to="/" aria-label={t('servers')} className="text-sm text-zinc-500 hover:text-zinc-300 max-sm:-ms-2 max-sm:flex max-sm:size-9 max-sm:items-center max-sm:justify-center max-sm:text-lg">
            <span className="sm:hidden" aria-hidden>
              ←
            </span>
            <span className="max-sm:hidden">{t('servers')}</span>
          </Link>
          <span className="text-zinc-600 max-sm:hidden">/</span>
          <h1 className="min-w-0 truncate text-lg font-semibold text-fg md:text-xl">{server.name}</h1>
          {server.is_suspended && <Badge tone="red">{t('status.suspended')}</Badge>}
          {server.is_installing && <Badge tone="amber">{t('status.installing')}</Badge>}
          {server.is_transferring && <Badge tone="amber">{t('status.transferring')}</Badge>}
          {server.is_node_under_maintenance && <Badge tone="amber">{t('status.maintenance')}</Badge>}
          <Slot name="server.header" {...slotProps} />
          {server.description && <p className="line-clamp-2 basis-full text-sm text-zinc-400 max-sm:-mt-1 max-sm:ps-10">{server.description}</p>}
        </div>
        <Slot name="server.tabs.before" {...slotProps} />
        <Tabs items={tabs.filter((x) => x.show).map((x) => ({ ...x, to: x.to ? `/server/${id}/${x.to}` : `/server/${id}` }))} />
        {page && <Slot name={`server.${page}.before` as 'server.console.before'} {...slotProps} />}
        <Outlet />
        {page && <Slot name={`server.${page}.after` as 'server.console.after'} {...slotProps} />}
      </div>
    </ServerContext.Provider>
  )
}
