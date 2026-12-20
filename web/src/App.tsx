import { lazy, Suspense } from 'react'
import { createBrowserRouter, RouterProvider } from 'react-router'
import { Loading } from './components/ui'
import { Layout } from './components/Layout'
import { Dashboard } from './pages/Dashboard'
import { ForgotPassword } from './pages/ForgotPassword'
import { Login } from './pages/Login'
import { NotFound } from './pages/NotFound'
import { ResetPassword } from './pages/ResetPassword'
import { ExtensionPage } from './extensions/Slot'
import { useThemeSync } from './lib/theme'

// Areas load on demand so the first page stays small.
const AccountActivity = lazy(() => import('./pages/account/Account').then((m) => ({ default: m.AccountActivity })))
const AccountLayout = lazy(() => import('./pages/account/Account').then((m) => ({ default: m.AccountLayout })))
const AccountOverview = lazy(() => import('./pages/account/Account').then((m) => ({ default: m.AccountOverview })))
const ApiKeys = lazy(() => import('./pages/account/Account').then((m) => ({ default: m.ApiKeys })))
const SshKeys = lazy(() => import('./pages/account/Account').then((m) => ({ default: m.SshKeys })))
const AdminLayout = lazy(() => import('./pages/admin/common').then((m) => ({ default: m.AdminLayout })))
const AdminLocations = lazy(() => import('./pages/admin/Locations').then((m) => ({ default: m.AdminLocations })))
const AdminNests = lazy(() => import('./pages/admin/Nests').then((m) => ({ default: m.AdminNests })))
const AdminNodes = lazy(() => import('./pages/admin/Nodes').then((m) => ({ default: m.AdminNodes })))
const AdminNodeView = lazy(() => import('./pages/admin/Nodes').then((m) => ({ default: m.AdminNodeView })))
const AdminInfrastructure = lazy(() => import('./pages/admin/Infrastructure').then((m) => ({ default: m.AdminInfrastructure })))
const AdminUpdates = lazy(() => import('./pages/admin/Updates').then((m) => ({ default: m.AdminUpdates })))
const AdminSetup = lazy(() => import('./pages/admin/Setup').then((m) => ({ default: m.AdminSetup })))
const AdminOverview = lazy(() => import('./pages/admin/Overview').then((m) => ({ default: m.AdminOverview })))
const AdminServers = lazy(() => import('./pages/admin/Servers').then((m) => ({ default: m.AdminServers })))
const AdminServerView = lazy(() => import('./pages/admin/Servers').then((m) => ({ default: m.AdminServerView })))
const AdminApiKeys = lazy(() => import('./pages/admin/ApiKeys').then((m) => ({ default: m.AdminApiKeys })))
const AdminDatabases = lazy(() => import('./pages/admin/Databases').then((m) => ({ default: m.AdminDatabases })))
const AdminEggCatalog = lazy(() => import('./pages/admin/EggCatalog').then((m) => ({ default: m.AdminEggCatalog })))
const AdminEggView = lazy(() => import('./pages/admin/Eggs').then((m) => ({ default: m.AdminEggView })))
const AdminMounts = lazy(() => import('./pages/admin/Mounts').then((m) => ({ default: m.AdminMounts })))
const AdminMountView = lazy(() => import('./pages/admin/Mounts').then((m) => ({ default: m.AdminMountView })))
const AdminSettings = lazy(() => import('./pages/admin/Settings').then((m) => ({ default: m.AdminSettings })))
const AdminExtensions = lazy(() => import('./pages/admin/Extensions').then((m) => ({ default: m.AdminExtensions })))
const AdminExtensionView = lazy(() => import('./pages/admin/Extensions').then((m) => ({ default: m.AdminExtensionView })))
const AdminDomains = lazy(() => import('./pages/admin/Domains').then((m) => ({ default: m.AdminDomains })))
const AdminZoneRecords = lazy(() => import('./pages/admin/Domains').then((m) => ({ default: m.AdminZoneRecords })))
const AccountDomains = lazy(() => import('./pages/account/Domains').then((m) => ({ default: m.AccountDomains })))
const AccountZoneRecords = lazy(() => import('./pages/account/Domains').then((m) => ({ default: m.AccountZoneRecords })))
const AdminUsers = lazy(() => import('./pages/admin/Users').then((m) => ({ default: m.AdminUsers })))
const Alerts = lazy(() => import('./pages/server/Alerts').then((m) => ({ default: m.Alerts })))
const Graphs = lazy(() => import('./pages/server/Graphs').then((m) => ({ default: m.Graphs })))
const Activity = lazy(() => import('./pages/server/Activity').then((m) => ({ default: m.Activity })))
const Backups = lazy(() => import('./pages/server/Backups').then((m) => ({ default: m.Backups })))
const Console = lazy(() => import('./pages/server/Console').then((m) => ({ default: m.Console })))
const Domains = lazy(() => import('./pages/server/Domains').then((m) => ({ default: m.Domains })))
const Databases = lazy(() => import('./pages/server/Databases').then((m) => ({ default: m.Databases })))
const FileEdit = lazy(() => import('./pages/server/FileEdit').then((m) => ({ default: m.FileEdit })))
const FileNew = lazy(() => import('./pages/server/FileEdit').then((m) => ({ default: m.FileNew })))
const Files = lazy(() => import('./pages/server/Files').then((m) => ({ default: m.Files })))
const Network = lazy(() => import('./pages/server/Network').then((m) => ({ default: m.Network })))
const Schedules = lazy(() => import('./pages/server/Schedules').then((m) => ({ default: m.Schedules })))
const ScheduleView = lazy(() => import('./pages/server/Schedules').then((m) => ({ default: m.ScheduleView })))
const ServerLayout = lazy(() => import('./pages/server/ServerLayout').then((m) => ({ default: m.ServerLayout })))
const Settings = lazy(() => import('./pages/server/Settings').then((m) => ({ default: m.Settings })))
const Split = lazy(() => import('./pages/server/Split').then((m) => ({ default: m.Split })))
const Mods = lazy(() => import('./pages/server/Mods').then((m) => ({ default: m.Mods })))
const Players = lazy(() => import('./pages/server/Players').then((m) => ({ default: m.Players })))
const Version = lazy(() => import('./pages/server/Version').then((m) => ({ default: m.Version })))
const Startup = lazy(() => import('./pages/server/Startup').then((m) => ({ default: m.Startup })))
const Users = lazy(() => import('./pages/server/Users').then((m) => ({ default: m.Users })))

