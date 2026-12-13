import { type ButtonHTMLAttributes } from 'react'
import { useTranslation } from 'react-i18next'

// Buttons and loading spinners.

export const inputCls =
  'w-full rounded-xl border border-tint/10 bg-ink-800 px-3.5 py-2 text-sm text-zinc-100 outline-none transition-colors placeholder:text-zinc-500 focus:border-ember-500 disabled:opacity-60 max-md:py-2.5 max-md:text-base'

export type Variant = 'primary' | 'secondary' | 'danger' | 'ghost'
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
