import { useTranslation } from 'react-i18next'
import { nativeName, supportedLanguages } from '../i18n'

export function LanguageSwitcher() {
  const { t, i18n } = useTranslation()
  if (supportedLanguages.length < 2) return null
  return (
    <label className="flex items-center gap-2 text-sm text-zinc-400">
      <span className="sr-only">{t('language.label')}</span>
      <select
        className="rounded-lg border border-tint/10 bg-ink-800 px-2 py-1 text-zinc-200 outline-none focus:border-ember-500"
        value={i18n.resolvedLanguage}
        onChange={(e) => void i18n.changeLanguage(e.target.value)}
      >
        {supportedLanguages.map((code) => (
          <option key={code} value={code}>
            {nativeName(code)}
          </option>
        ))}
      </select>
    </label>
  )
}