const router = createBrowserRouter([
  { path: '/auth/login', element: <Login /> },
  { path: '/auth/password', element: <ForgotPassword /> },
  { path: '/auth/password/reset/:token', element: <ResetPassword /> },
  { path: '/auth/*', element: <Login /> },
  {
    element: <Layout />,
    children: [
      { index: true, element: <Dashboard /> },
      {
        path: 'server/:id',
        element: <ServerLayout />,
        children: [
          { index: true, element: <Console /> },
          { path: 'files', element: <Files /> },
          { path: 'files/edit', element: <FileEdit /> },
          { path: 'files/new', element: <FileNew /> },
          { path: 'databases', element: <Databases /> },
          { path: 'schedules', element: <Schedules /> },
          { path: 'schedules/:scheduleId', element: <ScheduleView /> },
          { path: 'users', element: <Users /> },
          { path: 'backups', element: <Backups /> },
          { path: 'network', element: <Network /> },
          { path: 'domains', element: <Domains /> },
          { path: 'startup', element: <Startup /> },
          { path: 'settings', element: <Settings /> },
          { path: 'split', element: <Split /> },
          { path: 'graphs', element: <Graphs /> },
          { path: 'alerts', element: <Alerts /> },
          { path: 'version', element: <Version /> },
          { path: 'mods', element: <Mods /> },
          { path: 'players', element: <Players /> },
          { path: 'activity', element: <Activity /> },
          { path: 'ext/:ext/*', element: <ExtensionPage area="server" /> },
        ],
      },
      {
        path: 'account',
        element: <AccountLayout />,
        children: [
          { index: true, element: <AccountOverview /> },
          { path: 'api', element: <ApiKeys /> },
          { path: 'ssh', element: <SshKeys /> },
          { path: 'domains', element: <AccountDomains /> },
          { path: 'domains/:zoneId', element: <AccountZoneRecords /> },
          { path: 'activity', element: <AccountActivity /> },
          { path: 'ext/:ext/*', element: <ExtensionPage area="account" /> },
        ],
      },
      {
        path: 'admin',
        element: <AdminLayout />,
        children: [
          { index: true, element: <AdminOverview /> },
          { path: 'servers', element: <AdminServers /> },
          { path: 'servers/:serverId', element: <AdminServerView /> },
          { path: 'users', element: <AdminUsers /> },
          { path: 'nodes', element: <AdminNodes /> },
          { path: 'nodes/:nodeId', element: <AdminNodeView /> },
          { path: 'infrastructure', element: <AdminInfrastructure /> },
          { path: 'locations', element: <AdminLocations /> },
          { path: 'nests', element: <AdminNests /> },
          { path: 'eggs/catalog', element: <AdminEggCatalog /> },
          { path: 'eggs/:eggId', element: <AdminEggView /> },
          { path: 'databases', element: <AdminDatabases /> },
          { path: 'mounts', element: <AdminMounts /> },
          { path: 'mounts/:mountId', element: <AdminMountView /> },
          { path: 'domains', element: <AdminDomains /> },
          { path: 'domains/:zoneId', element: <AdminZoneRecords /> },
          { path: 'api', element: <AdminApiKeys /> },
          { path: 'settings', element: <AdminSettings /> },
          { path: 'extensions', element: <AdminExtensions /> },
          { path: 'extensions/:extensionId', element: <AdminExtensionView /> },
          { path: 'updates', element: <AdminUpdates /> },
          { path: 'setup', element: <AdminSetup /> },
        ],
      },
      { path: 'ext/:ext/*', element: <ExtensionPage area="dashboard" /> },
      { path: '*', element: <NotFound /> },
    ],
  },
])

export default function App() {
  useThemeSync()
  return (
    <Suspense fallback={<Loading />}>
      <RouterProvider router={router} />
    </Suspense>
  )
}
