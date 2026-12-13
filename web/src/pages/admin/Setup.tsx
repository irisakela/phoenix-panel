import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { Badge, Button, Card, ErrorText, Field, Input, Loading, SuccessText } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { A, P, type Data } from './common'
import { NodeModal } from './Nodes'
import { MailForm } from './Settings'

export interface SetupState {
  done: boolean
  name: string
  locations: number
  nodes: number
  mail_host: string
  mail_from: string
  mail_configured: boolean
}

/** Whether the admin area should point the admin to the setup wizard. */
export function needsSetup(s: SetupState | undefined): boolean {
  return !!s && !s.done && s.nodes === 0
}

const steps = ['name', 'mail', 'node', 'done'] as const
type Step = (typeof steps)[number]

/** A first-run wizard: name the panel, set up email and add the first node. */
export function AdminSetup() {
  const { t } = useTranslation('admin')
  const q = useQuery<Data<SetupState>>(`${P}/setup`)
  const [step, setStep] = useState<Step>('name')
  const navigate = useNavigate()
  const finish = useAction()
  const s = q.data?.data
  if (!s) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />

  const index = steps.indexOf(step)
  const next = () => setStep(steps[Math.min(index + 1, steps.length - 1)])
  const done = { name: !!s.name && s.name !== 'Pterodactyl', mail: s.mail_configured, node: s.nodes > 0, done: s.done }

  return (
    <div className="mx-auto max-w-3xl space-y-6">
      <div>
        <h2 className="text-xl font-semibold text-fg">{t('setup.title')}</h2>
        <p className="mt-1 text-sm text-zinc-400">{t('setup.intro')}</p>
      </div>
      <ol className="grid grid-cols-4 gap-2">
        {steps.map((st, i) => (
          <li key={st}>
            <button
              type="button"
              onClick={() => setStep(st)}
              className={`w-full rounded-xl border px-3 py-2 text-start text-xs transition ${
                st === step ? 'border-ember-500/60 bg-ember-500/10 text-fg' : 'border-tint/10 text-zinc-400 hover:bg-tint/[0.04]'
              }`}
            >
              <span className="block text-[10px] tracking-wide text-zinc-500 uppercase">{t('setup.stepN', { n: i + 1 })}</span>
              <span className="flex items-center justify-between gap-1">
                {t(`setup.steps.${st}`)}
                {done[st] && st !== 'done' && <span className="text-emerald-400">✓</span>}
              </span>
            </button>
          </li>
        ))}
      </ol>

      {step === 'name' && <NameStep initial={s.name} onDone={async () => (await q.reload(), next())} />}
      {step === 'mail' && (
        <div className="space-y-3">
          <p className="text-sm text-zinc-400">{t('setup.mailIntro')}</p>
          <MailForm />
          <div className="flex justify-end">
            <Button onClick={async () => (await q.reload(), next())}>{t('setup.next')}</Button>
          </div>
        </div>
      )}
      {step === 'node' && <NodeStep state={s} onChange={q.reload} onNext={next} />}
      {step === 'done' && (
        <Card title={t('setup.steps.done')}>
          <ul className="space-y-2 text-sm">
            {(['name', 'mail', 'node'] as const).map((st) => (
              <li key={st} className="flex items-center justify-between gap-3">
                <span className="text-zinc-300">{t(`setup.steps.${st}`)}</span>
                {done[st] ? <Badge tone="green">{t('setup.ready')}</Badge> : <Badge tone="amber">{t('setup.skipped')}</Badge>}
              </li>
            ))}
          </ul>
          <p className="mt-4 text-sm text-zinc-400">{t('setup.doneBody')}</p>
          <ErrorText>{finish.error}</ErrorText>
          <div className="mt-4 flex justify-end">
            <Button
              variant="primary"
              busy={finish.busy}
              onClick={async () => {
                if (await finish.run(() => api.post(`${P}/setup/done`))) navigate('/admin')
              }}
            >
              {t('setup.finish')}
            </Button>
          </div>
        </Card>
      )}
    </div>
  )
}

function NameStep({ initial, onDone }: { initial: string; onDone: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [name, setName] = useState(initial === 'Pterodactyl' ? 'Phoenix' : initial || 'Phoenix')
  const a = useAction()
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (await a.run(() => api.patch(`${P}/settings`, { 'app:name': name.trim() }))) await onDone()
  }
  return (
    <form onSubmit={submit}>
      <Card title={t('setup.steps.name')}>
        <Field label={t('settings.name')} hint={t('setup.nameHint')}>
          <Input value={name} maxLength={191} onChange={(e) => setName(e.target.value)} required autoFocus />
        </Field>
        <ErrorText>{a.error}</ErrorText>
        <div className="mt-4 flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('setup.saveNext')}
          </Button>
        </div>
      </Card>
    </form>
  )
}

function NodeStep({ state, onChange, onNext }: { state: SetupState; onChange: () => Promise<void>; onNext: () => void }) {
  const { t } = useTranslation('admin')
  const [short, setShort] = useState('main')
  const [creating, setCreating] = useState(false)
  const loc = useAction()
  if (state.nodes > 0) {
    return (
      <Card title={t('setup.steps.node')}>
        <SuccessText>{t('setup.nodeReady', { count: state.nodes })}</SuccessText>
        <div className="mt-4 flex justify-between gap-2">
          <Link to="/admin/nodes" className="text-sm text-ember-400 hover:underline">
            {t('setup.manageNodes')}
          </Link>
          <Button variant="primary" onClick={onNext}>
            {t('setup.next')}
          </Button>
        </div>
      </Card>
    )
  }
  return (
    <Card title={t('setup.steps.node')}>
      <div className="space-y-4 text-sm">
        <p className="text-zinc-400">{t('setup.nodeIntro')}</p>
        <div className="rounded-xl border border-tint/10 bg-tint/[0.03] p-3">
          <p className="text-zinc-300">{t('setup.nodeEasy')}</p>
          <code className="mt-2 block rounded-lg bg-black/30 px-3 py-2 text-xs break-all text-zinc-300">
            curl -sSL https://raw.githubusercontent.com/sylphiras/phoenix-panel/main/install.sh | sudo bash -s -- --install-wings
          </code>
          <Button size="sm" className="mt-2" onClick={() => void onChange()}>
            {t('setup.checkAgain')}
          </Button>
        </div>
        <p className="text-zinc-400">{t('setup.nodeManual')}</p>
        {state.locations === 0 ? (
          <form
            className="flex flex-col gap-3 sm:flex-row sm:items-end"
            onSubmit={async (e) => {
              e.preventDefault()
              if (await loc.run(() => api.post(`${A}/locations`, { short, long: '' }))) await onChange()
            }}
          >
            <div className="flex-1">
              <Field label={t('locations.short')} hint={t('setup.locationHint')}>
                <Input value={short} onChange={(e) => setShort(e.target.value)} required />
              </Field>
            </div>
            <Button type="submit" busy={loc.busy}>
              {t('locations.create')}
            </Button>
          </form>
        ) : (
          <Button variant="primary" onClick={() => setCreating(true)}>
            {t('nodes.create')}
          </Button>
        )}
        <ErrorText>{loc.error}</ErrorText>
        <div className="flex justify-end">
          <Button variant="ghost" onClick={onNext}>
            {t('setup.skip')}
          </Button>
        </div>
      </div>
      {creating && <NodeModal onClose={() => setCreating(false)} onSaved={onChange} />}
    </Card>
  )
}
