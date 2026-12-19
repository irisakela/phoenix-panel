import { Suspense, useEffect, useState } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router'
import { useTranslation } from 'react-i18next'
import { HealthBadge } from './HealthBadge'
import { LanguageSwitcher } from './LanguageSwitcher'
import { ThemeSwitcher } from './ThemeSwitcher'
import { Logo } from './Logo'
import { Footer } from './Footer'
import { logout } from '../lib/auth'
import { UserProvider, useUser } from '../lib/user'
import { useSite } from '../lib/site'
import { CloseButton, Loading } from './ui'
import { useScrollLock } from '../lib/mobile'
import { Slot } from '../extensions/Slot'
import { Sensitive } from '../lib/privacy'
import { extensionPath, useExtensionRoutes } from '../extensions/registry'

const linkClass = ({ isActive }: { isActive: boolean }) =>
  `flex items-center gap-3 rounded-xl px-3 py-2 text-sm transition-colors max-md:min-h-11 max-md:text-[0.9375rem] ${
    isActive
      ? 'bg-tint/[0.06] text-fg shadow-[inset_2px_0_0] shadow-ember-500'
      : 'text-zinc-400 hover:bg-tint/[0.03] hover:text-zinc-200'
  }`

const icons = {
  dashboard: 'M3 12l9-9 9 9M5 10v10h14V10',
  account: 'M12 12a4 4 0 100-8 4 4 0 000 8zm-7 9a7 7 0 0114 0',
  admin: 'M12 3l8 4v5c0 5-3.5 8-8 9-4.5-1-8-4-8-9V7l8-4z',
  extension: 'M4 7h4V4h4v3h4v4h3v4h-3v5H4v-5h3v-4H4z',
  menu: 'M4 6h16M4 12h16M4 18h16',
}

function Icon({ d, className = 'size-4' }: { d: string; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round">
      <path d={d} />
    </svg>
  )
}

function Sidebar({ onNavigate, onClose }: { onNavigate?: () => void; onClose?: () => void }) {
  const { t } = useTranslation()
  const { user } = useUser()
  const extRoutes = useExtensionRoutes('dashboard').filter(({ route }) => route.name && (!route.adminOnly || user?.admin))
  return (
    <>
      <div className="flex items-center justify-between gap-2 px-2 py-3">
        <Logo />
        {onClose && <CloseButton onClick={onClose} />}
      </div>
      <Slot name="navigation.before" />
      <nav className="mt-6 flex flex-1 flex-col gap-1" onClick={onNavigate}>
        <NavLink to="/" end className={linkClass}>
          <Icon d={icons.dashboard} />
          {t('nav.dashboard')}
        </NavLink>
        <NavLink to="/account" className={linkClass}>
          <Icon d={icons.account} />
          {t('nav.account')}
        </NavLink>
        {user?.admin && (
          <NavLink to="/admin" className={linkClass}>
            <Icon d={icons.admin} />
            {t('nav.admin')}
          </NavLink>
        )}
        {extRoutes.map(({ ext, route }) => (
          <NavLink key={`${ext.identifier}/${route.path}`} to={extensionPath('', ext.identifier, route.path)} end={route.path.replace(/\/+/g, '') === ''} className={linkClass}>
            <Icon d={icons.extension} />
            {route.name}
          </NavLink>
        ))}
        <Slot name="navigation.items" />
      </nav>
      <Slot name="navigation.after" />
      <div className="flex flex-col gap-3 px-2">
        {user && (
          <div className="min-w-0 text-xs">
            <p className="truncate text-zinc-200">{user.username}</p>
            <p className="truncate text-zinc-500">
              <Sensitive value={user.email} kind="email" />
            </p>
          </div>
        )}
        <HealthBadge />
        <div className="flex flex-wrap items-center gap-2">
          <ThemeSwitcher />
          <LanguageSwitcher />
        </div>
        <button
          type="button"
          className="rounded-xl px-3 py-2 text-start text-sm text-zinc-400 max-md:min-h-11 transition-colors hover:bg-tint/[0.03] hover:text-zinc-200"
          onClick={() => void logout().finally(() => window.location.assign('/auth/login'))}
        >
          {t('nav.signOut')}
        </button>
      </div>
    </>
  )
}

function DemoBanner() {
  const { t } = useTranslation()
  const site = useSite()
  if (!site?.demo) return null
  return <div className="border-b border-ember-500/30 bg-ember-500/10 px-4 py-2 text-center text-xs text-zinc-200">{t('demoBanner')}</div>
}

