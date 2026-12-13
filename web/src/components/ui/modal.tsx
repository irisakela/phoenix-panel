import { useEffect, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { useScrollLock } from '../../lib/mobile'
import { Button, type Variant } from './buttons'
import { ErrorText } from './layout'

// Modals and confirmation buttons.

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
