import { useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Select, SuccessText, Textarea, Toggle } from '../../components/ui'
import { ExtensionBoundary } from '../../extensions/Slot'
import { useExtensions } from '../../extensions/registry'
import { api, useAction, useQuery } from '../../lib/api'
import { upload } from '../../lib/http'
import { P } from './common'

interface SettingDecl {
  key: string
  label: string
  description?: string
  type: 'string' | 'text' | 'number' | 'boolean' | 'select'
  default: unknown
  options?: string[]
  public: boolean
}

interface AdminExtension {
  info: { name: string; identifier: string; description: string; version: string; target: string; author: string; website: string }
  enabled: boolean
  icon_url?: string
  has_ui: boolean
  schema: SettingDecl[]
  settings: Record<string, unknown>
  permissions: Permissions
  needs_approval: boolean
}

interface Permissions {
  network: string[] | null
}

interface Preview {
  info: AdminExtension['info']
  has_ui: boolean
  permissions: Permissions
  installed?: string
}

interface ListResponse {
  data: AdminExtension[]
  broken: { folder: string; error: string }[]
  directory: string
}

function ExtIcon({ ext, size = 'size-10' }: { ext: AdminExtension; size?: string }) {
  if (ext.icon_url) return <img src={ext.icon_url} alt="" className={`${size} shrink-0 rounded-xl object-cover`} />
  return (
    <div className={`${size} phoenix-gradient flex shrink-0 items-center justify-center rounded-xl text-sm font-semibold text-white`}>
      {ext.info.name.slice(0, 1).toUpperCase()}
    </div>
  )
}

