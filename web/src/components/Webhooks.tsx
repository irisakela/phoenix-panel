import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, ConfirmButton, Copyable, Empty, ErrorText, Field, Input, Loading, Modal, Select, Table, Td, Toggle } from './ui'
import { api, useAction, useQuery } from '../lib/api'
import { dateTime, relative } from '../lib/format'

// Lists and edits alert webhooks. Used by the admin settings (panel-wide
// webhooks) and a server's Alerts tab (that server's webhooks); endpoint is
// the matching /alerts/webhooks URL.

export interface Webhook {
  id: number
  name: string
  url_hint: string
  format: 'discord' | 'json'
  events: string[]
  cpu_threshold: number | null
  memory_threshold: number | null
  disk_threshold: number | null
  enabled: boolean
  last_sent_at: string | null
  last_status: number | null
  last_error: string | null
  secret?: string
}

interface Defaults {
  enabled: boolean
  server_webhooks: boolean
  cpu: number
  memory: number
  disk: number
}

interface Response {
  data: {
    webhooks: Webhook[]
    recent: { id: number; event: string; title: string; message: string; created_at: string }[]
    defaults: Defaults
    events: string[]
    max_webhooks: number
  }
}

const eventTone: Record<string, 'red' | 'amber' | 'green' | 'zinc'> = {
  server_crash: 'red',
  node_offline: 'red',
  high_usage: 'amber',
  node_online: 'green',
  server_activity: 'zinc',
}

/** Events a webhook can subscribe to, in the order the form shows them. */
const EVENTS = ['crash', 'usage', 'node', 'power', 'backup', 'access', 'changes'] as const

