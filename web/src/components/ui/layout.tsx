import { useState, type ReactNode } from 'react'
import { useIsMobile } from '../../lib/mobile'

// Cards, headers, messages and badges.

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
