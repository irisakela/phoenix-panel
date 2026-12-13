import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'

export function NotFound() {
  const { t } = useTranslation()
  return (
    <div className="flex min-h-[60vh] flex-col items-center justify-center text-center">
      <p className="phoenix-gradient bg-clip-text text-6xl font-bold text-transparent">404</p>
      <h1 className="mt-4 text-xl font-semibold text-fg">{t('errors.notFoundTitle')}</h1>
      <p className="mt-1 text-sm text-zinc-400">{t('errors.notFoundBody')}</p>
      <Link to="/" className="mt-6 text-sm text-ember-400 hover:text-ember-500">
        {t('errors.backHome')}
      </Link>
    </div>
  )
}
