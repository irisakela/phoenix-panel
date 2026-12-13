import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { NavLink, useLocation, useNavigate } from 'react-router'
import { useScrollLock } from '../../lib/mobile'
import { CloseButton } from './modal'

// Page tabs: a row of links on desktop, a menu on phones.

export type TabItem = { to: string; label: string; end?: boolean }

function activeTab(items: TabItem[], path: string) {
  const p = path.replace(/\/+$/, '')
  return items
    .filter((i) => (i.end ? p === i.to : p === i.to || p.startsWith(`${i.to}/`)))
    .sort((a, b) => b.to.length - a.to.length)[0]
}

/**
 * Section navigation. Phones get a full-width button naming the current
 * section that opens a sheet with every section; larger screens get a row of
 * tabs.
 */
export function Tabs({ items }: { items: TabItem[] }) {
  return (
    <>
      <MobileTabs items={items} />
      <DesktopTabs items={items} />
    </>
  )
}

function MobileTabs({ items }: { items: TabItem[] }) {
  const { t } = useTranslation()
  const location = useLocation()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const current = activeTab(items, location.pathname)
  useScrollLock(open)
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open])
  const strip = useRef<HTMLDivElement>(null)
  // Keep the current section's tab in view, as the strip scrolls sideways.
  useEffect(() => {
    const el = strip.current?.querySelector<HTMLElement>('[aria-current="page"]')
    if (el && strip.current) strip.current.scrollLeft = el.offsetLeft - strip.current.clientWidth / 2 + el.offsetWidth / 2
  }, [current?.to])
  return (
    // Phones get Pterodactyl's sideways-scrolling row of section tabs, plus a
    // button that opens every section in a sheet.
    <div className="-mx-4 mb-3 flex items-stretch border-b border-tint/[0.06] md:hidden">
      <div ref={strip} className="flex min-w-0 flex-1 overflow-x-auto px-2 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        {items.map((i) => (
          <NavLink
            key={i.to}
            to={i.to}
            end={i.end}
            aria-current={i === current ? 'page' : undefined}
            className={`-mb-px flex min-h-11 shrink-0 items-center border-b-2 px-3 text-sm whitespace-nowrap transition-colors ${
              i === current ? 'border-ember-500 font-medium text-fg' : 'border-transparent text-zinc-400 active:text-zinc-200'
            }`}
          >
            {i.label}
          </NavLink>
        ))}
      </div>
      <button
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={`${t('nav.sections')}: ${current?.label ?? items[0]?.label ?? ''}`}
        onClick={() => setOpen(true)}
        className="flex w-12 shrink-0 items-center justify-center border-s border-tint/[0.06] text-zinc-400 active:text-fg"
      >
        <svg viewBox="0 0 24 24" className="size-5" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
          <path d="M4 5h6v6H4zM14 5h6v6h-6zM4 15h6v4H4zM14 15h6v4h-6z" />
        </svg>
      </button>
      {open &&
        createPortal(
          <div className="fixed inset-0 z-50 flex items-end bg-black/60 backdrop-blur-sm md:hidden" onClick={() => setOpen(false)}>
            <div
              role="dialog"
              aria-modal
              aria-label={t('nav.sections')}
              className="sheet-in max-h-[85dvh] w-full overflow-y-auto rounded-t-3xl border border-tint/10 bg-ink-850 px-4 pt-2.5 pb-[max(1rem,env(safe-area-inset-bottom))] shadow-2xl"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="mx-auto h-1 w-10 rounded-full bg-tint/15" aria-hidden />
              <div className="flex items-center justify-between py-2">
                <h2 className="font-medium text-fg">{t('nav.sections')}</h2>
                <CloseButton onClick={() => setOpen(false)} />
              </div>
              <div className="grid grid-cols-2 gap-2">
                {items.map((i) => {
                  const active = i === current
                  return (
                    <button
                      key={i.to}
                      type="button"
                      onClick={() => (setOpen(false), navigate(i.to))}
                      aria-current={active ? 'page' : undefined}
                      className={`min-h-12 rounded-xl border px-3 text-start text-sm transition-colors ${
                        active ? 'border-ember-500/60 bg-ember-500/10 text-fg' : 'border-tint/[0.06] bg-tint/[0.03] text-zinc-300 active:bg-tint/[0.08]'
                      }`}
                    >
                      {i.label}
                    </button>
                  )
                })}
              </div>
            </div>
          </div>,
          document.body,
        )}
    </div>
  )
}

function DesktopTabs({ items }: { items: TabItem[] }) {
  return (
    <nav className="mb-6 hidden gap-1 overflow-x-auto border-b border-tint/[0.06] md:flex">
      {items.map((i) => (
        <NavLink
          key={i.to}
          to={i.to}
          end={i.end}
          className={({ isActive }) =>
            `-mb-px border-b-2 px-3 py-2.5 text-sm whitespace-nowrap transition-colors ${
              isActive ? 'border-ember-500 text-fg' : 'border-transparent text-zinc-400 hover:text-zinc-200'
            }`
          }
        >
          {i.label}
        </NavLink>
      ))}
    </nav>
  )
}
