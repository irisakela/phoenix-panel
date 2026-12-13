import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Select, Table, Td } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { mib, relative } from '../../lib/format'
import { useServer } from './context'

interface SplitInfo {
  limits: { enabled: boolean; max_splits: number; min_memory: number; min_disk: number; min_cpu: number; max_memory: number; max_disk: number; max_cpu: number }
  can_split: boolean
  reason: string | null
  parent: { identifier: string; uuid: string; name: string } | null
  children: { uuid: string; identifier: string; name: string; memory: number; disk: number; cpu: number; database_limit: number | null; backup_limit: number; egg: string; created_at: string }[]
  available: { memory: number; disk: number; cpu: number; databases: number; backups: number; unlimited_cpu: boolean }
  current_egg: number
  eggs: { id: number; name: string }[]
  server: { memory: number; disk: number; cpu: number; database_limit: number | null; backup_limit: number }
}

export function Split() {
  const { t } = useTranslation('server')
  const { base, reload } = useServer()
  const q = useQuery<{ data: SplitInfo }>(`${base}/splits`)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  const refresh = async () => {
    await q.reload()
    await reload()
  }
  return (
    <div className="space-y-6">
      {d.parent && (
        <Card>
          <p className="text-sm text-zinc-300">
            {t('split.childOf')}{' '}
            <Link to={`/server/${d.parent.identifier}`} className="text-ember-400 hover:underline">
              {d.parent.name}
            </Link>
          </p>
        </Card>
      )}
      <div className="grid gap-6 lg:grid-cols-5">
        <div className="lg:col-span-3">
          {d.can_split ? (
            <SplitForm info={d} onDone={refresh} />
          ) : (
            <Card title={t('split.title')}>
              <p className="text-sm text-zinc-400">{d.reason}</p>
            </Card>
          )}
        </div>
        <div className="lg:col-span-2">
          <Card title={t('split.rules')}>
            <dl className="grid grid-cols-2 gap-3 text-sm">
              <Rule label={t('split.thisServer')} value={`${mib(d.server.memory, '∞')} · ${mib(d.server.disk, '∞')} · ${d.server.cpu ? `${d.server.cpu}%` : '∞'}`} wide />
              <Rule label={t('split.splitsUsed')} value={d.limits.max_splits > 0 ? `${d.children.length} / ${d.limits.max_splits}` : String(d.children.length)} />
              <Rule label={t('split.minSize')} value={`${mib(d.limits.min_memory, '0')} · ${mib(d.limits.min_disk, '0')} · ${d.limits.min_cpu}%`} />
              <Rule
                label={t('split.maxSize')}
                value={
                  d.limits.max_memory || d.limits.max_disk || d.limits.max_cpu
                    ? `${mib(d.limits.max_memory, '∞')} · ${mib(d.limits.max_disk, '∞')} · ${d.limits.max_cpu ? `${d.limits.max_cpu}%` : '∞'}`
                    : t('split.noMax')
                }
                wide
              />
            </dl>
            <p className="mt-4 text-xs text-zinc-500">{t('split.rulesHint')}</p>
          </Card>
        </div>
      </div>
      <Children info={d} onDone={refresh} />
    </div>
  )
}

function Rule({ label, value, wide }: { label: string; value: string; wide?: boolean }) {
  return (
    <div className={wide ? 'col-span-2' : ''}>
      <dt className="text-xs text-zinc-500">{label}</dt>
      <dd className="mt-0.5 text-zinc-200 tabular-nums">{value}</dd>
    </div>
  )
}

