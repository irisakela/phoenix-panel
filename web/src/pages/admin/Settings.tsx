import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, ErrorText, Field, Input, Loading, Select, SuccessText, Toggle } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { nativeName } from '../../i18n'
import { P } from './common'
import { PhoenixSettings } from './PhoenixSettings'
import { ThemeEditor } from './ThemeEditor'

type Values = Record<string, string>

interface SettingsResponse {
  data: { settings: Values; languages: string[] }
}

interface MailResponse {
  data: { driver: string; settings: Record<string, string | number>; password_set: boolean }
}

type Section = 'general' | 'appearance' | 'sso' | 'splitting' | 'nodes' | 'versions' | 'drive' | 'privacy' | 'monitoring'

export function AdminSettings() {
  const { t } = useTranslation('admin')
  const { t: tm } = useTranslation('monitoring')
  const [section, setSection] = useState<Section>(() => {
    const h = window.location.hash.slice(1)
    return (['general', 'appearance', 'sso', 'splitting', 'nodes', 'versions', 'drive', 'privacy', 'monitoring'] as const).find((x) => x === h) ?? 'general'
  })
  const q = useQuery<SettingsResponse>(`${P}/settings`)
  const go = (s: Section) => {
    setSection(s)
    window.history.replaceState(null, '', s === 'general' ? window.location.pathname : `#${s}`)
  }
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap gap-1 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-1 text-sm sm:inline-flex">
        {(['general', 'appearance', 'sso', 'splitting', 'nodes', 'versions', 'drive', 'privacy', 'monitoring'] as const).map((s) => (
          <button
            key={s}
            type="button"
            onClick={() => go(s)}
            className={`rounded-lg px-3 py-1.5 transition-colors ${section === s ? 'bg-tint/[0.08] text-fg' : 'text-zinc-400 hover:text-zinc-200'}`}
          >
            {s === 'monitoring' ? tm('settings.section') : t(`settings.sections.${s}`)}
          </button>
        ))}
      </div>
      {section === 'general' &&
        (!q.data ? (
          q.error ? (
            <ErrorText>{q.error.message}</ErrorText>
          ) : (
            <Loading />
          )
        ) : (
          <>
            <SettingsForm initial={q.data.data.settings} languages={q.data.data.languages} />
            <MailForm />
          </>
        ))}
      {section === 'appearance' && <ThemeEditor />}
      {section === 'sso' && <PhoenixSettings section="sso" />}
      {section === 'splitting' && <PhoenixSettings section="splitting" />}
      {section === 'nodes' && <PhoenixSettings section="nodes" />}
      {section === 'versions' && <PhoenixSettings section="versions" />}
      {section === 'drive' && <PhoenixSettings section="drive" />}
      {section === 'privacy' && <PhoenixSettings section="privacy" />}
      {section === 'monitoring' && <PhoenixSettings section="monitoring" />}
    </div>
  )
}

function SettingsForm({ initial, languages }: { initial: Values; languages: string[] }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState<Values>(initial)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const set = (k: string) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value })
  const allocs = f['pterodactyl:client_features:allocations:enabled'] === 'true'
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setSaved(false)
    const body: Record<string, string | null> = { ...f }
    if (!allocs) {
      body['pterodactyl:client_features:allocations:range_start'] ||= null
      body['pterodactyl:client_features:allocations:range_end'] ||= null
    }
    if (await a.run(() => api.patch(`${P}/settings`, body))) setSaved(true)
  }
  return (
    <form onSubmit={submit} className="space-y-6">
      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={t('settings.general')}>
          <div className="space-y-4">
            <Field label={t('settings.name')} hint={t('settings.nameHint')}>
              <Input value={f['app:name']} onChange={set('app:name')} />
            </Field>
            <Field label={t('settings.twoFactor')} hint={t('settings.twoFactorHint')}>
              <Select value={f['pterodactyl:auth:2fa_required']} onChange={set('pterodactyl:auth:2fa_required')}>
                <option value="0">{t('settings.twoFactorNone')}</option>
                <option value="1">{t('settings.twoFactorAdmins')}</option>
                <option value="2">{t('settings.twoFactorAll')}</option>
              </Select>
            </Field>
            <Field label={t('settings.locale')}>
              <Select value={f['app:locale']} onChange={set('app:locale')}>
                {languages.map((l) => (
                  <option key={l} value={l}>
                    {nativeName(l)}
                  </option>
                ))}
              </Select>
            </Field>
          </div>
        </Card>
        <Card title={t('settings.recaptcha')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.recaptchaHint')}</p>
            <Toggle
              checked={f['recaptcha:enabled'] === 'true'}
              onChange={(v) => setF({ ...f, 'recaptcha:enabled': String(v) })}
              label={t('settings.recaptchaEnabled')}
            />
            <Field label={t('settings.siteKey')}>
              <Input value={f['recaptcha:website_key']} onChange={set('recaptcha:website_key')} />
            </Field>
            <Field label={t('settings.secretKey')}>
              <Input value={f['recaptcha:secret_key']} onChange={set('recaptcha:secret_key')} />
            </Field>
          </div>
        </Card>
        <Card title={t('settings.http')}>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('settings.connectTimeout')} hint={t('settings.seconds')}>
              <Input type="number" value={f['pterodactyl:guzzle:connect_timeout']} onChange={set('pterodactyl:guzzle:connect_timeout')} />
            </Field>
            <Field label={t('settings.requestTimeout')} hint={t('settings.seconds')}>
              <Input type="number" value={f['pterodactyl:guzzle:timeout']} onChange={set('pterodactyl:guzzle:timeout')} />
            </Field>
          </div>
        </Card>
        <Card title={t('settings.autoAllocations')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.autoAllocationsHint')}</p>
            <Toggle
              checked={allocs}
              onChange={(v) => setF({ ...f, 'pterodactyl:client_features:allocations:enabled': String(v) })}
              label={t('settings.autoAllocationsEnabled')}
            />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('settings.rangeStart')}>
                <Input type="number" value={f['pterodactyl:client_features:allocations:range_start']} onChange={set('pterodactyl:client_features:allocations:range_start')} />
              </Field>
              <Field label={t('settings.rangeEnd')}>
                <Input type="number" value={f['pterodactyl:client_features:allocations:range_end']} onChange={set('pterodactyl:client_features:allocations:range_end')} />
              </Field>
            </div>
          </div>
        </Card>
      </div>
      <ErrorText>{a.error}</ErrorText>
      <SuccessText>{saved && t('settings.saved')}</SuccessText>
      <div className="flex justify-end">
        <Button type="submit" variant="primary" busy={a.busy}>
          {t('ui.save', { ns: 'common' })}
        </Button>
      </div>
    </form>
  )
}

