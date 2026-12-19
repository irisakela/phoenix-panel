import { useTranslation } from 'react-i18next'
import { Navigate, Outlet } from 'react-router'
import { Loading, PageHeader, Tabs } from '../../components/ui'
import { useUser } from '../../lib/user'

export const A = '/api/application'
/** Phoenix's own admin endpoints (settings, database hosts, mounts, eggs, API keys). */
export const P = '/api/phoenix/admin'

export function AdminLayout() {
  const { t } = useTranslation('admin')
  const { t: td } = useTranslation('domains')
  const { t: ti } = useTranslation('infra')
  const { user } = useUser()
  if (!user) return <Loading />
  if (!user.admin) return <Navigate to="/" replace />
  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader title={t('title')} subtitle={t('subtitle')} />
      <Tabs
        items={[
          { to: '/admin', label: t('tabs.overview'), end: true },
          { to: '/admin/servers', label: t('tabs.servers') },
          { to: '/admin/users', label: t('tabs.users') },
          { to: '/admin/nodes', label: t('tabs.nodes') },
          { to: '/admin/infrastructure', label: ti('tab') },
          { to: '/admin/locations', label: t('tabs.locations') },
          { to: '/admin/nests', label: t('tabs.nests') },
          { to: '/admin/databases', label: t('tabs.databases') },
          { to: '/admin/mounts', label: t('tabs.mounts') },
          { to: '/admin/domains', label: td('tabs.admin') },
          { to: '/admin/api', label: t('tabs.api') },
          { to: '/admin/extensions', label: t('tabs.extensions') },
          { to: '/admin/updates', label: t('tabs.updates') },
          { to: '/admin/settings', label: t('tabs.settings') },
        ]}
      />
      <Outlet />
    </div>
  )
}

/** Turns "" into undefined and numeric strings into numbers for API bodies. */
export function num(v: string): number | undefined {
  return v === '' ? undefined : Number(v)
}

export interface Location {
  id: number
  short: string
  long: string | null
}

export interface Node {
  id: number
  uuid: string
  public: boolean
  name: string
  description: string | null
  location_id: number
  fqdn: string
  scheme: string
  behind_proxy: boolean
  maintenance_mode: boolean
  memory: number
  memory_overallocate: number
  disk: number
  disk_overallocate: number
  upload_size: number
  daemon_listen: number
  daemon_sftp: number
  daemon_base: string
  allocated_resources?: { memory: number; disk: number }
}

export interface User {
  id: number
  external_id: string | null
  uuid: string
  username: string
  email: string
  first_name: string
  last_name: string
  language: string
  root_admin: boolean
  '2fa': boolean
  created_at: string
}

export interface AdminServer {
  id: number
  external_id: string | null
  uuid: string
  identifier: string
  name: string
  description: string
  status: string | null
  suspended: boolean
  limits: { memory: number; swap: number; disk: number; io: number; cpu: number; threads: string | null; oom_disabled: boolean }
  feature_limits: { databases: number; allocations: number; backups: number }
  user: number
  node: number
  allocation: number
  nest: number
  egg: number
  container: { startup_command: string; image: string; installed: number; environment: Record<string, string> }
  created_at: string
}

export interface Egg {
  id: number
  uuid: string
  name: string
  nest: number
  author: string
  description: string | null
  docker_image: string
  docker_images: Record<string, string>
  startup: string
  relationships?: { variables?: { data: { attributes: { env_variable: string; name: string; default_value: string; description: string; rules: string } }[] } }
}

export interface Nest {
  id: number
  uuid: string
  author: string
  name: string
  description: string | null
}

/** Phoenix admin endpoints wrap results in { data }. */
export interface Data<T> {
  data: T
}

export interface DatabaseHost {
  id: number
  name: string
  host: string
  port: number
  username: string
  max_databases: number | null
  node: number | null
  node_name: string | null
  databases_count: number
}

export interface Mount {
  id: number
  uuid: string
  name: string
  description: string | null
  source: string
  target: string
  read_only: boolean
  user_mountable: boolean
  eggs_count?: number
  nodes_count?: number
  servers_count?: number
}

export interface EggVariable {
  id: number
  egg_id: number
  name: string
  description: string
  env_variable: string
  default_value: string
  user_viewable: boolean
  user_editable: boolean
  rules: string | null
}

/** An eggs row as /api/phoenix/admin/eggs/{id} returns it. */
export interface EggRow {
  id: number
  uuid: string
  nest: number
  author: string
  name: string
  description: string | null
  features: string[] | null
  file_denylist: string[] | null
  update_url: string | null
  config_files: string | null
  config_startup: string | null
  config_logs: string | null
  config_stop: string | null
  config_from: number | null
  startup: string | null
  script_container: string
  copy_script_from: number | null
  script_entry: string
  script_is_privileged: boolean
  script_install: string | null
  force_outgoing_ip: boolean
}
