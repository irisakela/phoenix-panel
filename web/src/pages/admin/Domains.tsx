import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router'
import { ZoneRecords } from '../../components/DnsRecords'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, SuccessText, Table, Td, Toggle } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { joinAddress, statusTone, type DnsZone, type DomainSettings, type ServerDomain } from '../../lib/domains'
import { P, type Data } from './common'

// The domain manager's admin pages: every connected domain (users' own and
// panel domains), its settings, every server domain, and the record editor
// for Cloudflare domains.

interface Overview {
  zones: DnsZone[]
  domains: ServerDomain[]
  settings: DomainSettings
}

const D = `${P}/domains`

export function AdminDomains() {
  const { t } = useTranslation('domains')
  const q = useQuery<Data<Overview>>(D)
  const [editing, setEditing] = useState<DnsZone | 'new' | null>(null)
  const a = useAction()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data

  return (
    <div className="space-y-6">
      <Card
        title={t('admin.zonesTitle')}
        actions={
          <Button size="sm" variant="primary" onClick={() => setEditing('new')}>
            {t('admin.addZone')}
          </Button>
        }
      >
        <p className="mb-4 text-sm text-zinc-400">{t('admin.zonesHint')}</p>
        {d.zones.length === 0 ? (
          <Empty title={t('admin.noZones')} body={t('admin.noZonesBody')} />
        ) : (
          <Table head={[t('admin.domain'), t('admin.owner'), t('admin.provider'), t('admin.status'), t('admin.serverDomains'), '']}>
            {d.zones.map((z) => (
              <tr key={z.id}>
                <Td>
                  <span className="font-mono text-sm text-zinc-100">{z.domain}</span>
                </Td>
                <Td className="text-sm">{z.owner_id ? (z.owner_name ?? `#${z.owner_id}`) : <Badge tone="ember">{t('admin.panelOwned')}</Badge>}</Td>
                <Td className="text-xs text-zinc-400">{t(`providers.${z.provider}`)}</Td>
                <Td>
                  <Badge tone={z.verified ? 'green' : 'amber'}>{z.verified ? t('account.verified') : t('account.unverified')}</Badge>
                </Td>
                <Td>{z.domains_count}</Td>
                <Td className="text-end whitespace-nowrap">
                  <div className="flex justify-end gap-2">
                    {z.provider === 'cloudflare' && (
                      <Link to={`/admin/domains/${z.id}`}>
                        <Button size="sm">{t('admin.records')}</Button>
                      </Link>
                    )}
                    {!z.owner_id && (
                      <Button size="sm" onClick={() => setEditing(z)}>
                        {t('ui.edit', { ns: 'common' })}
                      </Button>
                    )}
                    <ConfirmButton
                      label={t('ui.delete', { ns: 'common' })}
                      title={t('admin.deleteZone')}
                      body={t('admin.deleteZoneBody', { domain: z.domain })}
                      onConfirm={async () => {
                        await api.del(`${D}/zones/${z.id}`)
                        await q.reload()
                      }}
                    />
                  </div>
                </Td>
              </tr>
            ))}
          </Table>
        )}
      </Card>

      <SettingsCard settings={d.settings} onSaved={q.reload} />

      <Card title={t('admin.serversTitle')}>
        <ErrorText>{a.error}</ErrorText>
        {d.domains.length === 0 ? (
          <p className="text-sm text-zinc-500">{t('admin.serversEmpty')}</p>
        ) : (
          <Table head={[t('server.domain'), t('admin.server'), t('server.kind'), '']}>
            {d.domains.map((x) => (
              <tr key={x.id}>
                <Td>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-sm text-zinc-100">{joinAddress(x)}</span>
                    <Badge tone={statusTone[x.status]}>{t(`status.${x.status}`)}</Badge>
                  </div>
                  {x.last_error && <p className="mt-1 text-xs text-rose-300">{x.last_error}</p>}
                </Td>
                <Td>
                  {x.server_identifier ? (
                    <Link to={`/server/${x.server_identifier}/domains`} className="text-zinc-200 hover:text-ember-400">
                      {x.server_name}
                    </Link>
                  ) : (
                    <span className="text-zinc-500">—</span>
                  )}
                </Td>
                <Td className="text-xs text-zinc-400">
                  {t(`kinds.${x.kind}`)}
                  {x.kind === 'website' && x.https ? ' · HTTPS' : ''}
                </Td>
                <Td className="text-end whitespace-nowrap">
                  <div className="flex justify-end gap-2">
                    <Button size="sm" busy={a.busy} onClick={() => void a.run(async () => (await api.post(`${D}/server-domains/${x.id}/sync`), await q.reload()))}>
                      {t('server.sync')}
                    </Button>
                    <ConfirmButton
                      label={t('server.remove')}
                      title={t('server.removeTitle')}
                      body={t('server.removeBody', { name: x.name })}
                      onConfirm={async () => {
                        await api.del(`${D}/server-domains/${x.id}`)
                        await q.reload()
                      }}
                    />
                  </div>
                </Td>
              </tr>
            ))}
          </Table>
        )}
      </Card>

      {editing && (
        <PanelZoneEditor
          zone={editing === 'new' ? null : editing}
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

function SettingsCard({ settings, onSaved }: { settings: DomainSettings; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('domains')
  const [enabled, setEnabled] = useState(settings.enabled)
  const [own, setOwn] = useState(settings.user_domains)
  const [perServer, setPerServer] = useState(String(settings.max_per_server))
  const [perUser, setPerUser] = useState(String(settings.max_per_user))
  const [address, setAddress] = useState(settings.panel_address)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const save = async () => {
    setSaved(false)
    const ok = await a.run(() =>
      api.patch(`${P}/settings/phoenix`, {
        'phoenix:domains:enabled': enabled ? 'true' : 'false',
        'phoenix:domains:user_domains': own ? 'true' : 'false',
        'phoenix:domains:max_per_server': perServer,
        'phoenix:domains:max_per_user': perUser,
        'phoenix:domains:panel_address': address,
      }),
    )
    if (ok) {
      setSaved(true)
      await onSaved()
    }
  }
  return (
    <Card title={t('admin.settingsTitle')}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <Toggle checked={enabled} onChange={setEnabled} label={t('admin.enabled')} />
        <Toggle checked={own} onChange={setOwn} label={t('admin.userDomains')} />
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label={t('admin.maxPerServer')}>
            <Input type="number" min={0} max={100} value={perServer} onChange={(e) => setPerServer(e.target.value)} required />
          </Field>
          <Field label={t('admin.maxPerUser')}>
            <Input type="number" min={0} max={100} value={perUser} onChange={(e) => setPerUser(e.target.value)} required />
          </Field>
          <Field label={t('admin.panelAddress')} hint={t('admin.panelAddressHint', { host: settings.panel_target || '—' })}>
            <Input value={address} onChange={(e) => setAddress(e.target.value)} placeholder={settings.panel_target} />
          </Field>
        </div>
        <p className={`text-xs ${settings.https_available ? 'text-emerald-300' : 'text-amber-300'}`}>
          {settings.https_available ? t('admin.httpsOn') : t('admin.httpsOff')}
        </p>
        <ErrorText>{a.error}</ErrorText>
        {saved && <SuccessText>{t('admin.saved')}</SuccessText>}
        <Button type="submit" variant="primary" busy={a.busy}>
          {t('admin.save')}
        </Button>
      </form>
    </Card>
  )
}

function PanelZoneEditor({ zone, onClose, onSaved }: { zone: DnsZone | null; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('domains')
  const [domain, setDomain] = useState(zone?.domain ?? '')
  const [credential, setCredential] = useState('')
  const [allow, setAllow] = useState(zone?.allow_servers ?? true)
  const a = useAction()
  const save = async () => {
    const ok = await a.run(() =>
      zone
        ? api.patch(`${D}/zones/${zone.id}`, { credential: credential || null, allow_servers: allow })
        : api.post(`${D}/zones`, { domain, provider: 'cloudflare', credential, allow_servers: allow }),
    )
    if (ok) await onSaved()
  }
  return (
    <Modal open title={zone ? t('admin.editZone') : t('admin.addZone')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <Field label={t('admin.domain')}>
          <Input value={domain} onChange={(e) => setDomain(e.target.value)} placeholder="example.com" disabled={!!zone} required />
        </Field>
        <Field label={t('admin.credential')} hint={zone ? t('admin.credentialKeep') : t('admin.credentialHint')}>
          <Input type="password" value={credential} onChange={(e) => setCredential(e.target.value)} autoComplete="off" required={!zone} />
        </Field>
        <Toggle checked={allow} onChange={setAllow} label={t('admin.allowServers')} />
        <ErrorText>{a.error}</ErrorText>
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

export function AdminZoneRecords() {
  const { zoneId = '' } = useParams()
  return <ZoneRecords base={`${D}/zones/${zoneId}`} back="/admin/domains" />
}