function SplitForm({ info, onDone }: { info: SplitInfo; onDone: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const navigate = useNavigate()
  const l = info.limits
  const av = info.available
  const [f, setF] = useState({
    name: '',
    egg_id: String(info.current_egg),
    memory: String(Math.min(Math.max(l.min_memory, 0), av.memory) || ''),
    disk: String(Math.min(Math.max(l.min_disk, 0), av.disk) || ''),
    cpu: String(av.unlimited_cpu ? l.min_cpu || '' : Math.min(Math.max(l.min_cpu, 1), av.cpu) || ''),
    databases: '0',
    backups: '0',
  })
  const a = useAction()
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value })
  const n = (v: string) => Number(v) || 0
  const after = {
    memory: info.server.memory - n(f.memory),
    disk: info.server.disk - n(f.disk),
    cpu: info.server.cpu ? info.server.cpu - n(f.cpu) : 0,
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    let created: { data: { identifier: string } } | undefined
    const ok = await a.run(async () => {
      created = await api.post<{ data: { identifier: string } }>(`${base}/splits`, {
        name: f.name,
        egg_id: n(f.egg_id) || null,
        memory: n(f.memory),
        disk: n(f.disk),
        cpu: n(f.cpu),
        databases: n(f.databases),
        backups: n(f.backups),
      })
    })
    if (ok && created) {
      await onDone()
      navigate(`/server/${created.data.identifier}`)
    }
  }
  const range = (min: number, max: number, unit: string) => t('split.range', { min: `${min}${unit}`, max: `${max}${unit}` })
  return (
    <Card title={t('split.title')}>
      <form className="space-y-4" onSubmit={submit}>
        <p className="text-sm text-zinc-400">{t('split.hint')}</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('split.name')}>
            <Input value={f.name} onChange={set('name')} required maxLength={191} placeholder={t('split.namePlaceholder')} />
          </Field>
          <Field label={t('split.egg')}>
            <Select value={f.egg_id} onChange={set('egg_id')}>
              {info.eggs.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                  {e.id === info.current_egg ? ` (${t('split.sameEgg')})` : ''}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('split.memory')} hint={range(l.min_memory, av.memory, ' MB')}>
            <Input type="number" min={l.min_memory} max={av.memory} value={f.memory} onChange={set('memory')} required />
          </Field>
          <Field label={t('split.disk')} hint={range(l.min_disk, av.disk, ' MB')}>
            <Input type="number" min={l.min_disk} max={av.disk} value={f.disk} onChange={set('disk')} required />
          </Field>
          <Field label={t('split.cpu')} hint={av.unlimited_cpu ? t('split.cpuUnlimited') : range(Math.max(l.min_cpu, 1), av.cpu, '%')}>
            <Input type="number" min={0} value={f.cpu} onChange={set('cpu')} required />
          </Field>
          <div className="grid grid-cols-2 gap-4">
            <Field label={t('split.databases')} hint={t('split.upTo', { count: av.databases })}>
              <Input type="number" min={0} max={av.databases} value={f.databases} onChange={set('databases')} disabled={av.databases === 0} />
            </Field>
            <Field label={t('split.backups')} hint={t('split.upTo', { count: av.backups })}>
              <Input type="number" min={0} max={av.backups} value={f.backups} onChange={set('backups')} disabled={av.backups === 0} />
            </Field>
          </div>
        </div>
        <div className="rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-3 text-xs text-zinc-400">
          {t('split.after', {
            memory: mib(Math.max(after.memory, 0), '∞'),
            disk: mib(Math.max(after.disk, 0), '∞'),
            cpu: info.server.cpu ? `${Math.max(after.cpu, 0)}%` : '∞',
          })}
        </div>
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('split.submit')}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function Children({ info, onDone }: { info: SplitInfo; onDone: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const { base } = useServer()
  return (
    <Card title={t('split.children')}>
      {info.children.length === 0 ? (
        <Empty title={t('split.noChildren')} body={t('split.noChildrenBody')} />
      ) : (
        <Table head={[t('split.name'), t('split.egg'), t('split.memory'), t('split.disk'), t('split.cpu'), t('split.created'), '']}>
          {info.children.map((c) => (
            <tr key={c.uuid}>
              <Td>
                <Link to={`/server/${c.identifier}`} className="text-zinc-100 hover:text-ember-400">
                  {c.name}
                </Link>
              </Td>
              <Td>{c.egg}</Td>
              <Td className="tabular-nums">{mib(c.memory, '∞')}</Td>
              <Td className="tabular-nums">{mib(c.disk, '∞')}</Td>
              <Td className="tabular-nums">{c.cpu ? `${c.cpu}%` : '∞'}</Td>
              <Td>{relative(c.created_at)}</Td>
              <Td className="text-end">
                <ConfirmButton
                  label={t('split.merge')}
                  title={t('split.mergeTitle', { name: c.name })}
                  body={t('split.mergeBody', { name: c.name })}
                  confirm={t('split.merge')}
                  onConfirm={async () => {
                    await api.del(`${base}/splits/${c.identifier}`)
                    await onDone()
                  }}
                />
              </Td>
            </tr>
          ))}
        </Table>
      )}
    </Card>
  )
}
