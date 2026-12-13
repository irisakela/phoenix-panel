import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router'
import { RecordsToAdd, ZoneRecords } from '../../components/DnsRecords'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, SuccessText } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { joinAddress, statusTone, type DnsZone, type DomainSettings, type ServerDomain } from '../../lib/domains'

// A user's own domains (Phoenix): connect them through Cloudflare or any
// DNS provider, prove they are theirs, and see where they are used.

const U = '/api/client/account/domains'

interface Response {
  data: { zones: DnsZone[]; domains: ServerDomain[]; settings: DomainSettings }
}

export function AccountDomains() {
  const { t } = useTranslation('domains')
  const q = useQuery<Response>(U)
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<DnsZone | null>(null)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const { zones, domains, settings } = q.data.data
  const full = zones.length >= settings.max_per_user
  return (
    <div className="space-y-6">
      <Card
        title={t('account.title')}
        actions={
          <Button size="sm" variant="primary" disabled={full} onClick={() => setAdding(true)}>
            {t('account.add')}
          </Button>
        }
      >
        <p className="text-sm text-zinc-400">{t('account.hint')}</p>
        {zones.length === 0 && (
          <div className="mt-4">
            <Empty title={t('account.empty')} body={t('account.emptyBody')} />
          </div>
        )}
      </Card>
      {zones.map((z) => (
        <ZoneCard
          key={z.id}
          zone={z}
          links={domains.filter((d) => d.zone_id === z.id)}
          onChanged={q.reload}
          onEdit={() => setEditing(z)}
        />
      ))}
      {adding && (
        <ConnectDomain
          onClose={() => setAdding(false)}
          onSaved={async () => {
            setAdding(false)
            await q.reload()
          }}
        />
      )}
      {editing && (
        <ZoneSettings
          zone={editing}
          onClose={() => setEditing(null)}
          onSaved={async () => {
            setEditing(null)
            await q.reload()
          }}
        />
      )}
    </div>
  )
}

