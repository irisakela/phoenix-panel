import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { NavLink, useLocation, useNavigate } from 'react-router'
import { useIsMobile, useScrollLock } from '../lib/mobile'

export const inputCls =
  'w-full rounded-xl border border-tint/10 bg-ink-800 px-3.5 py-2 text-sm text-zinc-100 outline-none transition-colors placeholder:text-zinc-500 focus:border-ember-500 disabled:opacity-60 max-md:py-2.5 max-md:text-base'

type Variant = 'primary' | 'secondary' | 'danger' | 'ghost'
const variants: Record<Variant, string> = {
  primary: 'phoenix-gradient text-white shadow-lg shadow-ember-500/20 hover:brightness-110',
  secondary: 'border border-tint/10 bg-tint/[0.04] text-zinc-200 hover:bg-tint/[0.08]',
  danger: 'border border-rose-500/30 bg-rose-500/10 text-rose-300 hover:bg-rose-500/20',
  ghost: 'text-zinc-400 hover:bg-tint/[0.05] hover:text-zinc-100',
}

export function Button({
  variant = 'secondary',
  size = 'md',
  busy,
  className = '',
  children,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: 'sm' | 'md'; busy?: boolean }) {
  return (
    <button
      type="button"
      {...props}
      disabled={props.disabled || busy}
      className={`inline-flex items-center justify-center gap-2 rounded-xl font-medium transition disabled:cursor-not-allowed disabled:opacity-50 ${
        // Bigger touch targets on phones.
        size === 'sm' ? 'px-2.5 py-1 text-xs max-md:min-h-9 max-md:px-3 max-md:text-sm' : 'px-4 py-2 text-sm max-md:min-h-11'
      } ${variants[variant]} ${className}`}
    >
      {busy && <Spinner small />}
      {children}
    </button>
  )
}

export function Spinner({ small }: { small?: boolean }) {
  return (
    <span
      className={`inline-block animate-spin rounded-full border-2 border-current border-t-transparent ${small ? 'size-3.5' : 'size-5'}`}
      aria-hidden
    />
  )
}

export function Loading() {
  const { t } = useTranslation()
  return (
    <div className="flex items-center justify-center gap-3 py-16 text-sm text-zinc-400">
      <Spinner /> {t('ui.loading')}
    </div>
  )
}

export function Field({ label, hint, error, children }: { label: string; hint?: ReactNode; error?: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1.5">
      <span className="text-xs font-medium tracking-wide text-zinc-400 uppercase">{label}</span>
      {children}
      {hint && !error && <span className="text-xs text-zinc-500">{hint}</span>}
      {error && <span className="text-xs text-rose-400">{error}</span>}
    </label>
  )
}

export function Input(props: InputHTMLAttributes<HTMLInputElement>) {
  return <input {...props} className={`${inputCls} ${props.className ?? ''}`} />
}

export function Textarea(props: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea {...props} className={`${inputCls} ${props.className ?? ''}`} />
}

export function Select(props: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...props} className={`${inputCls} ${props.className ?? ''}`} />
}

export function Toggle({ checked, onChange, label }: { checked: boolean; onChange: (v: boolean) => void; label: string }) {
  return (
    <label className="flex cursor-pointer items-center gap-3 text-sm text-zinc-300 max-md:min-h-11">
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className={`relative h-5 w-9 rounded-full transition-colors ${checked ? 'bg-ember-500' : 'bg-ink-600'}`}
      >
        <span className={`absolute top-0.5 size-4 rounded-full bg-white transition-all ${checked ? 'start-4.5' : 'start-0.5'}`} />
      </button>
      {label}
    </label>
  )
}

function Chevron({ open }: { open: boolean }) {
  return (
    <svg viewBox="0 0 24 24" className={`size-4 shrink-0 transition-transform ${open ? 'rotate-180' : ''}`} fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M6 9l6 6 6-6" />
    </svg>
  )
}

/**
 * A panel with an optional header. A collapsible card can be folded away on
 * phones (where it starts folded when collapsedOnMobile is set); it is always
 * open on larger screens.
 */
export function Card({
  title,
  actions,
  children,
  className = '',
  collapsible,
  collapsedOnMobile,
}: {
  title?: ReactNode
  actions?: ReactNode
  children: ReactNode
  className?: string
  collapsible?: boolean
  collapsedOnMobile?: boolean
}) {
  const mobile = useIsMobile()
  const [folded, setFolded] = useState(!!collapsedOnMobile)
  const canFold = !!collapsible && mobile && !!title
  const hidden = canFold && folded
  return (
    <section className={`glass rounded-2xl ${className}`}>
      {(title || actions) && (
        <header className={`flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 ${hidden ? '' : 'border-b border-tint/[0.06]'}`}>
          {canFold ? (
            <button
              type="button"
              aria-expanded={!folded}
              onClick={() => setFolded((f) => !f)}
              className="-my-2 flex min-h-11 flex-1 items-center justify-between gap-3 text-start text-sm font-medium text-fg"
            >
              {title}
              <Chevron open={!folded} />
            </button>
          ) : (
            <h2 className="text-sm font-medium text-fg">{title}</h2>
          )}
          {actions && !hidden && <div className="flex flex-wrap items-center gap-2 max-sm:w-full max-sm:[&>*]:flex-1">{actions}</div>}
        </header>
      )}
      {!hidden && <div className="p-5">{children}</div>}
    </section>
  )
}

