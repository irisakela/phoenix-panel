import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { AuthCard, buttonClass, FormMessage, inputClass } from '../components/AuthCard'
import { SsoIcon } from '../components/SsoIcon'
import { checkpoint, login, type LoginResult } from '../lib/auth'
import { isCancelled, passkeysSupported, signInWithPasskey } from '../lib/passkey'
import { recaptchaToken } from '../lib/recaptcha'
import { useSite } from '../lib/site'
import { ssoErrorKey } from '../lib/sso'

function finish(result: LoginResult) {
  if (result.complete) {
    // A full page load picks up the new session everywhere.
    window.location.assign(result.intended || '/')
  }
}

export function Login() {
  const { t } = useTranslation(['auth', 'common'])
  const site = useSite()
  const params = new URLSearchParams(window.location.search)
  const ssoError = ssoErrorKey(params.get('sso_error'))
  const [error, setError] = useState<string | undefined>(ssoError ? t(ssoError) : undefined)
  const [busy, setBusy] = useState(false)
  // A sign-in with Discord, Google or GitHub that needs 2FA comes back here
  // with the checkpoint token.
  const [token, setToken] = useState<string | undefined>(params.get('checkpoint') ?? undefined)
  const [recovery, setRecovery] = useState(false)

  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError(undefined)
    try {
      await fn()
    } catch (e) {
      setError(e instanceof Error ? e.message : t('common:errors.generic'))
    } finally {
      setBusy(false)
    }
  }

  const onLogin = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const form = new FormData(e.currentTarget)
    void run(async () => {
      const result = await login(String(form.get('user')), String(form.get('password')), await recaptchaToken())
      if (result.complete) finish(result)
      else setToken(result.confirmation_token)
    })
  }

  const onPasskey = () =>
    void run(async () => {
      try {
        finish(await signInWithPasskey())
      } catch (e) {
        if (isCancelled(e)) throw new Error(t('passkey.cancelled'))
        throw e
      }
    })

  const onCheckpoint = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const code = String(new FormData(e.currentTarget).get('code')).trim()
    void run(async () => finish(await checkpoint(token!, code, recovery)))
  }

  if (token) {
    return (
      <AuthCard title={t('checkpoint.title')} subtitle={t(recovery ? 'checkpoint.recoveryHelp' : 'checkpoint.codeHelp')}>
        <form className="mt-6 flex flex-col gap-4" onSubmit={onCheckpoint}>
          <label className="flex flex-col gap-1.5 text-sm text-zinc-300">
            {t(recovery ? 'checkpoint.recovery' : 'checkpoint.code')}
            <input
              key={String(recovery)}
              className={`${inputClass} font-mono tracking-widest`}
              name="code"
              autoComplete="one-time-code"
              inputMode={recovery ? 'text' : 'numeric'}
              pattern={recovery ? undefined : '[0-9]{6}'}
              maxLength={recovery ? 64 : 6}
              autoFocus
              required
            />
          </label>
          <button type="submit" className={buttonClass} disabled={busy}>
            {t('checkpoint.submit')}
          </button>
          {error && <FormMessage kind="error">{error}</FormMessage>}
          <button type="button" className="text-xs text-ember-400 hover:text-ember-500" onClick={() => setRecovery(!recovery)}>
            {t(recovery ? 'checkpoint.useCode' : 'checkpoint.useRecovery')}
          </button>
        </form>
      </AuthCard>
    )
  }

  const providers = site?.sso ?? []
  const demo = site?.demo
  return (
    <AuthCard title={t('title', { name: site?.name || t('common:appName') })} subtitle={t('subtitle')}>
      {demo && (
        <div className="mt-6 rounded-xl border border-ember-500/30 bg-ember-500/10 p-3 text-xs text-zinc-200">
          <p className="font-medium text-ember-400">{t('demo.title')}</p>
          <p className="mt-1">{t('demo.help')}</p>
          <p className="mt-2 font-mono">
            {t('demo.username')}: {demo.username}
            <br />
            {t('demo.password')}: {demo.password}
          </p>
        </div>
      )}
      {providers.length > 0 && (
        <div className="mt-6 flex flex-col gap-2">
          {providers.map((p) => (
            <a
              key={p.id}
              href={`/auth/sso/${p.id}`}
              className="flex items-center justify-center gap-2.5 rounded-xl border border-tint/10 bg-tint/[0.04] px-4 py-2.5 text-sm font-medium text-zinc-100 transition hover:bg-tint/[0.08]"
            >
              <SsoIcon provider={p.id} />
              {t('sso.continueWith', { provider: p.name })}
            </a>
          ))}
          <div className="mt-2 flex items-center gap-3 text-xs text-zinc-500">
            <span className="h-px flex-1 bg-tint/10" />
            {t('sso.or')}
            <span className="h-px flex-1 bg-tint/10" />
          </div>
        </div>
      )}
      <form className={`${providers.length > 0 ? 'mt-2' : 'mt-6'} flex flex-col gap-4`} onSubmit={onLogin}>
        <label className="flex flex-col gap-1.5 text-sm text-zinc-300">
          {t('username')}
          <input className={inputClass} name="user" autoComplete="username" defaultValue={demo?.username} key={demo ? 'demo' : 'user'} autoFocus required />
        </label>
        <label className="flex flex-col gap-1.5 text-sm text-zinc-300">
          <span className="flex justify-between">
            {t('password')}
            <Link to="/auth/password" className="text-ember-400 hover:text-ember-500">
              {t('forgot')}
            </Link>
          </span>
          <input
            className={inputClass}
            name="password"
            type="password"
            autoComplete="current-password"
            defaultValue={demo?.password}
            key={demo ? 'demo' : 'password'}
            required
          />
        </label>
        <button type="submit" className={buttonClass} disabled={busy}>
          {busy ? t('working') : t('submit')}
        </button>
        {passkeysSupported() && (
          <button
            type="button"
            onClick={onPasskey}
            disabled={busy}
            className="flex items-center justify-center gap-2 rounded-xl border border-tint/10 bg-tint/[0.04] px-4 py-2.5 text-sm font-medium text-zinc-100 transition hover:bg-tint/[0.08] disabled:opacity-60"
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" className="size-4" aria-hidden="true">
              <circle cx="9" cy="8" r="4" />
              <path d="M3 20a6 6 0 0 1 9.5-4.9" />
              <circle cx="18" cy="13" r="2.5" />
              <path d="M18 15.5V21m0-2h2" />
            </svg>
            {t('passkey.signIn')}
          </button>
        )}
        {error && <FormMessage kind="error">{error}</FormMessage>}
      </form>
    </AuthCard>
  )
}