const tabClass = ({ isActive }: { isActive: boolean }) =>
  `flex min-h-14 flex-1 flex-col items-center justify-center gap-1 text-[11px] font-medium transition-colors ${
    isActive ? 'text-ember-400' : 'text-zinc-500 active:text-zinc-200'
  }`

/** The phone-only bar along the bottom: main sections plus a button for the full menu. */
function BottomNav({ onMenu, menuOpen }: { onMenu: () => void; menuOpen: boolean }) {
  const { t } = useTranslation()
  const { user } = useUser()
  return (
    <nav
      aria-label={t('nav.menu')}
      className="fixed inset-x-0 bottom-0 z-30 flex border-t border-tint/[0.06] bg-ink-950/90 px-2 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden"
    >
      <NavLink to="/" end className={tabClass}>
        <Icon d={icons.dashboard} className="size-5" />
        {t('nav.servers')}
      </NavLink>
      <NavLink to="/account" className={tabClass}>
        <Icon d={icons.account} className="size-5" />
        {t('nav.account')}
      </NavLink>
      {user?.admin && (
        <NavLink to="/admin" className={tabClass}>
          <Icon d={icons.admin} className="size-5" />
          {t('nav.admin')}
        </NavLink>
      )}
      <button type="button" aria-expanded={menuOpen} onClick={onMenu} className={tabClass({ isActive: menuOpen })}>
        <Icon d={icons.menu} className="size-5" />
        {t('nav.more')}
      </button>
    </nav>
  )
}

export function Layout() {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const location = useLocation()
  // Any navigation closes the drawer.
  const [path, setPath] = useState(location.pathname)
  if (path !== location.pathname) {
    setPath(location.pathname)
    setOpen(false)
  }
  useScrollLock(open)
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open])
  return (
    <UserProvider>
      <div className="flex min-h-screen">
        <aside className="sticky top-0 hidden h-screen w-60 shrink-0 flex-col border-e border-tint/[0.06] bg-ink-950/60 p-4 md:flex">
          <Sidebar />
        </aside>
        {/* Phone drawer: always rendered so it can slide in and out. */}
        <div
          className={`fixed inset-0 z-40 bg-black/60 backdrop-blur-sm transition-opacity duration-200 md:hidden ${open ? 'opacity-100' : 'pointer-events-none opacity-0'}`}
          onClick={() => setOpen(false)}
          aria-hidden={!open}
          inert={!open}
        >
          <aside
            role="dialog"
            aria-modal
            aria-label={t('nav.menu')}
            className={`flex h-full w-[min(18rem,85vw)] flex-col overflow-y-auto border-e border-tint/[0.06] bg-ink-950 p-4 pt-[max(1rem,env(safe-area-inset-top))] pb-[max(1rem,env(safe-area-inset-bottom))] shadow-2xl transition-transform duration-200 ease-out rtl:ms-auto ${
              open ? 'translate-x-0' : '-translate-x-full rtl:translate-x-full'
            }`}
            onClick={(e) => e.stopPropagation()}
          >
            <Sidebar onNavigate={() => setOpen(false)} onClose={() => setOpen(false)} />
          </aside>
        </div>
        <div className="flex min-w-0 flex-1 flex-col">
          <DemoBanner />
          <header className="sticky top-0 z-30 flex items-center justify-between gap-3 border-b border-tint/[0.06] bg-ink-900/85 px-3 pt-[env(safe-area-inset-top)] backdrop-blur-xl md:hidden">
            <div className="py-2.5 ps-1">
              <Logo size={28} />
            </div>
            <button
              type="button"
              aria-label={t('nav.menu')}
              aria-expanded={open}
              className="flex size-11 items-center justify-center rounded-xl text-zinc-300 transition-colors hover:bg-tint/[0.05] active:bg-tint/[0.08]"
              onClick={() => setOpen(true)}
            >
              <Icon d={icons.menu} className="size-6" />
            </button>
          </header>
          <main
            key={location.pathname.split('/').slice(0, 3).join('/')}
            className="flex-1 px-4 pt-4 pb-4 md:px-10 md:py-8"
          >
            <Suspense fallback={<Loading />}>
              <Outlet />
            </Suspense>
          </main>
          {/* On phones the footer clears the bottom bar. */}
          <Footer className="border-t border-tint/[0.06] max-md:pb-[calc(5.5rem+env(safe-area-inset-bottom))]" />
        </div>
      </div>
      <BottomNav onMenu={() => setOpen((o) => !o)} menuOpen={open} />
    </UserProvider>
  )
}
