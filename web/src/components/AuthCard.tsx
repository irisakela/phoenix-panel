import type { ReactNode } from 'react'
import { LanguageSwitcher } from './LanguageSwitcher'
import { ThemeSwitcher } from './ThemeSwitcher'
import { Logo } from './Logo'
import { Footer } from './Footer'
import { Slot } from '../extensions/Slot'

export const inputClass =
  'w-full rounded-xl border border-tint/10 bg-ink-800/80 px-3.5 py-2.5 text-sm text-fg placeholder-zinc-500 outline-none transition focus:border-ember-500 focus:ring-4 focus:ring-ember-500/15'

export const buttonClass =
  'phoenix-gradient mt-2 rounded-xl px-4 py-2.5 text-sm font-semibold text-white shadow-lg shadow-ember-500/25 transition hover:brightness-110 active:scale-[0.99] disabled:cursor-not-allowed disabled:opacity-60'

export function AuthCard({ title, subtitle, children }: { title: string; subtitle?: string; children: ReactNode }) {
  return (
    <div className="relative flex min-h-screen flex-col items-center overflow-hidden px-4">
      <div className="phoenix-gradient pointer-events-none absolute -top-40 left-1/2 size-[36rem] -translate-x-1/2 rounded-full opacity-20 blur-3xl" />
      <div className="relative my-auto flex w-full max-w-sm flex-col gap-4 pt-12 pb-6">
        <Slot name="auth.before" />
        <div className="glass relative w-full rounded-3xl p-8 shadow-2xl shadow-black/40 light:shadow-black/[0.06]">
          <Logo size={36} />
          <h1 className="mt-6 text-xl font-semibold text-fg">{title}</h1>
          {subtitle && <p className="mt-1 text-sm text-zinc-400">{subtitle}</p>}
          {children}
        </div>
        <Slot name="auth.after" />
      </div>
      <div className="relative flex flex-col items-center gap-1 pb-[env(safe-area-inset-bottom)]">
        <div className="flex items-center gap-3">
          <ThemeSwitcher />
          <LanguageSwitcher />
        </div>
        <Footer className="py-3" />
      </div>
    </div>
  )
}

export function FormMessage({ kind, children }: { kind: 'error' | 'success'; children: ReactNode }) {
  const tone =
    kind === 'error' ? 'border-red-500/30 bg-red-500/10 text-red-200' : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
  return (
    <p role={kind === 'error' ? 'alert' : 'status'} className={`rounded-xl border p-3 text-xs ${tone}`}>
      {children}
    </p>
  )
}
