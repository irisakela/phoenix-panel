import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Select, SuccessText, Textarea, Toggle } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import { A, P, type Data, type Egg, type EggRow, type EggVariable, type Nest } from './common'
import { CatalogPicker, type CatalogEgg } from './EggCatalog'
import { EggFilePicker } from './Nests'

interface Sibling {
  id: number
  name: string
  copy_script_from: number | null
}

interface EggDetail {
  egg: EggRow
  nest: Nest
  variables: EggVariable[]
  servers_count: number
  siblings: Sibling[]
  docker_images: string
}

const mono = 'font-mono text-xs'

export function AdminEggView() {
  const { eggId } = useParams()
  const [search] = useSearchParams()
  if (eggId === 'new') return <NewEgg nest={Number(search.get('nest'))} />
  return <EggEditor id={Number(eggId)} />
}

function NewEgg({ nest }: { nest: number }) {
  const { t } = useTranslation('admin')
  const n = useQuery<{ attributes: Nest }>(`${A}/nests/${nest}`)
  const eggs = useQuery<List<Egg>>(`${A}/nests/${nest}/eggs`)
  if (!n.data || !eggs.data) return n.error ? <ErrorText>{n.error.message}</ErrorText> : <Loading />
  const siblings = eggs.data.data.map(({ attributes: e }) => ({ id: e.id, name: e.name, copy_script_from: null }))
  return (
    <div className="space-y-6">
      <Breadcrumb nest={n.data.attributes} name={t('eggs.create')} />
      <ConfigForm nest={nest} siblings={siblings} />
    </div>
  )
}

function Breadcrumb({ nest, name, actions }: { nest: Nest; name: string; actions?: React.ReactNode }) {
  const { t } = useTranslation('admin')
  return (
    <Card
      title={
        <span className="flex items-center gap-2">
          <Link to="/admin/nests" className="text-zinc-500 hover:text-zinc-300">
            {t('tabs.nests')}
          </Link>
          <span className="text-zinc-600">/</span>
          <span className="text-zinc-400">{nest.name}</span>
          <span className="text-zinc-600">/</span>
          {name}
        </span>
      }
      actions={actions}
    >
      <p className="text-sm text-zinc-400">{t('eggs.hint')}</p>
    </Card>
  )
}

function EggEditor({ id }: { id: number }) {
  const { t } = useTranslation('admin')
  const navigate = useNavigate()
  const url = `${P}/eggs/${id}`
  const q = useQuery<Data<EggDetail>>(url)
  const [tab, setTab] = useState<'config' | 'variables' | 'script'>('config')
  const [updating, setUpdating] = useState(false)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  const tabs = [
    ['config', t('eggs.configuration')],
    ['variables', t('eggs.variables')],
    ['script', t('eggs.script')],
  ] as const
  return (
    <div className="space-y-6">
      <Breadcrumb
        nest={d.nest}
        name={d.egg.name}
        actions={
          <div className="flex gap-2">
            <a href={`${url}/export`} download className="rounded-xl px-2.5 py-1 text-xs font-medium text-zinc-300 ring-1 ring-tint/10 hover:bg-tint/5">
              {t('eggs.export')}
            </a>
            <Button size="sm" onClick={() => setUpdating(true)}>
              {t('eggs.update')}
            </Button>
            <ConfirmButton
              label={t('ui.delete', { ns: 'common' })}
              title={t('eggs.deleteTitle')}
              body={t('eggs.deleteBody', { name: d.egg.name, count: d.servers_count })}
              onConfirm={async () => (await api.del(url), navigate('/admin/nests'))}
            />
          </div>
        }
      />
      <div className="flex gap-1 border-b border-tint/[0.06]">
        {tabs.map(([k, label]) => (
          <button
            key={k}
            type="button"
            onClick={() => setTab(k)}
            className={`-mb-px border-b-2 px-4 py-2 text-sm ${tab === k ? 'border-ember-500 text-zinc-100' : 'border-transparent text-zinc-400 hover:text-zinc-200'}`}
          >
            {label}
          </button>
        ))}
      </div>
      {tab === 'config' && <ConfigForm key={d.egg.id} detail={d} nest={d.egg.nest} siblings={d.siblings} onSaved={q.reload} />}
      {tab === 'variables' && <Variables egg={d.egg.id} variables={d.variables} onSaved={q.reload} />}
      {tab === 'script' && <ScriptForm detail={d} onSaved={q.reload} />}
      {updating && <UpdateModal url={url} name={d.egg.name} onClose={() => setUpdating(false)} onSaved={q.reload} />}
    </div>
  )
}

