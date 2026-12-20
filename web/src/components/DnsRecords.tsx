import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Copyable, ErrorText, Field, Input, Loading, Modal, Select, Table, Td, Toggle } from './ui'
import { api, useAction, useQuery } from '../lib/api'
import { relativeName, type DnsRecord, type ServerDomain } from '../lib/domains'
import { Sensitive, useMaskIps } from '../lib/privacy'

// DNS records: the records a user adds at their own DNS provider, and the
// record editor for Cloudflare domains (admins and domain owners).

/** The records to add at a DNS provider, with copy buttons. */
export function RecordsToAdd({ records, domain }: { records: DnsRecord[]; domain: string }) {
  const { t } = useTranslation('domains')
  const mask = useMaskIps()
  const value = (r: DnsRecord) =>
    r.type === 'SRV' ? t('records.srvValue', { priority: r.priority ?? 0, weight: r.weight ?? 0, port: r.port ?? 0, target: r.content }) : r.content
  return (
    <div className="overflow-x-auto rounded-xl border border-tint/10 bg-ink-900/60">
      <table className="w-full text-start text-xs">
        <thead className="text-zinc-500">
          <tr>
            <th className="px-3 py-2 text-start font-medium">{t('records.type')}</th>
            <th className="px-3 py-2 text-start font-medium">{t('records.name')}</th>
            <th className="px-3 py-2 text-start font-medium">{t('records.value')}</th>
          </tr>
        </thead>
        <tbody>
          {records.map((r) => (
            <tr key={`${r.type}${r.name}`} className="border-t border-tint/5 align-top">
              <td className="px-3 py-2">
                <Badge tone="ember">{r.type}</Badge>
              </td>
              <td className="px-3 py-2">
                <Copyable value={relativeName(r.name, domain)} />
                <div className="mt-0.5 font-mono text-[11px] text-zinc-500">{r.name}</div>
              </td>
              <td className="px-3 py-2 break-all">
                {r.type === 'SRV' ? (
                  <div className="space-y-0.5 font-mono text-zinc-300">
                    <div>{mask(value(r))}</div>
                  </div>
                ) : (
                  <Sensitive value={r.content} copy />
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

interface RecordsResponse {
  data: { zone: { id: number; domain: string; provider: string }; records: (DnsRecord & { managed_by: ServerDomain | null })[]; record_types: string[] }
}

/** Lists and edits the records of a Cloudflare domain; base is its /zones/{id} or /account/domains/{id} URL. */
export function ZoneRecords({ base, back }: { base: string; back: string }) {
  const { t } = useTranslation('domains')
  const url = `${base}/records`
  const q = useQuery<RecordsResponse>(url)
  const [editing, setEditing] = useState<DnsRecord | 'new' | null>(null)
  const [filter, setFilter] = useState('')
  const records = useMemo(() => {
    const f = filter.trim().toLowerCase()
    const list = q.data?.data.records ?? []
    return f ? list.filter((r) => `${r.type} ${r.name} ${r.content}`.toLowerCase().includes(f)) : list
  }, [q.data, filter])
  const backLink = (
    <Link to={back} className="text-sm text-ember-400 hover:underline">
      ← {t('admin.backToZones')}
    </Link>
  )
  if (!q.data) {
    return (
      <div className="space-y-4">
        {backLink}
        {q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />}
      </div>
    )
  }
  const zone = q.data.data.zone
  const value = (r: DnsRecord) => {
    if (r.type === 'SRV') return `${r.priority ?? 0} ${r.weight ?? 0} ${r.port ?? 0} ${r.content}`
    if (r.type === 'MX') return `${r.priority ?? 0} ${r.content}`
    return r.content
  }
  return (
    <div className="space-y-4">
      {backLink}
      <Card
        title={t('admin.recordsTitle', { domain: zone.domain })}
        actions={
          <Button size="sm" variant="primary" onClick={() => setEditing('new')}>
            {t('admin.addRecord')}
          </Button>
        }
      >
        <div className="space-y-4">
          <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t('admin.filter')} />
          {records.length === 0 ? (
            <p className="text-sm text-zinc-500">{t('admin.noRecords')}</p>
          ) : (
            <Table head={[t('admin.type'), t('admin.name'), t('admin.content'), t('admin.ttl'), '']}>
              {records.map((r) => (
                <tr key={r.id}>
                  <Td>
                    <Badge tone="ember">{r.type}</Badge>
                  </Td>
                  <Td>
                    <div className="font-mono text-xs break-all text-zinc-100">{r.name}</div>
                    {r.managed_by && (
                      <div className="mt-1 text-xs text-zinc-500" title={t('admin.managedHint')}>
                        {t('admin.managed', { server: r.managed_by.server_name ?? r.managed_by.name })}
                      </div>
                    )}
                  </Td>
                  <Td>
                    <div className="max-w-md font-mono text-xs break-all text-zinc-300">
                      <Sensitive value={value(r)} />
                    </div>
                    {r.proxied && (
                      <span className="mt-1 inline-block">
                        <Badge tone="amber">{t('admin.proxiedShort')}</Badge>
                      </span>
                    )}
                  </Td>
                  <Td className="text-xs text-zinc-400">{r.ttl === 1 ? t('admin.ttlAuto') : r.ttl}</Td>
                  <Td className="text-end whitespace-nowrap">
                    {!r.managed_by && (
                      <div className="flex justify-end gap-2">
                        <Button size="sm" onClick={() => setEditing(r)}>
                          {t('ui.edit', { ns: 'common' })}
                        </Button>
                        <ConfirmButton
                          label={t('ui.delete', { ns: 'common' })}
                          title={t('admin.deleteRecord')}
                          body={t('admin.deleteRecordBody', { type: r.type, name: r.name })}
                          onConfirm={async () => {
                            await api.del(`${url}/${encodeURIComponent(r.id)}`)
                            await q.reload()
                          }}
                        />
                      </div>
                    )}
                  </Td>
                </tr>
              ))}
            </Table>
          )}
        </div>
      </Card>
      {editing && (
        <RecordEditor
          url={url}
          domain={zone.domain}
          types={q.data.data.record_types}
          record={editing === 'new' ? null : editing}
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

function RecordEditor({
  url,
  domain,
  types,
  record,
  onClose,
  onSaved,
}: {
  url: string
  domain: string
  types: string[]
  record: DnsRecord | null
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const { t } = useTranslation('domains')
  const [type, setType] = useState(record?.type ?? 'A')
  const [name, setName] = useState(record ? relativeName(record.name, domain) : '')
  const [content, setContent] = useState(record?.content ?? '')
  const [ttl, setTtl] = useState(String(record?.ttl ?? 1))
  const [proxied, setProxied] = useState(record?.proxied ?? false)
  const [priority, setPriority] = useState(String(record?.priority ?? (type === 'MX' ? 10 : 0)))
  const [weight, setWeight] = useState(String(record?.weight ?? 5))
  const [port, setPort] = useState(String(record?.port ?? ''))
  const a = useAction()
  const proxiable = type === 'A' || type === 'AAAA' || type === 'CNAME'
  const n = (v: string) => (v.trim() === '' ? null : Number(v))
  const save = async () => {
    const body = { type, name, content, ttl: n(ttl), proxied: proxiable && proxied, priority: n(priority), weight: n(weight), port: n(port) }
    const ok = await a.run(() => (record ? api.put(`${url}/${encodeURIComponent(record.id)}`, body) : api.post(url, body)))
    if (ok) await onSaved()
  }
  return (
    <Modal open title={record ? t('admin.editRecord') : t('admin.addRecord')} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <div className="grid gap-4 sm:grid-cols-[8rem_1fr]">
          <Field label={t('admin.type')}>
            <Select value={type} onChange={(e) => setType(e.target.value)}>
              {types.map((x) => (
                <option key={x}>{x}</option>
              ))}
            </Select>
          </Field>
          <Field label={t('admin.name')} hint={t('admin.nameHint', { domain })}>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={type === 'SRV' ? '_minecraft._tcp.play' : 'www'} required />
          </Field>
        </div>
        <Field label={type === 'SRV' || type === 'CNAME' || type === 'MX' ? t('admin.target') : t('admin.content')}>
          <Input value={content} onChange={(e) => setContent(e.target.value)} required />
        </Field>
        {(type === 'SRV' || type === 'MX') && (
          <div className="grid grid-cols-3 gap-3">
            <Field label={t('admin.priority')}>
              <Input type="number" min={0} max={65535} value={priority} onChange={(e) => setPriority(e.target.value)} />
            </Field>
            {type === 'SRV' && (
              <>
                <Field label={t('admin.weight')}>
                  <Input type="number" min={0} max={65535} value={weight} onChange={(e) => setWeight(e.target.value)} />
                </Field>
                <Field label={t('admin.port')}>
                  <Input type="number" min={0} max={65535} value={port} onChange={(e) => setPort(e.target.value)} required />
                </Field>
              </>
            )}
          </div>
        )}
        <div className="max-w-xs">
          <Field label={t('admin.ttl')} hint={t('admin.ttlHint')}>
            <Input type="number" min={1} max={86400} value={ttl} onChange={(e) => setTtl(e.target.value)} />
          </Field>
        </div>
        {proxiable && <Toggle checked={proxied} onChange={setProxied} label={t('admin.proxied')} />}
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