function ZoneCard({ zone: z, links, onChanged, onEdit }: { zone: DnsZone; links: ServerDomain[]; onChanged: () => Promise<void>; onEdit: () => void }) {
  const { t } = useTranslation('domains')
  const a = useAction()
  const [checked, setChecked] = useState(false)
  const verify = async () => {
    setChecked(false)
    if (await a.run(() => api.post(`${U}/${z.id}/verify`))) await onChanged()
    else setChecked(true)
  }
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-mono">{z.domain}</span>
          <Badge tone={z.verified ? 'green' : 'amber'}>{z.verified ? t('account.verified') : t('account.unverified')}</Badge>
          <Badge>{t(`providers.${z.provider}`)}</Badge>
        </span>
      }
      actions={
        <>
          {z.provider === 'cloudflare' && (
            <Link to={`/account/domains/${z.id}`}>
              <Button size="sm">{t('account.records')}</Button>
            </Link>
          )}
          <Button size="sm" onClick={onEdit}>
            {t('account.edit')}
          </Button>
          <ConfirmButton
            label={t('account.remove')}
            title={t('account.removeTitle')}
            body={t('account.removeBody', { domain: z.domain, count: z.domains_count })}
            onConfirm={async () => {
              await api.del(`${U}/${z.id}`)
              await onChanged()
            }}
          />
        </>
      }
    >
      {!z.verified && z.verify_record ? (
        <div className="space-y-3">
          <h3 className="text-sm font-medium text-fg">{t('account.verifyTitle', { domain: z.domain })}</h3>
          <p className="text-sm text-zinc-400">{t('account.verifyBody')}</p>
          <RecordsToAdd records={[z.verify_record]} domain={z.domain} />
          {checked && <ErrorText>{a.error}</ErrorText>}
          <Button variant="primary" busy={a.busy} onClick={() => void verify()}>
            {t('account.verify')}
          </Button>
        </div>
      ) : links.length === 0 ? (
        <p className="text-sm text-zinc-400">{t('account.useIt')}</p>
      ) : (
        <ul className="space-y-2">
          {links.map((d) => (
            <li key={d.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
              <span className="font-mono text-zinc-100">{joinAddress(d)}</span>
              <Badge tone={statusTone[d.status]}>{t(`status.${d.status}`)}</Badge>
              <span className="text-xs text-zinc-500">{t(`kinds.${d.kind}`)}</span>
              {d.server_identifier && (
                <Link to={`/server/${d.server_identifier}/domains`} className="text-xs text-ember-400 hover:underline">
                  {d.server_name}
                </Link>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function ProviderChoice({ value, onChange }: { value: string; onChange: (v: 'manual' | 'cloudflare') => void }) {
  const { t } = useTranslation('domains')
  const opt = (id: 'manual' | 'cloudflare', title: string, body: string) => (
    <button
      type="button"
      onClick={() => onChange(id)}
      aria-pressed={value === id}
      className={`rounded-xl border p-3 text-start transition ${value === id ? 'border-ember-500 bg-ember-500/10' : 'border-tint/10 bg-tint/[0.02] hover:bg-tint/[0.05]'}`}
    >
      <div className="text-sm font-medium text-fg">{title}</div>
      <div className="mt-1 text-xs text-zinc-400">{body}</div>
    </button>
  )
  return (
    <fieldset>
      <legend className="mb-2 text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('account.how')}</legend>
      <div className="grid gap-3 sm:grid-cols-2">
        {opt('manual', t('account.manualTitle'), t('account.manualBody'))}
        {opt('cloudflare', t('account.cloudflareTitle'), t('account.cloudflareBody'))}
      </div>
    </fieldset>
  )
}

function ConnectDomain({ onClose, onSaved }: { onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('domains')
  const [domain, setDomain] = useState('')
  const [provider, setProvider] = useState<'manual' | 'cloudflare'>('manual')
  const [token, setToken] = useState('')
  const a = useAction()
  const save = async () => {
    if (await a.run(() => api.post(U, { domain, provider, credential: provider === 'cloudflare' ? token : null }))) await onSaved()
  }
  return (
    <Modal open title={t('account.add')} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <Field label={t('account.domain')} hint={t('account.domainHint')}>
          <Input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="mygame.net" required autoFocus />
        </Field>
        <ProviderChoice value={provider} onChange={setProvider} />
        {provider === 'cloudflare' && (
          <Field label={t('account.token')} hint={t('account.tokenHint')}>
            <Input type="password" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" required />
          </Field>
        )}
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t('ui.cancel', { ns: 'common' })}</Button>
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('account.add')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

function ZoneSettings({ zone, onClose, onSaved }: { zone: DnsZone; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('domains')
  const [provider, setProvider] = useState<'manual' | 'cloudflare'>(zone.provider)
  const [token, setToken] = useState('')
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const save = async () => {
    if (await a.run(() => api.patch(`${U}/${zone.id}`, { provider, credential: token || null }))) {
      setSaved(true)
      await onSaved()
    }
  }
  return (
    <Modal open title={t('account.editTitle', { domain: zone.domain })} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <ProviderChoice value={provider} onChange={setProvider} />
        {provider === 'cloudflare' && (
          <Field label={t('account.token')} hint={zone.provider === 'cloudflare' ? t('account.tokenKeep') : t('account.tokenHint')}>
            <Input type="password" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" required={zone.provider !== 'cloudflare'} />
          </Field>
        )}
        <ErrorText>{a.error}</ErrorText>
        {saved && <SuccessText>{t('admin.saved')}</SuccessText>}
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t('ui.cancel', { ns: 'common' })}</Button>
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export function AccountZoneRecords() {
  const { zoneId = '' } = useParams()
  return <ZoneRecords base={`${U}/${zoneId}`} back="/account/domains" />
}