export function PageHeader({ title, subtitle, actions }: { title: ReactNode; subtitle?: ReactNode; actions?: ReactNode }) {
  return (
    <header className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div className="min-w-0">
        <h1 className="truncate text-2xl font-semibold text-fg">{title}</h1>
        {subtitle && <p className="mt-1 text-sm text-zinc-400">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2 max-sm:w-full">{actions}</div>}
    </header>
  )
}

export function ErrorText({ children }: { children?: ReactNode }) {
  if (!children) return null
  return <p className="rounded-xl border border-rose-500/20 bg-rose-500/10 px-3.5 py-2.5 text-sm text-rose-300">{children}</p>
}

export function SuccessText({ children }: { children?: ReactNode }) {
  if (!children) return null
  return <p className="rounded-xl border border-emerald-500/20 bg-emerald-500/10 px-3.5 py-2.5 text-sm text-emerald-300">{children}</p>
}

export function Empty({ title, body, action }: { title: string; body?: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center px-6 py-12 text-center">
      <div className="phoenix-gradient size-10 rounded-2xl opacity-70" />
      <h3 className="mt-4 font-medium text-fg">{title}</h3>
      {body && <p className="mt-1 max-w-sm text-sm text-zinc-400">{body}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  )
}

export function Badge({ tone = 'zinc', children }: { tone?: 'zinc' | 'green' | 'amber' | 'red' | 'ember'; children: ReactNode }) {
  const tones = {
    zinc: 'bg-tint/[0.06] text-zinc-300',
    green: 'bg-emerald-500/15 text-emerald-300',
    amber: 'bg-amber-500/15 text-amber-300',
    red: 'bg-rose-500/15 text-rose-300',
    ember: 'bg-ember-500/15 text-ember-400',
  }
  return <span className={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${tones[tone]}`}>{children}</span>
}

/**
 * A data table. On phones each row turns into a card: the first labelled
 * column becomes the card's title, other columns show as labelled fields and
 * a trailing unlabelled column (row actions) goes along the bottom.
 */
export function Table({ head, children }: { head: ReactNode[]; children: ReactNode }) {
  const ref = useRef<HTMLTableElement>(null)
  const labels = head.map((h) => (typeof h === 'string' || typeof h === 'number' ? String(h) : ''))
  const key = labels.join('\u0000')
  useLayoutEffect(() => {
    const table = ref.current
    if (!table) return
    const names = key.split('\u0000')
    const label = () => {
      for (const row of Array.from(table.tBodies[0]?.rows ?? [])) {
        const cells = Array.from(row.cells)
        // A row that spans columns (an empty or loading row) stays as it is.
        if (cells.length !== names.length) continue
        const title = names.findIndex((n) => n !== '')
        cells.forEach((cell, i) => {
          const role = i === title ? 'title' : names[i] ? 'field' : i < title ? 'lead' : 'actions'
          if (cell.dataset.label !== names[i]) cell.dataset.label = names[i]
          if (cell.dataset.cell !== role) cell.dataset.cell = role
        })
      }
    }
    label()
    const obs = new MutationObserver(label)
    obs.observe(table, { childList: true, subtree: true })
    return () => obs.disconnect()
  }, [key])
  return (
    <div className="-mx-5 -my-5 overflow-x-auto">
      <table ref={ref} className="responsive-table w-full text-sm">
        <thead>
          <tr className="border-b border-tint/[0.06] text-start text-xs tracking-wide text-zinc-500 uppercase">
            {head.map((h, i) => (
              <th key={i} className="px-5 py-3 text-start font-medium">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-tint/[0.04]">{children}</tbody>
      </table>
    </div>
  )
}

export function Td({ children, className = '' }: { children?: ReactNode; className?: string }) {
  return <td className={`px-5 py-3 align-middle ${className}`}>{children}</td>
}

export function Modal({ open, title, onClose, children, wide }: { open: boolean; title: string; onClose: () => void; children: ReactNode; wide?: boolean }) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])
  useScrollLock(open)
  if (!open) return null
  return createPortal(
    // On phones a modal is a bottom sheet; on larger screens a centred dialog.
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/60 backdrop-blur-sm md:items-start md:overflow-y-auto md:p-4 md:pt-[10vh]"
      onMouseDown={onClose}
    >
      <div
        role="dialog"
        aria-modal
        aria-label={title}
        className={`sheet-in flex max-h-[92dvh] w-full flex-col rounded-t-3xl border border-tint/10 bg-ink-850 shadow-2xl md:max-h-none md:animate-none md:rounded-2xl ${wide ? 'md:max-w-3xl' : 'md:max-w-lg'}`}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div className="mx-auto mt-2.5 h-1 w-10 shrink-0 rounded-full bg-tint/15 md:hidden" aria-hidden />
        <header className="flex shrink-0 items-center justify-between gap-3 border-b border-tint/[0.06] px-5 py-3.5 max-md:py-2">
          <h2 className="min-w-0 truncate font-medium text-fg">{title}</h2>
          <CloseButton onClick={onClose} />
        </header>
        <div className="overflow-y-auto p-5 pb-[max(1.25rem,env(safe-area-inset-bottom))] md:overflow-visible">{children}</div>
      </div>
    </div>,
    document.body,
  )
}

export function CloseButton({ onClick }: { onClick: () => void }) {
  const { t } = useTranslation()
  return (
    <button
      type="button"
      className="-me-2 flex size-10 shrink-0 items-center justify-center rounded-xl text-zinc-500 transition-colors hover:bg-tint/[0.05] hover:text-zinc-200"
      onClick={onClick}
      aria-label={t('ui.close')}
    >
      <svg viewBox="0 0 24 24" className="size-5" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" aria-hidden>
        <path d="M6 6l12 12M18 6L6 18" />
      </svg>
    </button>
  )
}

/** A button that asks for confirmation in a modal before running. */
export function ConfirmButton({
  label,
  title,
  body,
  confirm,
  onConfirm,
  variant = 'danger',
  size = 'sm',
  disabled,
}: {
  label: ReactNode
  title: string
  body: ReactNode
  confirm?: string
  onConfirm: () => Promise<unknown>
  variant?: Variant
  size?: 'sm' | 'md'
  disabled?: boolean
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  return (
    <>
      <Button variant={variant} size={size} disabled={disabled} onClick={() => setOpen(true)}>
        {label}
      </Button>
      <Modal open={open} title={title} onClose={() => setOpen(false)}>
        <div className="space-y-4">
          <div className="text-sm text-zinc-300">{body}</div>
          <ErrorText>{error}</ErrorText>
          <div className="flex justify-end gap-2 max-sm:[&>*]:flex-1">
            <Button variant="ghost" onClick={() => setOpen(false)}>
              {t('ui.cancel')}
            </Button>
            <Button
              variant={variant === 'danger' ? 'danger' : 'primary'}
              busy={busy}
              onClick={async () => {
                setBusy(true)
                setError(undefined)
                try {
                  await onConfirm()
                  setOpen(false)
                } catch (e) {
                  setError(e instanceof Error ? e.message : String(e))
                } finally {
                  setBusy(false)
                }
              }}
            >
              {confirm ?? t('ui.confirm')}
            </Button>
          </div>
        </div>
      </Modal>
    </>
  )
}

type TabItem = { to: string; label: string; end?: boolean }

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

export function Pager({ page, pages, onPage }: { page: number; pages: number; onPage: (p: number) => void }) {
  const { t } = useTranslation()
  if (pages <= 1) return null
  return (
    <div className="mt-4 flex items-center justify-between gap-2 text-sm text-zinc-400 sm:justify-end">
      <Button size="sm" disabled={page <= 1} onClick={() => onPage(page - 1)}>
        {t('ui.previous')}
      </Button>
      <span className="tabular-nums">{t('ui.pageOf', { page, pages })}</span>
      <Button size="sm" disabled={page >= pages} onClick={() => onPage(page + 1)}>
        {t('ui.next')}
      </Button>
    </div>
  )
}

export function Copyable({ value }: { value: string }) {
  const [done, setDone] = useState(false)
  return (
    <button
      type="button"
      title={value}
      onClick={() => void navigator.clipboard?.writeText(value).then(() => (setDone(true), setTimeout(() => setDone(false), 1200)))}
      className="font-mono text-xs text-zinc-300 hover:text-fg"
    >
      {done ? '✓' : value}
    </button>
  )
}

export function Meter({ value, max, label }: { value: number; max: number; label: string }) {
  const pct = max > 0 ? Math.min(100, (value / max) * 100) : 0
  return (
    <div>
      <div className="flex justify-between text-xs text-zinc-400">
        <span>{label}</span>
        <span className="tabular-nums">{max > 0 ? `${pct.toFixed(0)}%` : ''}</span>
      </div>
      <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-tint/[0.06]">
        <div className={`h-full rounded-full ${pct > 90 ? 'bg-rose-500' : 'phoenix-gradient'}`} style={{ width: `${max > 0 ? pct : 0}%` }} />
      </div>
    </div>
  )
}