export function AdminExtensions() {
  const { t } = useTranslation('admin')
  const q = useQuery<ListResponse>(`${P}/extensions`)
  const up = useAction()
  const reload = useAction()
  const file = useRef<HTMLInputElement>(null)
  const [installed, setInstalled] = useState<string>()

  const [pending, setPending] = useState<{ file: File; preview: Preview }>()

  // Uploading first only reads the package, so the admin sees what it asks
  // for before anything is installed.
  const onFile = async (f: File | undefined) => {
    if (file.current) file.current.value = ''
    if (!f) return
    setInstalled(undefined)
    const form = new FormData()
    form.append('file', f)
    await up.run(async () => {
      const res = await upload<{ data: Preview }>(`${P}/extensions?inspect=1`, form)
      setPending({ file: f, preview: res.data })
    })
  }

  const install = async () => {
    if (!pending) return
    const form = new FormData()
    form.append('file', pending.file)
    form.append('approve', '1')
    const ok = await up.run(async () => {
      const res = await upload<{ data: AdminExtension }>(`${P}/extensions`, form)
      setInstalled(t('extensions.installed', { name: res.data.info.name, version: res.data.info.version }))
    })
    setPending(undefined)
    if (ok) await q.reload()
  }

  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const { data: exts, broken, directory } = q.data
  return (
    <div className="space-y-6">
      <Card
        title={t('extensions.title')}
        actions={
          <div className="flex gap-2">
            <Button size="sm" variant="ghost" busy={reload.busy} onClick={() => void reload.run(async () => q.setData(await api.post<ListResponse>(`${P}/extensions/reload`)))}>
              {t('extensions.rescan')}
            </Button>
            <Button size="sm" variant="primary" busy={up.busy} onClick={() => file.current?.click()}>
              {t('extensions.upload')}
            </Button>
            <input ref={file} type="file" accept=".phx,.zip" className="hidden" onChange={(e) => void onFile(e.target.files?.[0])} />
          </div>
        }
      >
        <p className="text-sm text-zinc-400">{t('extensions.intro')}</p>
        <p className="mt-2 text-xs text-zinc-500">
          {t('extensions.folder')} <code className="font-mono text-zinc-400">{directory}</code>
        </p>
        <p className="mt-2 text-xs text-amber-300/80">{t('extensions.trust')}</p>
        <div className="mt-3 space-y-2">
          <ErrorText>{up.error ?? reload.error}</ErrorText>
          <SuccessText>{installed}</SuccessText>
        </div>
      </Card>

      <Modal open={!!pending} title={t('extensions.reviewTitle', { name: pending?.preview.info.name ?? '' })} onClose={() => setPending(undefined)}>
        {pending && (
          <div className="space-y-4 text-sm">
            <p className="text-zinc-400">
              {pending.preview.info.version}
              {pending.preview.info.author && ` · ${pending.preview.info.author}`}
              {pending.preview.installed && ` · ${t('extensions.replaces', { version: pending.preview.installed })}`}
            </p>
            <PermissionList ui={pending.preview.has_ui} permissions={pending.preview.permissions} />
            <ErrorText>{up.error}</ErrorText>
            <div className="flex justify-end gap-2 max-sm:[&>*]:flex-1">
              <Button variant="ghost" onClick={() => setPending(undefined)}>
                {t('extensions.cancel')}
              </Button>
              <Button variant="primary" busy={up.busy} onClick={() => void install()}>
                {t('extensions.install')}
              </Button>
            </div>
          </div>
        )}
      </Modal>

      {exts.length === 0 ? (
        <div className="glass rounded-2xl">
          <Empty title={t('extensions.empty')} body={t('extensions.emptyBody')} />
        </div>
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          {exts.map((ext) => (
            <ExtensionCard key={ext.info.identifier} ext={ext} onChange={q.reload} />
          ))}
        </div>
      )}

      {broken.length > 0 && (
        <Card title={t('extensions.broken')}>
          <ul className="space-y-2 text-sm">
            {broken.map((b) => (
              <li key={b.folder}>
                <code className="font-mono text-zinc-200">{b.folder}</code>
                <span className="text-rose-300"> {b.error}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  )
}

function ExtensionCard({ ext, onChange }: { ext: AdminExtension; onChange: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const a = useAction()
  const id = ext.info.identifier
  return (
    <div className="glass flex flex-col gap-4 rounded-2xl p-5">
      <div className="flex items-start gap-3">
        <ExtIcon ext={ext} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <Link to={`/admin/extensions/${id}`} className="truncate font-medium text-fg hover:text-ember-400">
              {ext.info.name}
            </Link>
            <Badge>{ext.info.version}</Badge>
            {!ext.enabled && <Badge tone="amber">{t('extensions.disabled')}</Badge>}
            {ext.enabled && ext.needs_approval && <Badge tone="red">{t('extensions.needsApproval')}</Badge>}
          </div>
          <p className="mt-0.5 font-mono text-xs text-zinc-500">
            {id}
            {ext.info.author && ` · ${ext.info.author}`}
          </p>
          {ext.info.description && <p className="mt-2 line-clamp-3 text-sm text-zinc-400">{ext.info.description}</p>}
        </div>
      </div>
      {ext.needs_approval && <Approval ext={ext} onChange={onChange} />}
      <ErrorText>{a.error}</ErrorText>
      <div className="mt-auto flex flex-wrap items-center justify-between gap-2">
        <Toggle
          checked={ext.enabled}
          label={t('extensions.enabled')}
          onChange={(v) => void a.run(() => api.patch(`${P}/extensions/${id}`, { enabled: v })).then((ok) => (ok ? onChange() : undefined))}
        />
        <div className="flex gap-2">
          <Link to={`/admin/extensions/${id}`}>
            <Button size="sm">{t('extensions.manage')}</Button>
          </Link>
          <ConfirmButton
            label={t('extensions.remove')}
            title={t('extensions.removeTitle', { name: ext.info.name })}
            body={t('extensions.removeBody')}
            onConfirm={async () => {
              await api.del(`${P}/extensions/${id}`)
              await onChange()
            }}
          />
        </div>
      </div>
    </div>
  )
}

export function AdminExtensionView() {
  const { t } = useTranslation('admin')
  const { extensionId = '' } = useParams()
  const navigate = useNavigate()
  const q = useQuery<ListResponse>(`${P}/extensions`)
  const { extensions } = useExtensions()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const ext = q.data.data.find((e) => e.info.identifier === extensionId)
  if (!ext) return <ErrorText>{t('extensions.notFound')}</ErrorText>
  const loaded = extensions.find((e) => e.identifier === extensionId)
  const AdminPage = loaded?.definition.admin
  const reloadNote = ext.has_ui && ext.enabled && !loaded
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-3">
        <Link to="/admin/extensions" className="text-sm text-zinc-500 hover:text-zinc-300">
          {t('tabs.extensions')}
        </Link>
        <span className="text-zinc-600">/</span>
        <ExtIcon ext={ext} size="size-7" />
        <h2 className="text-lg font-semibold text-fg">{ext.info.name}</h2>
        <Badge>{ext.info.version}</Badge>
        {!ext.enabled && <Badge tone="amber">{t('extensions.disabled')}</Badge>}
      </div>
      <Card title={t('extensions.about')}>
        <dl className="grid gap-3 text-sm sm:grid-cols-2">
          <Info label={t('extensions.identifier')} value={<code className="font-mono">{ext.info.identifier}</code>} />
          <Info label={t('extensions.author')} value={ext.info.author || '–'} />
          <Info label={t('extensions.target')} value={ext.info.target || '–'} />
          <Info
            label={t('extensions.website')}
            value={
              /^https?:\/\//.test(ext.info.website) ? (
                <a href={ext.info.website} target="_blank" rel="noreferrer noopener" className="text-ember-400 hover:underline">
                  {ext.info.website}
                </a>
              ) : (
                ext.info.website || '–'
              )
            }
          />
        </dl>
        {ext.info.description && <p className="mt-4 text-sm text-zinc-400">{ext.info.description}</p>}
      </Card>
      {ext.schema.length > 0 && <SettingsForm ext={ext} onSaved={(e) => q.setData({ ...q.data!, data: q.data!.data.map((x) => (x.info.identifier === e.info.identifier ? e : x)) })} />}
      {reloadNote && <p className="text-sm text-zinc-500">{t('extensions.reloadToSee')}</p>}
      {AdminPage && (
        <ExtensionBoundary id={ext.info.identifier}>
          <AdminPage />
        </ExtensionBoundary>
      )}
      <div className="flex justify-end">
        <ConfirmButton
          label={t('extensions.remove')}
          title={t('extensions.removeTitle', { name: ext.info.name })}
          body={t('extensions.removeBody')}
          onConfirm={async () => {
            await api.del(`${P}/extensions/${ext.info.identifier}`)
            navigate('/admin/extensions')
          }}
        />
      </div>
    </div>
  )
}

/** What an extension can do, shown before it is installed or approved. */
function PermissionList({ ui, permissions }: { ui: boolean; permissions: Permissions }) {
  const { t } = useTranslation('admin')
  const network = permissions.network ?? []
  return (
    <ul className="space-y-2 text-zinc-300">
      {ui && <li>• {t('extensions.permScript')}</li>}
      {network.length > 0 ? (
        <li>
          • {t('extensions.permNetwork')}
          <ul className="mt-1 ms-4 space-y-0.5">
            {network.map((o) => (
              <li key={o} className="font-mono text-xs text-amber-200">
                {o}
              </li>
            ))}
          </ul>
        </li>
      ) : (
        <li>• {t('extensions.permNoNetwork')}</li>
      )}
    </ul>
  )
}

/** Shown while an extension asks for permissions nobody approved yet. */
function Approval({ ext, onChange }: { ext: AdminExtension; onChange: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  return (
    <div className="rounded-xl border border-amber-500/30 bg-amber-500/5 p-3 text-sm">
      <p className="mb-2 text-amber-200">{t('extensions.approvalNeeded')}</p>
      <PermissionList ui={ext.has_ui} permissions={ext.permissions} />
      <div className="mt-3 flex justify-end">
        <ConfirmButton
          variant="primary"
          label={t('extensions.approve')}
          title={t('extensions.approveTitle', { name: ext.info.name })}
          body={t('extensions.trust')}
          onConfirm={async () => {
            await api.patch(`${P}/extensions/${ext.info.identifier}`, { approve: true })
            await onChange()
          }}
        />
      </div>
    </div>
  )
}

function Info({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div>
      <dt className="text-xs text-zinc-500">{label}</dt>
      <dd className="mt-0.5 text-zinc-200">{value}</dd>
    </div>
  )
}

function SettingsForm({ ext, onSaved }: { ext: AdminExtension; onSaved: (e: AdminExtension) => void }) {
  const { t } = useTranslation('admin')
  const [values, setValues] = useState<Record<string, unknown>>(ext.settings)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const set = (k: string, v: unknown) => (setSaved(false), setValues({ ...values, [k]: v }))
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setSaved(false)
    await a.run(async () => {
      const res = await api.patch<{ data: AdminExtension }>(`${P}/extensions/${ext.info.identifier}`, { settings: values })
      onSaved(res.data)
      setSaved(true)
    })
  }
  return (
    <form onSubmit={submit}>
      <Card title={t('extensions.settings')}>
        <div className="space-y-4">
          {ext.schema.map((s) => {
            const v = values[s.key]
            const hint = (
              <>
                {s.description}
                {s.public && <span className="ms-1 text-amber-300/80">{t('extensions.publicHint')}</span>}
              </>
            )
            if (s.type === 'boolean') {
              return (
                <div key={s.key}>
                  <Toggle checked={v === true} onChange={(b) => set(s.key, b)} label={s.label} />
                  {(s.description || s.public) && <p className="mt-1 text-xs text-zinc-500">{hint}</p>}
                </div>
              )
            }
            return (
              <Field key={s.key} label={s.label} hint={hint}>
                {s.type === 'text' ? (
                  <Textarea rows={4} value={String(v ?? '')} onChange={(e) => set(s.key, e.target.value)} />
                ) : s.type === 'select' ? (
                  <Select value={String(v ?? '')} onChange={(e) => set(s.key, e.target.value)}>
                    {s.options?.map((o) => (
                      <option key={o} value={o}>
                        {o}
                      </option>
                    ))}
                  </Select>
                ) : s.type === 'number' ? (
                  <Input type="number" step="any" value={String(v ?? '')} onChange={(e) => set(s.key, e.target.value === '' ? 0 : Number(e.target.value))} />
                ) : (
                  <Input value={String(v ?? '')} onChange={(e) => set(s.key, e.target.value)} />
                )}
              </Field>
            )
          })}
          <ErrorText>{a.error}</ErrorText>
          {saved && <SuccessText>{t('extensions.saved')}</SuccessText>}
          <div className="flex justify-end">
            <Button type="submit" variant="primary" busy={a.busy}>
              {t('extensions.save')}
            </Button>
          </div>
        </div>
      </Card>
    </form>
  )
}
