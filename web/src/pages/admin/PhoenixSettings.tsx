import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { SsoIcon } from '../../components/SsoIcon'
import { Button, Card, Copyable, ErrorText, Field, Input, Loading, SuccessText, Toggle } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { P } from './common'
import { Webhooks } from '../../components/Webhooks'

// Phoenix-only settings: sign-in providers, server splitting,
// node health, the version switcher, drives and malware scanning (/api/phoenix/admin/settings/phoenix).

type Values = Record<string, string>

interface Response {
  data: {
    settings: Values
    secrets_set: Record<string, boolean>
    providers: { id: string; name: string; default_callback: string }[]
  }
}

type Section = 'sso' | 'splitting' | 'nodes' | 'versions' | 'drive' | 'monitoring' | 'malware'

const consoles: Record<string, string> = {
  discord: 'https://discord.com/developers/applications',
  google: 'https://console.cloud.google.com/apis/credentials',
  github: 'https://github.com/settings/developers',
}

export function PhoenixSettings({ section }: { section: Section }) {
  const q = useQuery<Response>(`${P}/settings/phoenix`)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  return <Form key={section} section={section} data={q.data.data} reload={q.reload} />
}

function Form({ section, data, reload }: { section: Section; data: Response['data']; reload: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState<Values>(data.settings)
  const [secrets, setSecrets] = useState<Values>({})
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const set = (k: string) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value })
  const bool = (k: string) => f[k] === 'true'
  const toggle = (k: string, label: string) => <Toggle checked={bool(k)} onChange={(v) => setF({ ...f, [k]: String(v) })} label={label} />
  const prefixes = {
    sso: ['phoenix:sso:'],
    splitting: ['phoenix:split:'],
    nodes: ['phoenix:node_health:'],
    versions: ['phoenix:versions:'],
    drive: ['phoenix:drive:'],
    monitoring: ['phoenix:stats:', 'phoenix:alerts:'],
    malware: ['phoenix:malware:'],
  }[section]

  const save = async () => {
    setSaved(false)
    const body: Record<string, string | number | null> = {}
    for (const [k, v] of Object.entries(f)) {
      if (!prefixes.some((p) => k.startsWith(p))) continue
      body[k] = /:(max_splits|min_\w+|max_\w+|interval|retention_days|cpu|memory|disk|duration|cooldown|node_failures|threshold)$/.test(k) ? Number(v) || 0 : v
    }
    for (const [k, v] of Object.entries(secrets)) if (v) body[k] = v
    if (await a.run(() => api.patch(`${P}/settings/phoenix`, body))) {
      setSaved(true)
      setSecrets({})
      await reload()
    }
  }

  const footer = (
    <>
      <ErrorText>{a.error}</ErrorText>
      <SuccessText>{saved && t('settings.saved')}</SuccessText>
      <div className="flex justify-end">
        <Button variant="primary" busy={a.busy} onClick={() => void save()}>
          {t('ui.save', { ns: 'common' })}
        </Button>
      </div>
    </>
  )

  let body: ReactNode = null
  if (section === 'sso') {
    body = (
      <div className="space-y-6">
        <Card title={t('settings.sso.title')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.sso.hint')}</p>
            {toggle('phoenix:sso:link_by_email', t('settings.sso.linkByEmail'))}
            <p className="-mt-2 ms-12 text-xs text-zinc-500">{t('settings.sso.linkByEmailHint')}</p>
            {toggle('phoenix:sso:register', t('settings.sso.register'))}
            <p className="-mt-2 ms-12 text-xs text-zinc-500">{t('settings.sso.registerHint')}</p>
          </div>
        </Card>
        <div className="grid gap-6 lg:grid-cols-3">
          {data.providers.map((p) => {
            const k = (n: string) => `phoenix:sso:${p.id}:${n}`
            const callback = f[k('callback_url')] || p.default_callback
            return (
              <Card
                key={p.id}
                title={
                  <span className="flex items-center gap-2">
                    <SsoIcon provider={p.id} />
                    {p.name}
                  </span>
                }
                actions={<Toggle checked={bool(k('enabled'))} onChange={(v) => setF({ ...f, [k('enabled')]: String(v) })} label={t('settings.sso.enabled')} />}
              >
                <div className="space-y-4">
                  <Field label={t('settings.sso.clientId')}>
                    <Input value={f[k('client_id')] ?? ''} onChange={set(k('client_id'))} autoComplete="off" />
                  </Field>
                  <Field label={t('settings.sso.clientSecret')} hint={data.secrets_set[k('client_secret')] ? t('settings.sso.secretKeep') : undefined}>
                    <Input
                      type="password"
                      value={secrets[k('client_secret')] ?? ''}
                      onChange={(e) => setSecrets({ ...secrets, [k('client_secret')]: e.target.value })}
                      autoComplete="new-password"
                      placeholder={data.secrets_set[k('client_secret')] ? '••••••••' : ''}
                    />
                  </Field>
                  <Field label={t('settings.sso.callback')} hint={t('settings.sso.callbackHint')}>
                    <Input value={f[k('callback_url')] ?? ''} onChange={set(k('callback_url'))} placeholder={p.default_callback} />
                  </Field>
                  <div className="rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-3 text-xs text-zinc-400">
                    <p className="mb-1">{t('settings.sso.redirectUri', { provider: p.name })}</p>
                    <div className="break-all [&>button]:text-start">
                      <Copyable value={callback} />
                    </div>
                    <p className="mt-2">
                      <a href={consoles[p.id]} target="_blank" rel="noreferrer" className="text-ember-400 hover:underline">
                        {t('settings.sso.console', { provider: p.name })}
                      </a>
                    </p>
                  </div>
                </div>
              </Card>
            )
          })}
        </div>
        {footer}
      </div>
    )
  }

  if (section === 'splitting') {
    const numField = (key: string, label: string, hint: string) => (
      <Field label={label} hint={hint}>
        <Input type="number" min={0} value={f[key] ?? ''} onChange={set(key)} />
      </Field>
    )
    body = (
      <Card title={t('settings.splitting.title')}>
        <div className="space-y-5">
          <p className="text-sm text-zinc-400">{t('settings.splitting.hint')}</p>
          {toggle('phoenix:split:enabled', t('settings.splitting.enabled'))}
          <div className="grid gap-4 sm:grid-cols-3">{numField('phoenix:split:max_splits', t('settings.splitting.maxSplits'), t('settings.splitting.maxSplitsHint'))}</div>
          <div>
            <h3 className="mb-3 text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('settings.splitting.minimum')}</h3>
            <div className="grid gap-4 sm:grid-cols-3">
              {numField('phoenix:split:min_memory', t('settings.splitting.memory'), t('settings.splitting.mb'))}
              {numField('phoenix:split:min_disk', t('settings.splitting.disk'), t('settings.splitting.mb'))}
              {numField('phoenix:split:min_cpu', t('settings.splitting.cpu'), t('settings.splitting.percent'))}
            </div>
          </div>
          <div>
            <h3 className="mb-3 text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('settings.splitting.maximum')}</h3>
            <div className="grid gap-4 sm:grid-cols-3">
              {numField('phoenix:split:max_memory', t('settings.splitting.memory'), t('settings.splitting.zeroNoMax'))}
              {numField('phoenix:split:max_disk', t('settings.splitting.disk'), t('settings.splitting.zeroNoMax'))}
              {numField('phoenix:split:max_cpu', t('settings.splitting.cpu'), t('settings.splitting.zeroNoMax'))}
            </div>
          </div>
          <p className="text-xs text-zinc-500">{t('settings.splitting.note')}</p>
          {footer}
        </div>
      </Card>
    )
  }

  if (section === 'nodes') {
    body = (
      <Card title={t('settings.nodes.title')}>
        <div className="space-y-4">
          <p className="text-sm text-zinc-400">{t('settings.nodes.hint')}</p>
          {toggle('phoenix:node_health:enabled', t('settings.nodes.enabled'))}
          {toggle('phoenix:node_health:public', t('settings.nodes.public'))}
          <p className="-mt-2 ms-12 text-xs text-zinc-500">{t('settings.nodes.publicHint')}</p>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('settings.nodes.interval')} hint={t('settings.nodes.intervalHint')}>
              <Input type="number" min={15} max={3600} value={f['phoenix:node_health:interval'] ?? ''} onChange={set('phoenix:node_health:interval')} />
            </Field>
          </div>
          {footer}
        </div>
      </Card>
    )
  }
  if (section === 'versions') {
    body = (
      <Card title={t('settings.versions.title')}>
        <div className="space-y-4">
          <p className="text-sm text-zinc-400">{t('settings.versions.hint')}</p>
          {toggle('phoenix:versions:enabled', t('settings.versions.enabled'))}
          <Field label={t('settings.versions.catalog')} hint={t('settings.versions.catalogHint')}>
            <Input value={f['phoenix:versions:catalog_url'] ?? ''} onChange={set('phoenix:versions:catalog_url')} placeholder="https://versions.mcjars.app" />
          </Field>
          {footer}
        </div>
      </Card>
    )
  }
  if (section === 'drive') {
    body = (
      <Card title={t('settings.drive.title')}>
        <div className="space-y-4">
          <p className="text-sm text-zinc-400">{t('settings.drive.hint')}</p>
          {toggle('phoenix:drive:enabled', t('settings.drive.enabled'))}
          <p className="text-xs text-zinc-500">{t('settings.drive.note')}</p>
          {footer}
        </div>
      </Card>
    )
  }
  if (section === 'monitoring') body = <MonitoringSettings f={f} set={set} toggle={toggle} footer={footer} />
  if (section === 'malware') {
    const secret = (key: string, label: string, hint?: string) => (
      <Field label={label} hint={data.secrets_set[key] ? t('settings.sso.secretKeep') : hint}>
        <Input
          type="password"
          value={secrets[key] ?? ''}
          onChange={(e) => setSecrets({ ...secrets, [key]: e.target.value })}
          autoComplete="new-password"
          placeholder={data.secrets_set[key] ? '••••••••' : ''}
        />
      </Field>
    )
    body = <MalwareSettings f={f} set={set} toggle={toggle} secret={secret} footer={footer} />
  }
  return body
}

