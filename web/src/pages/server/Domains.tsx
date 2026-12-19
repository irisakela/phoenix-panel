import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { RecordsToAdd } from '../../components/DnsRecords'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Select, Toggle } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { joinAddress, statusTone, type DomainSettings, type ServerDomain } from '../../lib/domains'
import { relative } from '../../lib/format'
import { Sensitive, useMaskIps } from '../../lib/privacy'
import { useServer } from './context'

// The domain manager (Phoenix): host names of the user's own domains (or
// panel domains) linked to this server, as a game address or a website.

interface Alloc {
  id: number
  ip: string
  alias: string | null
  port: number
  primary: boolean
}

interface Response {
  data: {
    domains: ServerDomain[]
    zones: { id: number; domain: string; own: boolean; provider: string }[]
    allocations: Alloc[]
    services: { id: string; name: string; label: string }[]
    max_domains: number
    can_write: boolean
    settings: DomainSettings
  }
}

const addr = (x: Alloc) => `${x.alias ?? x.ip}:${x.port}`

export function Domains() {
  const { t } = useTranslation('domains')
  const { base } = useServer()
  const endpoint = `${base}/domains`
  const q = useQuery<Response>(endpoint)
  const [adding, setAdding] = useState(false)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  const full = d.domains.length >= d.max_domains

  return (
    <div className="space-y-6">
      <Card
        title={t('server.title')}
        actions={
          d.can_write && (
            <Button variant="primary" size="sm" disabled={full || d.zones.length === 0} onClick={() => setAdding(true)}>
              {t('server.add')}
            </Button>
          )
        }
      >
        <div className="space-y-4">
          <p className="text-sm text-zinc-400">{t('server.hint')}</p>
          {d.zones.length === 0 && (
            <div className="flex flex-wrap items-center gap-3 rounded-xl border border-tint/10 bg-tint/[0.02] p-3 text-sm text-zinc-300">
              {t('server.noZones')}
              {d.settings.user_domains && (
                <Link to="/account/domains">
                  <Button size="sm" variant="primary">
                    {t('server.connectOwn')}
                  </Button>
                </Link>
              )}
            </div>
          )}
          {!d.can_write && <p className="text-xs text-zinc-500">{t('server.readOnly')}</p>}
          {full && d.can_write && <p className="text-xs text-zinc-500">{t('server.limitReached', { max: d.max_domains })}</p>}
          {d.domains.length === 0 && <Empty title={t('server.empty')} body={t('server.emptyBody')} />}
        </div>
      </Card>
      {d.domains.map((x) => (
        <DomainCard key={x.id} domain={x} endpoint={endpoint} canWrite={d.can_write} services={d.services} onChanged={q.reload} />
      ))}
      {adding && (
        <AddDomain
          endpoint={endpoint}
          data={d}
          onClose={() => setAdding(false)}
          onSaved={async () => {
            setAdding(false)
            await q.reload()
          }}
        />
      )}
    </div>
  )
}

function DomainCard({
  domain: x,
  endpoint,
  canWrite,
  services,
  onChanged,
}: {
  domain: ServerDomain
  endpoint: string
  canWrite: boolean
  services: Response['data']['services']
  onChanged: () => Promise<void>
}) {
  const { t } = useTranslation('domains')
  const a = useAction()
  const mask = useMaskIps()
  const service = services.find((s) => s.id === x.srv_service)
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <Sensitive value={joinAddress(x)} copy />
          <Badge tone={statusTone[x.status]}>{t(`status.${x.status}`)}</Badge>
          <Badge>{t(`kinds.${x.kind}`)}</Badge>
          {x.kind === 'website' && x.https && <Badge tone="green">HTTPS</Badge>}
        </span>
      }
      actions={
        canWrite && (
          <>
            {x.kind === 'website' && x.status === 'active' && (
              <a href={x.address} target="_blank" rel="noreferrer">
                <Button size="sm">{t('server.open')}</Button>
              </a>
            )}
            <Button size="sm" busy={a.busy} onClick={() => void a.run(async () => (await api.post(`${endpoint}/${x.id}/sync`), await onChanged()))}>
              {x.manual ? t('server.sync') : t('server.syncCloudflare')}
            </Button>
            <ConfirmButton
              label={t('server.remove')}
              title={t('server.removeTitle')}
              body={x.manual ? t('server.removeBodyManual', { name: x.name }) : t('server.removeBody', { name: x.name })}
              onConfirm={async () => {
                await api.del(`${endpoint}/${x.id}`)
                await onChanged()
              }}
            />
          </>
        )
      }
    >
      <div className="space-y-3">
        <ErrorText>{a.error}</ErrorText>
        <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-3">
          <div>
            <dt className="text-xs text-zinc-500">{t('server.pointsTo')}</dt>
            <dd className="font-mono text-zinc-200">
              {x.kind === 'website' ? `:${x.port}` : x.record_type ? mask(`${x.record_type} ${x.target}`) : '—'}
            </dd>
          </div>
          {x.kind === 'game' && (
            <div>
              <dt className="text-xs text-zinc-500">{t('server.service')}</dt>
              <dd className="text-zinc-200">{service ? `${service.name}` : t('server.serviceNone')}</dd>
            </div>
          )}
          {x.synced_at && (
            <div>
              <dt className="text-xs text-zinc-500">{t('server.checked')}</dt>
              <dd className="text-zinc-200">{relative(x.synced_at)}</dd>
            </div>
          )}
        </dl>
        {x.last_error && <p className={`text-sm ${x.status === 'waiting' ? 'text-amber-300' : 'text-rose-300'}`}>{x.last_error}</p>}
        {x.records.length > 0 && (
          <div className="space-y-2">
            <p className="text-xs text-zinc-400">{x.manual ? t('server.addRecords') : t('server.addRecordsCloudflare')}</p>
            <RecordsToAdd records={x.records} domain={x.zone} />
          </div>
        )}
      </div>
    </Card>
  )
}