export function Webhooks({ endpoint, hint }: { endpoint: string; hint: string }) {
  const { t } = useTranslation('monitoring')
  const q = useQuery<Response>(endpoint)
  const [editing, setEditing] = useState<Webhook | 'new' | null>(null)
  const [tested, setTested] = useState<Record<number, string>>({})
  const a = useAction()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  const full = d.webhooks.length >= d.max_webhooks

  const test = async (h: Webhook) => {
    let msg = ''
    await a.run(async () => {
      const r = await api.post<{ data: { status: number; error?: string } }>(`${endpoint}/${h.id}/test`)
      msg = r.data.error ?? t('alerts.testSent', { status: r.data.status })
    })
    setTested((x) => ({ ...x, [h.id]: msg }))
    await q.reload()
  }

  return (
    <div className="space-y-6">
      <Card
        title={t('alerts.title')}
        actions={
          <Button variant="primary" size="sm" disabled={full} onClick={() => setEditing('new')}>
            {t('alerts.add')}
          </Button>
        }
      >
        <div className="space-y-4">
          <p className="text-sm text-zinc-400">{hint}</p>
          {!d.defaults.enabled && <p className="text-sm text-amber-300">{t('alerts.off')}</p>}
          {full && <p className="text-xs text-zinc-500">{t('alerts.limitReached', { max: d.max_webhooks })}</p>}
          <ErrorText>{a.error}</ErrorText>
          {d.webhooks.length === 0 ? (
            <Empty title={t('alerts.empty')} body={t('alerts.emptyBody')} />
          ) : (
            <div className="pt-1">
              <Table head={[t('alerts.name'), t('alerts.events'), t('alerts.lastSent'), '']}>
                {d.webhooks.map((h) => (
                  <tr key={h.id}>
                    <Td>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium text-zinc-100">{h.name}</span>
                        <Badge tone={h.enabled ? 'green' : 'zinc'}>{h.enabled ? t('alerts.enabled') : t('alerts.paused')}</Badge>
                      </div>
                      <div className="mt-0.5 truncate text-xs text-zinc-500">
                        {t(`alerts.formats.${h.format}`)} · {h.url_hint}
                      </div>
                    </Td>
                    <Td className="text-xs text-zinc-400">{h.events.map((e) => t(`alerts.eventNames.${e as 'crash'}`, { defaultValue: e })).join(', ')}</Td>
                    <Td className="text-xs">
                      {h.last_sent_at ? (
                        <span className={h.last_error ? 'text-rose-300' : 'text-zinc-400'} title={h.last_error ?? dateTime(h.last_sent_at)}>
                          {h.last_error ? `${t('alerts.failed')} · ` : ''}
                          {relative(h.last_sent_at)}
                        </span>
                      ) : (
                        <span className="text-zinc-500">{t('alerts.never')}</span>
                      )}
                      {tested[h.id] && <div className="mt-0.5 text-zinc-500">{tested[h.id]}</div>}
                    </Td>
                    <Td className="text-end whitespace-nowrap">
                      <div className="flex justify-end gap-2">
                        <Button size="sm" onClick={() => void test(h)} busy={a.busy}>
                          {t('alerts.test')}
                        </Button>
                        <Button size="sm" onClick={() => setEditing(h)}>
                          {t('ui.edit', { ns: 'common' })}
                        </Button>
                        <ConfirmButton
                          label={t('ui.delete', { ns: 'common' })}
                          title={t('alerts.delete')}
                          body={t('alerts.deleteBody', { name: h.name })}
                          onConfirm={async () => {
                            await api.del(`${endpoint}/${h.id}`)
                            await q.reload()
                          }}
                        />
                      </div>
                    </Td>
                  </tr>
                ))}
              </Table>
            </div>
          )}
        </div>
      </Card>
      <Card title={t('alerts.recent')}>
        {d.recent.length === 0 ? (
          <p className="text-sm text-zinc-500">{t('alerts.recentEmpty')}</p>
        ) : (
          <ul className="space-y-3">
            {d.recent.map((r) => (
              <li key={r.id} className="flex gap-3">
                <span className="mt-0.5 shrink-0">
                  <Badge tone={eventTone[r.event] ?? 'zinc'}>{t(`alerts.kinds.${r.event as 'server_crash'}`, { defaultValue: r.event })}</Badge>
                </span>
                <div className="min-w-0">
                  <p className="text-sm text-zinc-200">{r.message}</p>
                  <p className="text-xs text-zinc-500" title={dateTime(r.created_at)}>
                    {relative(r.created_at)}
                  </p>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {editing && (
        <Editor
          endpoint={endpoint}
          hook={editing === 'new' ? null : editing}
          defaults={d.defaults}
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

function Editor({
  endpoint,
  hook,
  defaults,
  onClose,
  onSaved,
}: {
  endpoint: string
  hook: Webhook | null
  defaults: Defaults
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const { t } = useTranslation('monitoring')
  const [name, setName] = useState(hook?.name ?? '')
  const [url, setUrl] = useState('')
  const [format, setFormat] = useState<string>(hook?.format ?? 'discord')
  const [events, setEvents] = useState<string[]>(hook?.events ?? ['crash', 'usage', 'node'])
  const [cpu, setCpu] = useState(hook?.cpu_threshold?.toString() ?? '')
  const [memory, setMemory] = useState(hook?.memory_threshold?.toString() ?? '')
  const [disk, setDisk] = useState(hook?.disk_threshold?.toString() ?? '')
  const [enabled, setEnabled] = useState(hook?.enabled ?? true)
  const a = useAction()
  const num = (v: string) => (v.trim() === '' ? null : Number(v))
  const save = async () => {
    const body = { name, url, format, events, enabled, cpu_threshold: num(cpu), memory_threshold: num(memory), disk_threshold: num(disk) }
    if (await a.run(() => (hook ? api.patch(`${endpoint}/${hook.id}`, body) : api.post(endpoint, body)))) {
      await onSaved()
    }
  }
  const toggle = (e: string, on: boolean) => setEvents((x) => (on ? [...x.filter((y) => y !== e), e] : x.filter((y) => y !== e)))
  return (
    <Modal open title={hook ? t('alerts.edit') : t('alerts.add')} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('alerts.name')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('alerts.namePlaceholder')} maxLength={191} required />
          </Field>
          <Field label={t('alerts.format')}>
            <Select value={format} onChange={(e) => setFormat(e.target.value)}>
              <option value="discord">{t('alerts.formats.discord')}</option>
              <option value="json">{t('alerts.formats.json')}</option>
            </Select>
          </Field>
        </div>
        <Field label={t('alerts.url')} hint={hook ? `${t('alerts.urlKeep')} (${hook.url_hint})` : format === 'discord' ? t('alerts.urlHint') : undefined}>
          <Input
            type="url"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder="https://discord.com/api/webhooks/…"
            autoComplete="off"
            required={!hook}
          />
        </Field>
        <fieldset>
          <legend className="mb-2 text-sm text-zinc-300">{t('alerts.events')}</legend>
          <div className="space-y-2">
            {EVENTS.map((e) => (
              <Toggle key={e} checked={events.includes(e)} onChange={(on) => toggle(e, on)} label={t(`alerts.eventNames.${e}`)} />
            ))}
          </div>
        </fieldset>
        {events.includes('usage') && (
          <fieldset>
            <legend className="mb-1 text-sm text-zinc-300">{t('alerts.thresholds')}</legend>
            <p className="mb-3 text-xs text-zinc-500">{t('alerts.thresholdsHint', { cpu: defaults.cpu, memory: defaults.memory, disk: defaults.disk })}</p>
            <div className="grid grid-cols-3 gap-3">
              <Field label={t('graphs.cpu')}>
                <Input type="number" min={1} max={100} value={cpu} onChange={(e) => setCpu(e.target.value)} placeholder={String(defaults.cpu)} />
              </Field>
              <Field label={t('graphs.memory')}>
                <Input type="number" min={1} max={100} value={memory} onChange={(e) => setMemory(e.target.value)} placeholder={String(defaults.memory)} />
              </Field>
              <Field label={t('graphs.disk')}>
                <Input type="number" min={1} max={100} value={disk} onChange={(e) => setDisk(e.target.value)} placeholder={String(defaults.disk)} />
              </Field>
            </div>
          </fieldset>
        )}
        {format === 'json' && (
          <Field label={t('alerts.secret')} hint={t('alerts.secretHint')}>
            {hook?.secret ? <Copyable value={hook.secret} /> : <p className="text-xs text-zinc-500">{t('alerts.secretAfterSave')}</p>}
          </Field>
        )}
        <Toggle checked={enabled} onChange={setEnabled} label={t('alerts.enabled')} />
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end gap-2">
          <Button onClick={onClose}>{t('ui.cancel', { ns: 'common' })}</Button>
          <Button type="submit" variant="primary" busy={a.busy} disabled={events.length === 0}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
