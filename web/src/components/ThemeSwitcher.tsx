import { useTranslation } from 'react-i18next'
import { modes, setMode, useMode, type Mode } from '../lib/theme'

const icons: Record<Mode, string> = {
  dark: 'M21 12.8A9 9 0 1111.2 3a7 7 0 009.8 9.8z',
  light: 'M12 17a5 5 0 100-10 5 5 0 000 10zM12 1v2M12 21v2M4.2 4.2l1.4 1.4M18.4 18.4l1.4 1.4M1 12h2M21 12h2M4.2 19.8l1.4-1.4M18.4 5.6l1.4-1.4',
  system: 'M3 4h18v12H3zM8 20h8M12 16v4',
}

/** Light, dark or follow the device. The choice is kept on this device. */
export function ThemeSwitcher({ labels = false }: { labels?: boolean }) {
  const { t } = useTranslation()
  const mode = useMode()
  return (
    <div role="radiogroup" aria-label={t('theme.label')} className="inline-flex gap-0.5 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-0.5">
      {modes.map((m) => (
        <button
          key={m}
          type="button"
          role="radio"
          aria-checked={mode === m}
          title={t(`theme.${m}`)}
          onClick={() => setMode(m)}
          className={`flex min-h-8 items-center justify-center gap-1.5 rounded-lg px-2 text-xs font-medium transition-colors max-md:min-h-10 ${
            labels ? 'flex-1 px-3' : 'w-8 max-md:w-10'
          } ${mode === m ? 'bg-tint/[0.08] text-fg' : 'text-zinc-500 hover:text-zinc-200'}`}
        >
          <svg viewBox="0 0 24 24" className="size-4 shrink-0" aria-hidden fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round">
            <path d={icons[m]} />
          </svg>
          {labels ? t(`theme.${m}`) : <span className="sr-only">{t(`theme.${m}`)}</span>}
        </button>
      ))}
    </div>
  )
}
