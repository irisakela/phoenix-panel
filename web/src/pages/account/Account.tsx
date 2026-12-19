import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Outlet, useLocation } from 'react-router'
import { Slot } from '../../extensions/Slot'
import { extensionPath, useExtensionRoutes } from '../../extensions/registry'
import { accountPages } from '../../extensions/slots'
import { ActivityList } from '../../components/ActivityList'
import { QrCode } from '../../components/QrCode'
import { ThemeSwitcher } from '../../components/ThemeSwitcher'
import {
  Badge,
  Button,
  Card,
  ConfirmButton,
  Copyable,
  Empty,
  ErrorText,
  Field,
  Input,
  Loading,
  Modal,
  PageHeader,
  SuccessText,
  Table,
  Tabs,
  Td,
  Textarea,
  Toggle,
} from '../../components/ui'
import { api, useAction, useQuery, type Item, type List } from '../../lib/api'
import { useSite } from '../../lib/site'
import { setHideSensitive, useMaskEmail, usePrivacy } from '../../lib/privacy'
import { dateTime, relative } from '../../lib/format'
import { HttpError } from '../../lib/http'
import { ssoErrorKey, type SsoProvider } from '../../lib/sso'
import { useUser } from '../../lib/user'
import { SsoIcon } from '../../components/SsoIcon'
import { Passkeys } from './Passkeys'

export function AccountLayout() {
  const { t } = useTranslation('account')
  const { t: td } = useTranslation('domains')
  const site = useSite()
  const { user } = useUser()
  const location = useLocation()
  const extTabs = useExtensionRoutes('account')
    .filter(({ route }) => route.name && (!route.adminOnly || user?.admin))
    .map(({ ext, route }) => ({ to: extensionPath('/account', ext.identifier, route.path), label: route.name! }))
  const sub = location.pathname.split('/')[2] ?? ''
  const page = sub === '' ? 'overview' : (accountPages as readonly string[]).includes(sub) ? sub : null
  return (
    <div className="mx-auto max-w-5xl">
      <PageHeader title={t('title')} subtitle={t('subtitle')} />
      <Tabs
        items={[
          { to: '/account', label: t('tabs.overview'), end: true },
          { to: '/account/api', label: t('tabs.api') },
          { to: '/account/ssh', label: t('tabs.ssh') },
          ...(site?.features.user_domains ? [{ to: '/account/domains', label: td('tabs.account') }] : []),
          { to: '/account/activity', label: t('tabs.activity') },
          ...extTabs,
        ]}
      />
      {page && <Slot name={`account.${page}.before` as 'account.overview.before'} />}
      <Outlet />
      {page && <Slot name={`account.${page}.after` as 'account.overview.after'} />}
    </div>
  )
}

function useForm<T extends Record<string, string>>(initial: T) {
  const [form, setForm] = useState(initial)
  const bind = (k: keyof T) => ({ value: form[k], onChange: (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value }) })
  return { form, setForm, bind }
}

export function AccountOverview() {
  const { t } = useTranslation('account')
  const { user, reload } = useUser()
  const maskEmail = useMaskEmail()
  const email = useForm({ email: '', password: '' })
  const pass = useForm({ current_password: '', password: '', password_confirmation: '' })
  const ea = useAction()
  const pa = useAction()
  const [emailDone, setEmailDone] = useState(false)
  const [passDone, setPassDone] = useState(false)

  const submitEmail = async (e: FormEvent) => {
    e.preventDefault()
    setEmailDone(false)
    if (await ea.run(() => api.put('/api/client/account/email', email.form))) {
      setEmailDone(true)
      email.setForm({ email: '', password: '' })
      await reload()
    }
  }
  const submitPassword = async (e: FormEvent) => {
    e.preventDefault()
    setPassDone(false)
    if (await pa.run(() => api.put('/api/client/account/password', pass.form))) {
      setPassDone(true)
      pass.setForm({ current_password: '', password: '', password_confirmation: '' })
    }
  }

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <Card title={t('email.title')}>
        <form className="space-y-4" onSubmit={submitEmail}>
          <p className="text-sm text-zinc-400">{t('email.current', { email: maskEmail(user?.email ?? '') })}</p>
          <Field label={t('email.new')}>
            <Input type="email" {...email.bind('email')} />
          </Field>
          <Field label={t('confirmPassword')}>
            <Input type="password" autoComplete="current-password" {...email.bind('password')} />
          </Field>
          <ErrorText>{ea.error}</ErrorText>
          <SuccessText>{emailDone && t('email.done')}</SuccessText>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" busy={ea.busy}>
              {t('email.submit')}
            </Button>
          </div>
        </form>
      </Card>
      <Card title={t('password.title')}>
        <form className="space-y-4" onSubmit={submitPassword}>
          <Field label={t('password.current')}>
            <Input type="password" autoComplete="current-password" {...pass.bind('current_password')} />
          </Field>
          <Field label={t('password.new')} hint={t('password.hint')}>
            <Input type="password" autoComplete="new-password" {...pass.bind('password')} />
          </Field>
          <Field label={t('password.confirm')}>
            <Input type="password" autoComplete="new-password" {...pass.bind('password_confirmation')} />
          </Field>
          <ErrorText>{pa.error}</ErrorText>
          <SuccessText>{passDone && t('password.done')}</SuccessText>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" busy={pa.busy}>
              {t('password.submit')}
            </Button>
          </div>
        </form>
      </Card>
      <TwoFactor />
      <Passkeys />
      <SignInMethods />
      <Appearance />
      <Privacy />
    </div>
  )
}

