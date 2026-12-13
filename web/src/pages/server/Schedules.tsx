import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Select, Table, Td, Textarea, Toggle } from '../../components/ui'
import { api, useAction, useQuery, type Item, type List } from '../../lib/api'
import { dateTime, relative } from '../../lib/format'
import { useServer } from './context'

interface Task {
  id: number
  sequence_id: number
  action: 'command' | 'power' | 'backup'
  payload: string
  time_offset: number
  is_queued: boolean
  continue_on_failure: boolean
}

interface Schedule {
  id: number
  name: string
  cron: { day_of_week: string; day_of_month: string; hour: string; minute: string; month: string }
  is_active: boolean
  is_processing: boolean
  only_when_online: boolean
  last_run_at: string | null
  next_run_at: string | null
  relationships: { tasks: { data: Item<Task>[] } }
}

const cronText = (c: Schedule['cron']) => `${c.minute} ${c.hour} ${c.day_of_month} ${c.month} ${c.day_of_week}`

export function Schedules() {
  const { t } = useTranslation('server')
  const { base, can } = useServer()
  const q = useQuery<List<Schedule>>(`${base}/schedules`)
  const [creating, setCreating] = useState(false)
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <Card
      title={t('schedules.title')}
      actions={
        can('schedule.create') && (
          <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
            {t('schedules.create')}
          </Button>
        )
      }
    >
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('schedules.empty')} body={t('schedules.emptyBody')} />
      ) : (
        <Table head={[t('schedules.name'), t('schedules.cron'), t('schedules.lastRun'), t('schedules.nextRun'), '']}>
          {list.map((s) => (
            <tr key={s.id} className="hover:bg-tint/[0.02]">
              <Td>
                <Link to={String(s.id)} className="font-medium text-zinc-100 hover:text-ember-400">
                  {s.name}
                </Link>
              </Td>
              <Td className="font-mono text-xs text-zinc-400">{cronText(s.cron)}</Td>
              <Td className="text-zinc-400">{relative(s.last_run_at)}</Td>
              <Td className="text-zinc-400">{s.is_active ? relative(s.next_run_at) : '–'}</Td>
              <Td className="text-end">
                {s.is_processing ? (
                  <Badge tone="amber">{t('schedules.processing')}</Badge>
                ) : s.is_active ? (
                  <Badge tone="green">{t('schedules.active')}</Badge>
                ) : (
                  <Badge>{t('schedules.inactive')}</Badge>
                )}
              </Td>
            </tr>
          ))}
        </Table>
      )}
      {creating && <ScheduleModal base={base} onClose={() => setCreating(false)} onSaved={q.reload} />}
    </Card>
  )
}