export function MailForm() {
  const { t } = useTranslation('admin')
  const q = useQuery<MailResponse>(`${P}/settings/mail`)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  if (d.driver !== 'smtp')
    return (
      <Card title={t('settings.mail')}>
        <p className="text-sm text-zinc-400">{t('settings.mailNotSmtp', { driver: d.driver })}</p>
      </Card>
    )
  return <SmtpForm initial={d.settings} passwordSet={d.password_set} />
}

function SmtpForm({ initial, passwordSet }: { initial: Record<string, string | number>; passwordSet: boolean }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState<Values>(Object.fromEntries(Object.entries(initial).map(([k, v]) => [k, String(v ?? '')])))
  const [password, setPassword] = useState('')
  const [msg, setMsg] = useState<string>()
  const a = useAction()
  const set = (k: string) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value })
  return (
    <Card title={t('settings.mail')}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setMsg(undefined)
          const body = { ...f, 'mail:mailers:smtp:port': Number(f['mail:mailers:smtp:port']), 'mail:mailers:smtp:password': password }
          if (await a.run(() => api.patch(`${P}/settings/mail`, body))) setMsg(t('settings.saved'))
        }}
      >
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label={t('settings.smtpHost')}>
            <Input value={f['mail:mailers:smtp:host']} onChange={set('mail:mailers:smtp:host')} />
          </Field>
          <Field label={t('settings.smtpPort')}>
            <Input type="number" value={f['mail:mailers:smtp:port']} onChange={set('mail:mailers:smtp:port')} />
          </Field>
          <Field label={t('settings.smtpEncryption')}>
            <Select value={f['mail:mailers:smtp:encryption']} onChange={set('mail:mailers:smtp:encryption')}>
              <option value="">{t('settings.encryptionNone')}</option>
              <option value="tls">TLS</option>
              <option value="ssl">SSL</option>
            </Select>
          </Field>
          <Field label={t('settings.smtpUsername')}>
            <Input value={f['mail:mailers:smtp:username']} onChange={set('mail:mailers:smtp:username')} autoComplete="off" />
          </Field>
          <Field label={t('settings.smtpPassword')} hint={passwordSet ? t('settings.smtpPasswordKeep') : undefined}>
            <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" />
          </Field>
          <div />
          <Field label={t('settings.fromAddress')}>
            <Input type="email" value={f['mail:from:address']} onChange={set('mail:from:address')} />
          </Field>
          <Field label={t('settings.fromName')}>
            <Input value={f['mail:from:name']} onChange={set('mail:from:name')} />
          </Field>
        </div>
        <ErrorText>{a.error}</ErrorText>
        <SuccessText>{msg}</SuccessText>
        <div className="flex justify-end gap-2">
          <Button
            busy={a.busy}
            onClick={async () => {
              setMsg(undefined)
              if (await a.run(() => api.post(`${P}/settings/mail/test`))) setMsg(t('settings.testSent'))
            }}
          >
            {t('settings.sendTest')}
          </Button>
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Card>
  )
}