/** Light, dark or system theme, kept on this device. */
function Appearance() {
  const { t } = useTranslation('account')
  return (
    <Card title={t('appearance.title')}>
      <div className="space-y-4">
        <p className="text-sm text-zinc-400">{t('appearance.hint')}</p>
        <div className="flex">
          <ThemeSwitcher labels />
        </div>
      </div>
    </Card>
  )
}

/** "Hide sensitive info": masks IPs, emails and node addresses, for
 * streaming or sharing the screen. Saved with the account. */
function Privacy() {
  const { t } = useTranslation('account')
  const site = useSite()
  const { hideSensitive } = usePrivacy()
  const a = useAction()
  return (
    <Card title={t('privacy.title')}>
      <div className="space-y-4">
        <p className="text-sm text-zinc-400">{t('privacy.hint')}</p>
        <Toggle checked={hideSensitive} onChange={(v) => void a.run(() => setHideSensitive(v))} label={t('privacy.hideSensitive')} />
        <p className="text-xs text-zinc-500">{t('privacy.reveal')}</p>
        {site?.features.hide_ips && <p className="text-xs text-zinc-500">{t('privacy.panelHides')}</p>}
        <ErrorText>{a.error}</ErrorText>
      </div>
    </Card>
  )
}

/** Discord, Google and GitHub accounts linked for sign-in. */
function SignInMethods() {
  const { t } = useTranslation(['account', 'auth'])
  const q = useQuery<{ data: SsoProvider[] }>('/api/phoenix/account/sso')
  const params = new URLSearchParams(window.location.search)
  const errorKey = ssoErrorKey(params.get('sso_error'))
  const linked = params.get('sso_linked')
  const providers = q.data?.data ?? []
  if (q.data && providers.length === 0 && !errorKey) return null
  return (
    <Card title={t('sso.title')}>
      <p className="mb-4 text-sm text-zinc-400">{t('sso.hint')}</p>
      {errorKey && <ErrorText>{t(errorKey)}</ErrorText>}
      {linked && !errorKey && providers.find((p) => p.id === linked)?.linked && <SuccessText>{t('sso.linkedDone', { provider: providers.find((p) => p.id === linked)?.name ?? linked })}</SuccessText>}
      {!q.data ? (
        <Loading />
      ) : (
        <ul className="divide-y divide-tint/[0.06]">
          {providers.map((p) => (
            <li key={p.id} className="flex items-center justify-between gap-3 py-3">
              <div className="flex min-w-0 items-center gap-3">
                <span className="grid size-9 shrink-0 place-items-center rounded-xl bg-tint/[0.05] text-fg">
                  <SsoIcon provider={p.id} className="size-5" />
                </span>
                <div className="min-w-0">
                  <p className="text-sm text-zinc-100">{p.name}</p>
                  <p className="truncate text-xs text-zinc-500">
                    {p.linked ? t('sso.linkedAs', { name: p.linked.display_name || p.linked.email || p.name }) : t('sso.notLinked')}
                  </p>
                </div>
              </div>
              {p.linked ? (
                <ConfirmButton
                  label={t('sso.unlink')}
                  title={t('sso.unlinkTitle', { provider: p.name })}
                  body={t('sso.unlinkBody', { provider: p.name })}
                  confirm={t('sso.unlink')}
                  onConfirm={async () => {
                    await api.del(`/api/phoenix/account/sso/${p.id}`)
                    await q.reload()
                  }}
                />
              ) : (
                p.enabled && (
                  <a href={`/auth/sso/${p.id}?link=1`} className="rounded-xl border border-tint/10 bg-tint/[0.04] px-2.5 py-1 text-xs font-medium text-zinc-200 hover:bg-tint/[0.08]">
                    {t('sso.link')}
                  </a>
                )
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function TwoFactor() {
  const { t } = useTranslation('account')
  // The setup endpoint answers 400 when 2FA is already enabled.
  const q = useQuery<{ data: { image_url_data: string; secret: string } }>('/api/client/account/two-factor')
  const enabled = q.error instanceof HttpError && q.error.status === 400
  const [setup, setSetup] = useState(false)
  const [disable, setDisable] = useState(false)
  const [code, setCode] = useState('')
  const [password, setPassword] = useState('')
  const [tokens, setTokens] = useState<string[]>()
  const a = useAction()

  return (
    <Card title={t('twoFactor.title')} actions={enabled ? <Badge tone="green">{t('twoFactor.on')}</Badge> : <Badge>{t('twoFactor.off')}</Badge>}>
      <p className="mb-4 text-sm text-zinc-400">{enabled ? t('twoFactor.enabledBody') : t('twoFactor.disabledBody')}</p>
      {q.loading ? (
        <Loading />
      ) : enabled ? (
        <Button variant="danger" onClick={() => setDisable(true)}>
          {t('twoFactor.disable')}
        </Button>
      ) : (
        <Button variant="primary" onClick={() => setSetup(true)} disabled={!q.data}>
          {t('twoFactor.enable')}
        </Button>
      )}
      <Modal
        open={setup}
        title={t('twoFactor.enable')}
        onClose={() => {
          setSetup(false)
          setTokens(undefined)
          setPassword('')
          setCode('')
          void q.reload()
        }}
      >
        {tokens ? (
          <div className="space-y-4">
            <p className="text-sm text-zinc-300">{t('twoFactor.tokens')}</p>
            <pre className="grid grid-cols-2 gap-1 rounded-xl bg-ink-950 p-4 font-mono text-sm text-zinc-200">
              {tokens.map((x) => (
                <span key={x}>{x}</span>
              ))}
            </pre>
          </div>
        ) : (
          q.data && (
            <form
              className="space-y-4"
              onSubmit={async (e) => {
                e.preventDefault()
                await a.run(async () => {
                  const r = await api.post<Item<{ tokens: string[] }>>('/api/client/account/two-factor', { code, password })
                  setTokens(r.attributes.tokens)
                })
              }}
            >
              <p className="text-sm text-zinc-400">{t('twoFactor.scan')}</p>
              <div className="flex flex-col items-center gap-3">
                <QrCode value={q.data.data.image_url_data} />
                <Copyable value={q.data.data.secret} />
              </div>
              <Field label={t('twoFactor.code')}>
                <Input inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} />
              </Field>
              <Field label={t('confirmPassword')}>
                <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
              </Field>
              <ErrorText>{a.error}</ErrorText>
              <div className="flex justify-end">
                <Button type="submit" variant="primary" busy={a.busy}>
                  {t('twoFactor.enable')}
                </Button>
              </div>
            </form>
          )
        )}
      </Modal>
      <Modal open={disable} title={t('twoFactor.disable')} onClose={() => setDisable(false)}>
        <form
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault()
            if (await a.run(() => api.post('/api/client/account/two-factor/disable', { password }))) {
              setDisable(false)
              setPassword('')
              await q.reload()
            }
          }}
        >
          <Field label={t('confirmPassword')}>
            <Input type="password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          <ErrorText>{a.error}</ErrorText>
          <div className="flex justify-end">
            <Button type="submit" variant="danger" busy={a.busy}>
              {t('twoFactor.disable')}
            </Button>
          </div>
        </form>
      </Modal>
    </Card>
  )
}

interface ApiKey {
  identifier: string
  description: string
  allowed_ips: string[]
  last_used_at: string | null
  created_at: string
}

export function ApiKeys() {
  const { t } = useTranslation('account')
  const q = useQuery<List<ApiKey>>('/api/client/account/api-keys')
  const [form, setForm] = useState({ description: '', allowed_ips: '' })
  const [secret, setSecret] = useState<string>()
  const a = useAction()
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_1.4fr]">
      <Card title={t('api.create')}>
        <form
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault()
            await a.run(async () => {
              const r = await api.post<Item<ApiKey> & { meta: { secret_token: string } }>('/api/client/account/api-keys', {
                description: form.description,
                allowed_ips: form.allowed_ips.split(/\s+/).filter(Boolean),
              })
              setSecret(`${r.attributes.identifier}${r.meta.secret_token}`)
              setForm({ description: '', allowed_ips: '' })
              await q.reload()
            })
          }}
        >
          <Field label={t('api.description')}>
            <Input value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
          </Field>
          <Field label={t('api.allowedIps')} hint={t('api.allowedIpsHint')}>
            <Textarea rows={3} className="font-mono text-xs" value={form.allowed_ips} onChange={(e) => setForm({ ...form, allowed_ips: e.target.value })} />
          </Field>
          <ErrorText>{a.error}</ErrorText>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" busy={a.busy}>
              {t('api.create')}
            </Button>
          </div>
        </form>
      </Card>
      <Card title={t('api.title')}>
        {q.loading && !q.data ? (
          <Loading />
        ) : list.length === 0 ? (
          <Empty title={t('api.empty')} />
        ) : (
          <Table head={[t('api.description'), t('api.lastUsed'), '']}>
            {list.map((k) => (
              <tr key={k.identifier}>
                <Td>
                  <p className="text-zinc-100">{k.description}</p>
                  <p className="font-mono text-xs text-zinc-500">{k.identifier}</p>
                </Td>
                <Td className="text-zinc-400">{k.last_used_at ? relative(k.last_used_at) : t('api.never')}</Td>
                <Td className="text-end">
                  <ConfirmButton
                    label={t('ui.delete', { ns: 'common' })}
                    title={t('api.deleteTitle')}
                    body={t('api.deleteBody', { description: k.description })}
                    onConfirm={async () => (await api.del(`/api/client/account/api-keys/${k.identifier}`), await q.reload())}
                  />
                </Td>
              </tr>
            ))}
          </Table>
        )}
      </Card>
      <Modal open={!!secret} title={t('api.createdTitle')} onClose={() => setSecret(undefined)}>
        <p className="mb-3 text-sm text-zinc-300">{t('api.createdBody')}</p>
        <pre className="rounded-xl bg-ink-950 p-3 font-mono text-sm break-all text-zinc-100">{secret}</pre>
      </Modal>
    </div>
  )
}

interface SshKey {
  name: string
  fingerprint: string
  public_key: string
  created_at: string
}

export function SshKeys() {
  const { t } = useTranslation('account')
  const q = useQuery<List<SshKey>>('/api/client/account/ssh-keys')
  const [form, setForm] = useState({ name: '', public_key: '' })
  const a = useAction()
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_1.4fr]">
      <Card title={t('ssh.add')}>
        <form
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault()
            if (await a.run(() => api.post('/api/client/account/ssh-keys', form))) {
              setForm({ name: '', public_key: '' })
              await q.reload()
            }
          }}
        >
          <Field label={t('ssh.name')}>
            <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
          </Field>
          <Field label={t('ssh.publicKey')}>
            <Textarea rows={5} className="font-mono text-xs" value={form.public_key} onChange={(e) => setForm({ ...form, public_key: e.target.value })} />
          </Field>
          <ErrorText>{a.error}</ErrorText>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" busy={a.busy}>
              {t('ssh.add')}
            </Button>
          </div>
        </form>
      </Card>
      <Card title={t('ssh.title')}>
        {q.loading && !q.data ? (
          <Loading />
        ) : list.length === 0 ? (
          <Empty title={t('ssh.empty')} />
        ) : (
          <Table head={[t('ssh.name'), t('ssh.added'), '']}>
            {list.map((k) => (
              <tr key={k.fingerprint}>
                <Td>
                  <p className="text-zinc-100">{k.name}</p>
                  <p className="font-mono text-xs text-zinc-500">SHA256:{k.fingerprint}</p>
                </Td>
                <Td className="text-zinc-400">{dateTime(k.created_at)}</Td>
                <Td className="text-end">
                  <ConfirmButton
                    label={t('ui.delete', { ns: 'common' })}
                    title={t('ssh.deleteTitle')}
                    body={t('ssh.deleteBody', { name: k.name })}
                    onConfirm={async () => (await api.post('/api/client/account/ssh-keys/remove', { fingerprint: k.fingerprint }), await q.reload())}
                  />
                </Td>
              </tr>
            ))}
          </Table>
        )}
      </Card>
    </div>
  )
}

export function AccountActivity() {
  return <ActivityList url="/api/client/account/activity" />
}