function ScheduleModal({ base, schedule, onClose, onSaved }: { base: string; schedule?: Schedule; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const [form, setForm] = useState({
    name: schedule?.name ?? '',
    minute: schedule?.cron.minute ?? '*/5',
    hour: schedule?.cron.hour ?? '*',
    day_of_month: schedule?.cron.day_of_month ?? '*',
    month: schedule?.cron.month ?? '*',
    day_of_week: schedule?.cron.day_of_week ?? '*',
    is_active: schedule?.is_active ?? true,
    only_when_online: schedule?.only_when_online ?? false,
  })
  const a = useAction()
  const set = (k: keyof typeof form) => (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value })
  return (
    <Modal open title={schedule ? t('schedules.edit') : t('schedules.create')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          if (await a.run(() => api.post(schedule ? `${base}/schedules/${schedule.id}` : `${base}/schedules`, form))) {
            await onSaved()
            onClose()
          }
        }}
      >
        <Field label={t('schedules.name')}>
          <Input autoFocus value={form.name} onChange={set('name')} />
        </Field>
        <div className="grid grid-cols-5 gap-2">
          {(['minute', 'hour', 'day_of_month', 'month', 'day_of_week'] as const).map((k) => (
            <Field key={k} label={t(`schedules.fields.${k}`)}>
              <Input className="font-mono" value={form[k]} onChange={set(k)} />
            </Field>
          ))}
        </div>
        <p className="text-xs text-zinc-500">{t('schedules.cronHint')}</p>
        <Toggle checked={form.only_when_online} onChange={(v) => setForm({ ...form, only_when_online: v })} label={t('schedules.onlyWhenOnline')} />
        <Toggle checked={form.is_active} onChange={(v) => setForm({ ...form, is_active: v })} label={t('schedules.enabled')} />
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export function ScheduleView() {
  const { t } = useTranslation('server')
  const { base, can, server } = useServer()
  const { scheduleId } = useParams()
  const navigate = useNavigate()
  const url = `${base}/schedules/${scheduleId}`
  const q = useQuery<Item<Schedule>>(url, { interval: 15000 })
  const [editing, setEditing] = useState(false)
  const [task, setTask] = useState<Task | 'new'>()
  const a = useAction()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const s = q.data.attributes
  const tasks = s.relationships.tasks.data.map((d) => d.attributes).sort((x, y) => x.sequence_id - y.sequence_id)

  return (
    <div className="space-y-6">
      <Card
        title={
          <span className="flex items-center gap-2">
            <Link to={`/server/${server.identifier}/schedules`} className="text-zinc-500 hover:text-zinc-300">
              {t('tabs.schedules')}
            </Link>
            <span className="text-zinc-600">/</span>
            {s.name}
          </span>
        }
        actions={
          <>
            {can('schedule.update') && (
              <Button size="sm" onClick={() => setEditing(true)}>
                {t('ui.edit', { ns: 'common' })}
              </Button>
            )}
            {can('schedule.update') && tasks.length > 0 && (
              <Button size="sm" variant="primary" busy={a.busy} disabled={s.is_processing} onClick={() => a.run(async () => (await api.post(`${url}/execute`), await q.reload()))}>
                {t('schedules.runNow')}
              </Button>
            )}
            {can('schedule.delete') && (
              <ConfirmButton
                label={t('ui.delete', { ns: 'common' })}
                title={t('schedules.deleteTitle')}
                body={t('schedules.deleteBody', { name: s.name })}
                onConfirm={async () => (await api.del(url), navigate(`/server/${server.identifier}/schedules`))}
              />
            )}
          </>
        }
      >
        <dl className="grid gap-4 text-sm sm:grid-cols-4">
          <div>
            <dt className="text-xs text-zinc-500">{t('schedules.cron')}</dt>
            <dd className="font-mono text-zinc-200">{cronText(s.cron)}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('schedules.lastRun')}</dt>
            <dd className="text-zinc-200">{dateTime(s.last_run_at)}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('schedules.nextRun')}</dt>
            <dd className="text-zinc-200">{s.is_active ? dateTime(s.next_run_at) : '–'}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('schedules.status')}</dt>
            <dd>{s.is_processing ? <Badge tone="amber">{t('schedules.processing')}</Badge> : s.is_active ? <Badge tone="green">{t('schedules.active')}</Badge> : <Badge>{t('schedules.inactive')}</Badge>}</dd>
          </div>
        </dl>
        <ErrorText>{a.error}</ErrorText>
      </Card>
      <Card
        title={t('schedules.tasks')}
        actions={
          can('schedule.update') && (
            <Button size="sm" variant="primary" onClick={() => setTask('new')}>
              {t('schedules.addTask')}
            </Button>
          )
        }
      >
        {tasks.length === 0 ? (
          <Empty title={t('schedules.noTasks')} />
        ) : (
          <ol className="space-y-2">
            {tasks.map((tk) => (
              <li key={tk.id} className="flex items-center gap-3 rounded-xl border border-tint/[0.06] p-3">
                <span className="flex size-7 items-center justify-center rounded-full bg-tint/[0.06] text-xs text-zinc-300">{tk.sequence_id}</span>
                <div className="min-w-0 flex-1">
                  <p className="text-sm text-zinc-100">{t(`schedules.actions.${tk.action}`)}</p>
                  <p className="truncate font-mono text-xs text-zinc-400">{tk.payload}</p>
                </div>
                {tk.time_offset > 0 && <Badge>{t('schedules.offset', { seconds: tk.time_offset })}</Badge>}
                {tk.continue_on_failure && <Badge tone="amber">{t('schedules.continues')}</Badge>}
                {tk.is_queued && <Badge tone="ember">{t('schedules.queued')}</Badge>}
                {can('schedule.update') && (
                  <Button size="sm" variant="ghost" onClick={() => setTask(tk)}>
                    {t('ui.edit', { ns: 'common' })}
                  </Button>
                )}
                {can('schedule.update') && (
                  <ConfirmButton
                    label={t('ui.delete', { ns: 'common' })}
                    title={t('schedules.deleteTask')}
                    body={t('schedules.deleteTaskBody')}
                    onConfirm={async () => (await api.del(`${url}/tasks/${tk.id}`), await q.reload())}
                  />
                )}
              </li>
            ))}
          </ol>
        )}
      </Card>
      {editing && <ScheduleModal base={base} schedule={s} onClose={() => setEditing(false)} onSaved={q.reload} />}
      {task && <TaskModal url={url} task={task === 'new' ? undefined : task} onClose={() => setTask(undefined)} onSaved={q.reload} />}
    </div>
  )
}

function TaskModal({ url, task, onClose, onSaved }: { url: string; task?: Task; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const [form, setForm] = useState({
    action: task?.action ?? 'command',
    payload: task?.payload ?? '',
    time_offset: String(task?.time_offset ?? 0),
    continue_on_failure: task?.continue_on_failure ?? false,
  })
  const a = useAction()
  return (
    <Modal open title={task ? t('schedules.editTask') : t('schedules.addTask')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          if (await a.run(() => api.post(task ? `${url}/tasks/${task.id}` : `${url}/tasks`, { ...form, time_offset: Number(form.time_offset) }))) {
            await onSaved()
            onClose()
          }
        }}
      >
        <Field label={t('schedules.action')}>
          <Select
            value={form.action}
            onChange={(e) => setForm({ ...form, action: e.target.value as Task['action'], payload: e.target.value === 'power' ? 'start' : '' })}
          >
            <option value="command">{t('schedules.actions.command')}</option>
            <option value="power">{t('schedules.actions.power')}</option>
            <option value="backup">{t('schedules.actions.backup')}</option>
          </Select>
        </Field>
        {form.action === 'power' ? (
          <Field label={t('schedules.payload')}>
            <Select value={form.payload} onChange={(e) => setForm({ ...form, payload: e.target.value })}>
              {['start', 'restart', 'stop', 'kill'].map((p) => (
                <option key={p} value={p}>
                  {t(`power.${p as 'start'}`)}
                </option>
              ))}
            </Select>
          </Field>
        ) : (
          <Field label={form.action === 'backup' ? t('schedules.ignoredFiles') : t('schedules.payload')}>
            <Textarea rows={3} className="font-mono text-xs" value={form.payload} onChange={(e) => setForm({ ...form, payload: e.target.value })} />
          </Field>
        )}
        <Field label={t('schedules.timeOffset')} hint={t('schedules.timeOffsetHint')}>
          <Input type="number" min={0} max={900} value={form.time_offset} onChange={(e) => setForm({ ...form, time_offset: e.target.value })} />
        </Field>
        <Toggle checked={form.continue_on_failure} onChange={(v) => setForm({ ...form, continue_on_failure: v })} label={t('schedules.continueOnFailure')} />
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
