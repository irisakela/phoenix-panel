import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { Button, ErrorText, Field, Input, Modal } from '../../components/ui'
import { useAction } from '../../lib/api'

// The file manager's row menu and its name and confirmation dialogs.

export const paths = {
  folder: 'M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v8a2 2 0 01-2 2H5a2 2 0 01-2-2V7z',
  file: 'M14 3H7a2 2 0 00-2 2v14a2 2 0 002 2h10a2 2 0 002-2V8l-5-5zM14 3v5h5',
  text: 'M14 3H7a2 2 0 00-2 2v14a2 2 0 002 2h10a2 2 0 002-2V8l-5-5zM14 3v5h5M9 13h6M9 17h4',
  archive: 'M4 7h16v12a2 2 0 01-2 2H6a2 2 0 01-2-2V7zM3 3h18v4H3zM10 11h4',
  link: 'M10 14a4 4 0 005.66 0l3-3a4 4 0 00-5.66-5.66l-1 1M14 10a4 4 0 00-5.66 0l-3 3a4 4 0 005.66 5.66l1-1',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  upload: 'M12 16V4m0 0l-4 4m4-4l4 4M4 16v2a2 2 0 002 2h12a2 2 0 002-2v-2',
}

export function Glyph({ d, className = 'size-4' }: { d: string; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={d} />
    </svg>
  )
}

export type MenuItem = { label: string; onClick: () => void; danger?: boolean }

/** The "⋯" button at the end of a file row and its menu. */
export function RowMenu({ label, items }: { label: string; items: (MenuItem | false)[] }) {
  const [open, setOpen] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ top: number; right: number }>()
  const list = items.filter(Boolean) as MenuItem[]

  useLayoutEffect(() => {
    if (!open || !button.current) return
    const r = button.current.getBoundingClientRect()
    const height = menu.current?.offsetHeight ?? 0
    // Open upwards when there is no room below.
    const below = r.bottom + 4
    const top = below + height > window.innerHeight - 80 && r.top - height - 4 > 8 ? r.top - height - 4 : below
    setPos({ top, right: Math.max(8, window.innerWidth - r.right) })
  }, [open])
  useEffect(() => {
    if (!open) return
    const close = (e: Event) => {
      if (e instanceof KeyboardEvent && e.key !== 'Escape') return
      if (e.target instanceof Node && (menu.current?.contains(e.target) || button.current?.contains(e.target))) return
      setOpen(false)
    }
    window.addEventListener('mousedown', close)
    window.addEventListener('touchstart', close)
    window.addEventListener('keydown', close)
    window.addEventListener('scroll', close, true)
    return () => {
      window.removeEventListener('mousedown', close)
      window.removeEventListener('touchstart', close)
      window.removeEventListener('keydown', close)
      window.removeEventListener('scroll', close, true)
    }
  }, [open])
  if (list.length === 0) return <span className="size-9 shrink-0" />
  return (
    <>
      <button
        ref={button}
        type="button"
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className={`flex size-9 shrink-0 items-center justify-center rounded-lg text-zinc-400 transition-colors hover:bg-tint/[0.06] hover:text-fg max-md:size-11 ${open ? 'bg-tint/[0.06] text-fg' : ''}`}
      >
        <Glyph d={paths.more} className="size-5" />
      </button>
      {open &&
        createPortal(
          <div
            ref={menu}
            role="menu"
            style={{ top: pos?.top ?? -9999, right: pos?.right ?? 0 }}
            className="fixed z-50 min-w-44 overflow-hidden rounded-xl border border-tint/10 bg-ink-850 py-1 shadow-2xl"
          >
            {list.map((i) => (
              <MenuButton key={i.label} danger={i.danger} onClick={() => (setOpen(false), i.onClick())}>
                {i.label}
              </MenuButton>
            ))}
          </div>,
          document.body,
        )}
    </>
  )
}

export function MenuButton({ danger, onClick, children }: { danger?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      role="menuitem"
      onClick={onClick}
      className={`block w-full px-4 py-2 text-start text-sm transition-colors max-md:py-3 ${
        danger ? 'text-rose-300 hover:bg-rose-500/15' : 'text-zinc-200 hover:bg-tint/[0.06]'
      }`}
    >
      {children}
    </button>
  )
}

export function NameModal({
  open,
  title,
  label,
  hint,
  initial,
  onClose,
  onSubmit,
}: {
  open: boolean
  title: string
  label: string
  hint?: string
  initial: string
  onClose: () => void
  onSubmit: (v: string) => Promise<unknown>
}) {
  const { t } = useTranslation('server')
  const [value, setValue] = useState(initial)
  const [shownFor, setShownFor] = useState<string>()
  const a = useAction()
  const k = open ? initial : undefined
  if (shownFor !== k) {
    setShownFor(k)
    setValue(initial)
  }
  return (
    <Modal open={open} title={title} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          if (value.trim() && (await a.run(() => onSubmit(value.trim())))) onClose()
        }}
      >
        <Field label={label} hint={hint}>
          <Input autoFocus value={value} onChange={(e) => setValue(e.target.value)} autoCapitalize="off" autoCorrect="off" spellCheck={false} />
        </Field>
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy} disabled={!value.trim()}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export function ConfirmModal({ open, title, body, onClose, onConfirm }: { open: boolean; title: string; body: string; onClose: () => void; onConfirm: () => Promise<unknown> }) {
  const { t } = useTranslation()
  const a = useAction()
  return (
    <Modal open={open} title={title} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-zinc-300">{body}</p>
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end gap-2 max-sm:[&>*]:flex-1">
          <Button variant="ghost" onClick={onClose}>
            {t('ui.cancel')}
          </Button>
          <Button variant="danger" busy={a.busy} onClick={async () => (await a.run(onConfirm)) && onClose()}>
            {t('files.delete', { ns: 'server' })}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
