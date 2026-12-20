import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Select, Textarea } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import { A, P, type Data, type Egg, type Nest } from './common'

export function AdminNests() {
  const { t } = useTranslation('admin')
  const q = useQuery<List<Nest>>(`${A}/nests?per_page=100`)
  const [open, setOpen] = useState<number>()
  const [editing, setEditing] = useState<Nest | 'new'>()
  const [importing, setImporting] = useState(false)
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-zinc-400">{t('nests.hint')}</p>
        <div className="flex flex-wrap gap-2">
          <Link
            to="/admin/eggs/catalog"
            className="inline-flex items-center rounded-xl px-2.5 py-1 text-xs font-medium text-zinc-300 ring-1 ring-tint/10 hover:bg-tint/5 max-md:min-h-9 max-md:px-3 max-md:text-sm"
          >
            {t('catalog.browse')}
          </Link>
          <Button size="sm" onClick={() => setImporting(true)}>
            {t('eggs.import')}
          </Button>
          <Button size="sm" variant="primary" onClick={() => setEditing('new')}>
            {t('nests.create')}
          </Button>
        </div>
      </div>
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Card>
          <Empty title={t('nests.empty')} />
        </Card>
      ) : (
        list.map((n) => (
          <Card
            key={n.id}
            title={
              <button type="button" className="text-start hover:text-ember-400" onClick={() => setOpen(open === n.id ? undefined : n.id)}>
                {n.name} <span className="ms-2 text-xs font-normal text-zinc-500">{n.author}</span>
              </button>
            }
            actions={
              <div className="flex gap-1">
                <Button size="sm" variant="ghost" onClick={() => setEditing(n)}>
                  {t('ui.edit', { ns: 'common' })}
                </Button>
                <ConfirmButton
                  label={t('ui.delete', { ns: 'common' })}
                  title={t('nests.deleteTitle')}
                  body={t('nests.deleteBody', { name: n.name })}
                  onConfirm={async () => (await api.del(`${P}/nests/${n.id}`), await q.reload())}
                />
              </div>
            }
          >
            <p className="text-sm text-zinc-400">{n.description}</p>
            {open === n.id && <Eggs nest={n.id} />}
          </Card>
        ))
      )}
      {editing && <NestModal nest={editing === 'new' ? undefined : editing} onClose={() => setEditing(undefined)} onSaved={q.reload} />}
      {importing && <ImportModal nests={list} onClose={() => setImporting(false)} />}
    </div>
  )
}

function NestModal({ nest, onClose, onSaved }: { nest?: Nest; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [name, setName] = useState(nest?.name ?? '')
  const [description, setDescription] = useState(nest?.description ?? '')
  const a = useAction()
  return (
    <Modal open title={nest ? t('nests.edit') : t('nests.create')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          const body = { name, description }
          if (await a.run(() => (nest ? api.patch(`${P}/nests/${nest.id}`, body) : api.post(`${P}/nests`, body)))) {
            await onSaved()
            onClose()
          }
        }}
      >
        <Field label={t('nests.name')}>
          <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={t('nests.description')}>
          <Textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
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

/** Reads an egg JSON file chosen by the admin. */
export function EggFilePicker({ onFile }: { onFile: (text: string, name: string) => void }) {
  const ref = useRef<HTMLInputElement>(null)
  return (
    <input
      ref={ref}
      type="file"
      accept="application/json,.json"
      className="block w-full text-sm text-zinc-400 file:me-3 file:rounded-lg file:border-0 file:bg-ink-600 file:px-3 file:py-1.5 file:text-zinc-200"
      onChange={async (e) => {
        const file = e.target.files?.[0]
        if (file) onFile(await file.text(), file.name)
      }}
    />
  )
}

export function ImportModal({ nests, onClose }: { nests: Nest[]; onClose: () => void }) {
  const { t } = useTranslation('admin')
  const navigate = useNavigate()
  const [nest, setNest] = useState(nests[0] ? String(nests[0].id) : '')
  const [egg, setEgg] = useState('')
  const a = useAction()
  return (
    <Modal open title={t('eggs.import')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          let id = 0
          if (await a.run(async () => (id = (await api.post<Data<{ id: number }>>(`${P}/eggs/import`, { import_to_nest: Number(nest), egg })).data.id))) navigate(`/admin/eggs/${id}`)
        }}
      >
        <Field label={t('eggs.file')} hint={t('eggs.fileHint')}>
          <EggFilePicker onFile={setEgg} />
        </Field>
        <Field label={t('eggs.nest')}>
          <Select value={nest} onChange={(e) => setNest(e.target.value)}>
            {nests.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name}
              </option>
            ))}
          </Select>
        </Field>
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy} disabled={!egg || !nest}>
            {t('eggs.import')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

function Eggs({ nest }: { nest: number }) {
  const { t } = useTranslation('admin')
  const q = useQuery<List<Egg>>(`${A}/nests/${nest}/eggs?include=variables`)
  if (!q.data) return <Loading />
  return (
    <div className="mt-4 grid gap-3 md:grid-cols-2">
      {q.data.data.map(({ attributes: e }) => (
        <Link key={e.id} to={`/admin/eggs/${e.id}`} className="block rounded-xl border border-tint/[0.06] p-4 transition hover:border-ember-500/40">
          <p className="font-medium text-zinc-100">{e.name}</p>
          <p className="mt-1 line-clamp-2 text-xs text-zinc-500">{e.description}</p>
          <p className="mt-3 text-xs text-zinc-500">{t('nests.startup')}</p>
          <p className="truncate font-mono text-xs text-zinc-300" title={e.startup}>
            {e.startup}
          </p>
          <p className="mt-2 text-xs text-zinc-500">{t('nests.variables', { count: e.relationships?.variables?.data.length ?? 0 })}</p>
        </Link>
      ))}
      <Link
        to={`/admin/eggs/new?nest=${nest}`}
        className="flex items-center justify-center rounded-xl border border-dashed border-tint/10 p-4 text-sm text-zinc-400 hover:border-ember-500/40 hover:text-ember-400"
      >
        {t('eggs.create')}
      </Link>
    </div>
  )
}