function ConfigForm({ detail, nest, siblings, onSaved }: { detail?: EggDetail; nest: number; siblings: Sibling[]; onSaved?: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const navigate = useNavigate()
  const e = detail?.egg
  const [f, setF] = useState({
    name: e?.name ?? '',
    description: e?.description ?? '',
    docker_images: detail?.docker_images ?? '',
    startup: e?.startup ?? '',
    features: (e?.features ?? []).join(', '),
    file_denylist: (e?.file_denylist ?? []).join('\n'),
    config_from: e?.config_from ? String(e.config_from) : '',
    config_stop: e?.config_stop ?? '',
    config_startup: e?.config_startup ?? '',
    config_files: e?.config_files ?? '',
    config_logs: e?.config_logs ?? '',
  })
  const [outgoing, setOutgoing] = useState(e?.force_outgoing_ip ?? false)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const set = (k: keyof typeof f) => (ev: { target: { value: string } }) => setF({ ...f, [k]: ev.target.value })
  const list = (s: string, sep: RegExp) =>
    s
      .split(sep)
      .map((x) => x.trim())
      .filter(Boolean)
  return (
    <form
      className="space-y-6"
      onSubmit={async (ev) => {
        ev.preventDefault()
        setSaved(false)
        const body = {
          ...f,
          config_from: f.config_from ? Number(f.config_from) : null,
          features: list(f.features, /,/),
          file_denylist: list(f.file_denylist, /\n/),
          force_outgoing_ip: outgoing,
          ...(e ? {} : { nest_id: nest }),
        }
        let id = 0
        const ok = await a.run(async () => {
          if (e) await api.patch(`${P}/eggs/${e.id}`, body)
          else id = (await api.post<Data<{ id: number }>>(`${P}/eggs`, body)).data.id
        })
        if (!ok) return
        if (!e) navigate(`/admin/eggs/${id}`)
        else {
          setSaved(true)
          await onSaved?.()
        }
      }}
    >
      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={t('eggs.general')}>
          <div className="space-y-4">
            <Field label={t('eggs.name')}>
              <Input value={f.name} onChange={set('name')} />
            </Field>
            <Field label={t('eggs.description')}>
              <Textarea rows={3} value={f.description} onChange={set('description')} />
            </Field>
            <Field label={t('eggs.images')} hint={t('eggs.imagesHint')}>
              <Textarea rows={4} className={mono} value={f.docker_images} onChange={set('docker_images')} />
            </Field>
            <Field label={t('eggs.startup')} hint={t('eggs.startupHint')}>
              <Textarea rows={3} className={mono} value={f.startup} onChange={set('startup')} />
            </Field>
            <Field label={t('eggs.features')} hint={t('eggs.featuresHint')}>
              <Input className={mono} value={f.features} onChange={set('features')} />
            </Field>
            <Field label={t('eggs.denylist')} hint={t('eggs.denylistHint')}>
              <Textarea rows={2} className={mono} value={f.file_denylist} onChange={set('file_denylist')} />
            </Field>
            <Toggle checked={outgoing} onChange={setOutgoing} label={t('eggs.forceOutgoingIp')} />
          </div>
        </Card>
        <Card title={t('eggs.processManagement')}>
          <div className="space-y-4">
            <Field label={t('eggs.copyFrom')} hint={t('eggs.copyFromHint')}>
              <Select value={f.config_from} onChange={set('config_from')}>
                <option value="">{t('eggs.none')}</option>
                {siblings.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t('eggs.stop')} hint={t('eggs.stopHint')}>
              <Input className={mono} value={f.config_stop} onChange={set('config_stop')} />
            </Field>
            <Field label={t('eggs.logs')}>
              <Textarea rows={3} className={mono} value={f.config_logs} onChange={set('config_logs')} />
            </Field>
            <Field label={t('eggs.files')} hint={t('eggs.filesHint')}>
              <Textarea rows={6} className={mono} value={f.config_files} onChange={set('config_files')} />
            </Field>
            <Field label={t('eggs.startConfig')} hint={t('eggs.startConfigHint')}>
              <Textarea rows={3} className={mono} value={f.config_startup} onChange={set('config_startup')} />
            </Field>
          </div>
        </Card>
      </div>
      <ErrorText>{a.error}</ErrorText>
      <SuccessText>{saved && t('eggs.saved')}</SuccessText>
      <div className="flex justify-end">
        <Button type="submit" variant="primary" busy={a.busy}>
          {e ? t('ui.save', { ns: 'common' }) : t('eggs.create')}
        </Button>
      </div>
    </form>
  )
}

function Variables({ egg, variables, onSaved }: { egg: number; variables: EggVariable[]; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [adding, setAdding] = useState(false)
  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <Button size="sm" variant="primary" onClick={() => setAdding(true)}>
          {t('eggs.newVariable')}
        </Button>
      </div>
      {variables.length === 0 && !adding && (
        <Card>
          <Empty title={t('eggs.noVariables')} />
        </Card>
      )}
      {adding && <VariableForm egg={egg} onDone={() => setAdding(false)} onSaved={onSaved} />}
      <div className="grid gap-4 lg:grid-cols-2">
        {variables.map((v) => (
          <VariableForm key={`${v.id}-${v.env_variable}`} egg={egg} variable={v} onSaved={onSaved} />
        ))}
      </div>
    </div>
  )
}

function VariableForm({ egg, variable: v, onSaved, onDone }: { egg: number; variable?: EggVariable; onSaved: () => Promise<void>; onDone?: () => void }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState({
    name: v?.name ?? '',
    description: v?.description ?? '',
    env_variable: v?.env_variable ?? '',
    default_value: v?.default_value ?? '',
    rules: v?.rules ?? 'required|string|max:20',
  })
  const [viewable, setViewable] = useState(v?.user_viewable ?? true)
  const [editable, setEditable] = useState(v?.user_editable ?? true)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const set = (k: keyof typeof f) => (ev: { target: { value: string } }) => setF({ ...f, [k]: ev.target.value })
  const base = `${P}/eggs/${egg}/variables`
  return (
    <Card
      title={v ? v.name : t('eggs.newVariable')}
      actions={
        v ? (
          <ConfirmButton
            label={t('ui.delete', { ns: 'common' })}
            title={t('eggs.deleteVariable')}
            body={t('eggs.deleteVariableBody', { name: v.env_variable })}
            onConfirm={async () => (await api.del(`${base}/${v.id}`), await onSaved())}
          />
        ) : undefined
      }
    >
      <form
        className="space-y-4"
        onSubmit={async (ev) => {
          ev.preventDefault()
          setSaved(false)
          const options = [viewable && 'user_viewable', editable && 'user_editable'].filter(Boolean)
          const body = { ...f, default_value: f.default_value, options }
          if (await a.run(() => (v ? api.patch(`${base}/${v.id}`, body) : api.post(`${base}`, body)))) {
            setSaved(true)
            await onSaved()
            onDone?.()
          }
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('eggs.variableName')}>
            <Input value={f.name} onChange={set('name')} />
          </Field>
          <Field label={t('eggs.envVariable')}>
            <Input className={mono} value={f.env_variable} onChange={set('env_variable')} />
          </Field>
        </div>
        <Field label={t('eggs.description')}>
          <Textarea rows={2} value={f.description} onChange={set('description')} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('eggs.defaultValue')}>
            <Input className={mono} value={f.default_value} onChange={set('default_value')} />
          </Field>
          <Field label={t('eggs.rules')} hint={t('eggs.rulesHint')}>
            <Input className={mono} value={f.rules} onChange={set('rules')} />
          </Field>
        </div>
        <div className="flex flex-wrap gap-6">
          <Toggle checked={viewable} onChange={setViewable} label={t('eggs.userViewable')} />
          <Toggle checked={editable} onChange={setEditable} label={t('eggs.userEditable')} />
        </div>
        <ErrorText>{a.error}</ErrorText>
        <SuccessText>{saved && v && t('eggs.saved')}</SuccessText>
        <div className="flex justify-end gap-2">
          {onDone && <Button onClick={onDone}>{t('ui.cancel', { ns: 'common' })}</Button>}
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function ScriptForm({ detail, onSaved }: { detail: EggDetail; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const e = detail.egg
  const [f, setF] = useState({
    script_install: e.script_install ?? '',
    script_container: e.script_container,
    script_entry: e.script_entry,
    copy_script_from: e.copy_script_from ? String(e.copy_script_from) : '',
  })
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const set = (k: keyof typeof f) => (ev: { target: { value: string } }) => setF({ ...f, [k]: ev.target.value })
  const copyable = detail.siblings.filter((s) => s.copy_script_from === null)
  return (
    <form
      className="space-y-6"
      onSubmit={async (ev) => {
        ev.preventDefault()
        setSaved(false)
        const body = { ...f, copy_script_from: f.copy_script_from ? Number(f.copy_script_from) : null }
        if (await a.run(() => api.patch(`${P}/eggs/${e.id}/scripts`, body))) {
          setSaved(true)
          await onSaved()
        }
      }}
    >
      <Card title={t('eggs.script')}>
        <div className="space-y-4">
          <Textarea rows={18} className={mono} spellCheck={false} value={f.script_install} onChange={set('script_install')} />
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('eggs.copyScriptFrom')} hint={t('eggs.copyScriptFromHint')}>
              <Select value={f.copy_script_from} onChange={set('copy_script_from')}>
                <option value="">{t('eggs.none')}</option>
                {copyable.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t('eggs.scriptContainer')}>
              <Input className={mono} value={f.script_container} onChange={set('script_container')} />
            </Field>
            <Field label={t('eggs.scriptEntry')}>
              <Input className={mono} value={f.script_entry} onChange={set('script_entry')} />
            </Field>
          </div>
        </div>
      </Card>
      <ErrorText>{a.error}</ErrorText>
      <SuccessText>{saved && t('eggs.saved')}</SuccessText>
      <div className="flex justify-end">
        <Button type="submit" variant="primary" busy={a.busy}>
          {t('ui.save', { ns: 'common' })}
        </Button>
      </div>
    </form>
  )
}

function UpdateModal({ url, name, onClose, onSaved }: { url: string; name: string; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [from, setFrom] = useState<'file' | 'catalog'>('file')
  const [egg, setEgg] = useState('')
  const [picked, setPicked] = useState<CatalogEgg>()
  const a = useAction()
  return (
    <Modal open title={t('eggs.update')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (ev) => {
          ev.preventDefault()
          const ok = await a.run(() => (from === 'file' ? api.put(`${url}/import`, { egg }) : api.put(`${url}/catalog`, { id: picked?.id })))
          if (ok) {
            await onSaved()
            onClose()
          }
        }}
      >
        <p className="text-sm text-zinc-400">{t('eggs.updateHint')}</p>
        <div className="flex gap-1.5" role="radiogroup" aria-label={t('eggs.update')}>
          {(['file', 'catalog'] as const).map((k) => (
            <button
              key={k}
              type="button"
              role="radio"
              aria-checked={from === k}
              onClick={() => setFrom(k)}
              className={`rounded-full px-3 py-1 text-xs font-medium ring-1 transition max-md:min-h-9 ${
                from === k ? 'bg-ember-500/15 text-ember-400 ring-ember-500/40' : 'text-zinc-400 ring-tint/10 hover:bg-tint/5'
              }`}
            >
              {k === 'file' ? t('eggs.fromFile') : t('eggs.fromCatalog')}
            </button>
          ))}
        </div>
        {from === 'file' ? <EggFilePicker onFile={setEgg} /> : <CatalogPicker initial={name} value={picked} onChange={setPicked} />}
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy} disabled={from === 'file' ? !egg : !picked}>
            {t('eggs.update')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