function KindChoice({ value, onChange }: { value: 'game' | 'website'; onChange: (v: 'game' | 'website') => void }) {
  const { t } = useTranslation('domains')
  const opt = (id: 'game' | 'website', body: string) => (
    <button
      type="button"
      onClick={() => onChange(id)}
      aria-pressed={value === id}
      className={`rounded-xl border p-3 text-start transition ${value === id ? 'border-ember-500 bg-ember-500/10' : 'border-tint/10 bg-tint/[0.02] hover:bg-tint/[0.05]'}`}
    >
      <div className="text-sm font-medium text-fg">{t(`kinds.${id}`)}</div>
      <div className="mt-1 text-xs text-zinc-400">{body}</div>
    </button>
  )
  return (
    <fieldset>
      <legend className="mb-2 text-xs font-medium tracking-wide text-zinc-400 uppercase">{t('server.what')}</legend>
      <div className="grid gap-3 sm:grid-cols-2">
        {opt('game', t('server.gameBody'))}
        {opt('website', t('server.websiteBody'))}
      </div>
    </fieldset>
  )
}

function AddDomain({ endpoint, data, onClose, onSaved }: { endpoint: string; data: Response['data']; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('domains')
  const [kind, setKind] = useState<'game' | 'website'>('game')
  const mask = useMaskIps()
  const [sub, setSub] = useState('play')
  const [zone, setZone] = useState(String(data.zones[0]?.id ?? ''))
  const nonPrimary = data.allocations.find((x) => !x.primary)
  const [alloc, setAlloc] = useState('')
  const [service, setService] = useState(data.services[0]?.id ?? '')
  const [https, setHttps] = useState(data.settings.https_available)
  const a = useAction()
  const primary = data.allocations.find((x) => x.primary)
  const websiteAlloc = alloc || String(primary?.id ?? '')
  const z = data.zones.find((x) => String(x.id) === zone)
  const host = sub.trim() ? `${sub.trim().toLowerCase()}.${z?.domain ?? ''}` : (z?.domain ?? '')
  const changeKind = (k: 'game' | 'website') => {
    setKind(k)
    if (k === 'website') {
      if (sub === 'play') setSub('map')
      if (!alloc && nonPrimary) setAlloc(String(nonPrimary.id))
    } else if (sub === 'map') setSub('play')
  }
  const save = async () => {
    const body = {
      kind,
      zone_id: Number(zone),
      subdomain: sub.trim().toLowerCase(),
      allocation_id: alloc ? Number(alloc) : null,
      srv_service: kind === 'game' ? service || null : null,
      https: kind === 'website' && https,
    }
    if (await a.run(() => api.post(endpoint, body))) await onSaved()
  }
  const own = data.zones.filter((x) => x.own)
  const panel = data.zones.filter((x) => !x.own)
  return (
    <Modal open title={t('server.add')} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <KindChoice value={kind} onChange={changeKind} />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('server.subdomain')} hint={z?.own ? t('server.subdomainHint') : t('server.subdomainPanelHint')}>
            <Input value={sub} onChange={(e) => setSub(e.target.value)} placeholder="play" maxLength={120} required={!z?.own} />
          </Field>
          <Field label={t('server.zone')}>
            <Select value={zone} onChange={(e) => setZone(e.target.value)}>
              {own.length > 0 && (
                <optgroup label={t('server.own')}>
                  {own.map((x) => (
                    <option key={x.id} value={x.id}>
                      .{x.domain}
                    </option>
                  ))}
                </optgroup>
              )}
              {panel.length > 0 && (
                <optgroup label={t('server.panel')}>
                  {panel.map((x) => (
                    <option key={x.id} value={x.id}>
                      .{x.domain}
                    </option>
                  ))}
                </optgroup>
              )}
            </Select>
          </Field>
        </div>
        {host && (
          <p className="text-sm text-zinc-300">
            {t('server.joinWith')}:{' '}
            <span className="font-mono text-ember-400">{kind === 'website' ? `${https ? 'https' : 'http'}://${host}` : host}</span>
          </p>
        )}
        {kind === 'game' ? (
          <>
            <Field label={t('server.allocation')} hint={t('server.allocationHint')}>
              <Select value={alloc} onChange={(e) => setAlloc(e.target.value)}>
                <option value="">{t('server.primaryAllocation', { address: primary ? mask(addr(primary)) : '—' })}</option>
                {data.allocations.map((x) => (
                  <option key={x.id} value={x.id}>
                    {mask(addr(x))}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t('server.service')} hint={t('server.serviceHint')}>
              <Select value={service} onChange={(e) => setService(e.target.value)}>
                {data.services.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name} ({s.label})
                  </option>
                ))}
                <option value="">{t('server.serviceNone')}</option>
              </Select>
            </Field>
          </>
        ) : (
          <>
            <Field label={t('server.websitePort')} hint={t('server.websitePortHint')}>
              <Select value={websiteAlloc} onChange={(e) => setAlloc(e.target.value)}>
                {data.allocations.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.port}
                    {x.primary ? ` (${t('server.primary')})` : ''}
                  </option>
                ))}
              </Select>
            </Field>
            {data.settings.https_available ? (
              <div className="space-y-1">
                <Toggle checked={https} onChange={setHttps} label={t('server.httpsLabel')} />
                <p className="text-xs text-zinc-500">{t('server.httpsHint')}</p>
              </div>
            ) : (
              <p className="text-xs text-amber-300">{t('server.httpsUnavailable')}</p>
            )}
          </>
        )}
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t('ui.cancel', { ns: 'common' })}</Button>
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('server.add')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