function MonitoringSettings({
  f,
  set,
  toggle,
  footer,
}: {
  f: Values
  set: (k: string) => (e: { target: { value: string } }) => void
  toggle: (k: string, label: string) => ReactNode
  footer: ReactNode
}) {
  const { t } = useTranslation('monitoring')
  const num = (key: string, label: string, hint: string, min: number, max: number) => (
    <Field label={label} hint={hint}>
      <Input type="number" min={min} max={max} value={f[key] ?? ''} onChange={set(key)} />
    </Field>
  )
  return (
    <div className="space-y-6">
      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={t('settings.graphsTitle')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.graphsHint')}</p>
            {toggle('phoenix:stats:enabled', t('settings.graphsEnabled'))}
            <div className="grid gap-4 sm:grid-cols-2">
              {num('phoenix:stats:interval', t('settings.interval'), t('settings.intervalHint'), 15, 3600)}
              {num('phoenix:stats:retention_days', t('settings.retention'), t('settings.retentionHint'), 1, 90)}
            </div>
          </div>
        </Card>
        <Card title={t('settings.alertsTitle')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.alertsHint')}</p>
            {toggle('phoenix:alerts:enabled', t('settings.alertsEnabled'))}
            {toggle('phoenix:alerts:server_webhooks', t('settings.serverWebhooks'))}
            <div className="grid gap-4 sm:grid-cols-3">
              {num('phoenix:alerts:cpu', t('settings.cpu'), t('settings.percent'), 1, 100)}
              {num('phoenix:alerts:memory', t('settings.memory'), t('settings.percent'), 1, 100)}
              {num('phoenix:alerts:disk', t('settings.disk'), t('settings.percent'), 1, 100)}
            </div>
            <div className="grid gap-4 sm:grid-cols-3">
              {num('phoenix:alerts:duration', t('settings.duration'), t('settings.durationHint'), 0, 1440)}
              {num('phoenix:alerts:cooldown', t('settings.cooldown'), t('settings.cooldownHint'), 1, 10080)}
              {num('phoenix:alerts:node_failures', t('settings.nodeFailures'), t('settings.nodeFailuresHint'), 1, 100)}
            </div>
          </div>
        </Card>
      </div>
      {footer}
      <Webhooks endpoint={`${P}/alerts/webhooks`} hint={t('alerts.adminHint')} />
    </div>
  )
}

interface EngineStatus {
  engine: string
  ok: boolean
  detected: boolean
  message: string
}

function MalwareSettings({
  f,
  set,
  toggle,
  secret,
  footer,
}: {
  f: Values
  set: (k: string) => (e: { target: { value: string } }) => void
  toggle: (k: string, label: string) => ReactNode
  secret: (key: string, label: string, hint?: string) => ReactNode
  footer: ReactNode
}) {
  const { t } = useTranslation('admin')
  const test = useAction()
  const [results, setResults] = useState<EngineStatus[]>()
  const hint = (text: string) => <p className="-mt-2 ms-12 text-xs text-zinc-500">{text}</p>
  return (
    <div className="space-y-6">
      <Card title={t('settings.malware.title')}>
        <div className="space-y-4">
          <p className="text-sm text-zinc-400">{t('settings.malware.hint')}</p>
          {toggle('phoenix:malware:enabled', t('settings.malware.enabled'))}
          {toggle('phoenix:malware:fail_closed', t('settings.malware.failClosed'))}
          {hint(t('settings.malware.failClosedHint'))}
          {toggle('phoenix:malware:scan_edits', t('settings.malware.scanEdits'))}
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('settings.malware.maxSize')} hint={t('settings.malware.maxSizeHint')}>
              <Input type="number" min={0} value={f['phoenix:malware:max_size'] ?? ''} onChange={set('phoenix:malware:max_size')} />
            </Field>
          </div>
          <p className="text-xs text-zinc-500">{t('settings.malware.bypass')}</p>
        </div>
      </Card>
      <div className="grid gap-6 lg:grid-cols-3">
        <Card title="ClamAV" actions={toggle('phoenix:malware:clamav:enabled', t('settings.sso.enabled'))}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.malware.clamHint')}</p>
            <Field label={t('settings.malware.clamAddress')} hint={t('settings.malware.clamAddressHint')}>
              <Input value={f['phoenix:malware:clamav:address'] ?? ''} onChange={set('phoenix:malware:clamav:address')} placeholder="tcp://127.0.0.1:3310" />
            </Field>
          </div>
        </Card>
        <Card title="VirusTotal" actions={toggle('phoenix:malware:virustotal:enabled', t('settings.sso.enabled'))}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.malware.vtHint')}</p>
            {secret('phoenix:malware:virustotal:api_key', t('settings.malware.apiKey'))}
            <Field label={t('settings.malware.vtThreshold')} hint={t('settings.malware.vtThresholdHint')}>
              <Input type="number" min={1} max={100} value={f['phoenix:malware:virustotal:threshold'] ?? ''} onChange={set('phoenix:malware:virustotal:threshold')} />
            </Field>
          </div>
        </Card>
        <Card title={t('settings.malware.httpTitle')} actions={toggle('phoenix:malware:http:enabled', t('settings.sso.enabled'))}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.malware.httpHint')}</p>
            <Field label={t('settings.malware.httpUrl')}>
              <Input value={f['phoenix:malware:http:url'] ?? ''} onChange={set('phoenix:malware:http:url')} placeholder="https://scanner.internal/scan" />
            </Field>
            {secret('phoenix:malware:http:api_key', t('settings.malware.httpToken'), t('settings.malware.httpTokenHint'))}
          </div>
        </Card>
      </div>
      {footer}
      <Card
        title={t('settings.malware.testTitle')}
        actions={
          <Button
            size="sm"
            busy={test.busy}
            onClick={() =>
              void test.run(async () => {
                setResults(undefined)
                const r = await api.post<{ data: EngineStatus[] }>(`${P}/malware/test`)
                setResults(r.data)
              })
            }
          >
            {t('settings.malware.test')}
          </Button>
        }
      >
        <div className="space-y-3 text-sm">
          <p className="text-zinc-400">{t('settings.malware.testHint')}</p>
          <ErrorText>{test.error}</ErrorText>
          {results && results.length === 0 && <p className="text-zinc-400">{t('settings.malware.noEngines')}</p>}
          {results?.map((r) => (
            <div key={r.engine} className="flex items-start gap-3 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-3">
              <span className={`mt-1 size-2 shrink-0 rounded-full ${r.ok && r.detected ? 'bg-emerald-400' : r.ok ? 'bg-amber-400' : 'bg-red-400'}`} />
              <div>
                <p className="font-medium text-zinc-200">{r.engine}</p>
                <p className="text-zinc-400">{r.message}</p>
              </div>
            </div>
          ))}
        </div>
      </Card>
    </div>
  )
}
