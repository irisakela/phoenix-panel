import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from './buttons'

// Pagination, copyable values and meters.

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
