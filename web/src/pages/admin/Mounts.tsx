import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Select, Table, Td, Textarea, Toggle } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import { A, P, type Data, type Egg, type Mount, type Nest, type Node } from './common'

interface Ref {
  id: number
  name: string
  group: string
}

interface MountDetail {
  mount: Mount
  eggs: Ref[]
  nodes: Ref[]
  servers: Ref[]
}

export function AdminMounts() {
  const { t } = useTranslation('admin')
  const q = useQuery<Data<Mount[]>>(`${P}/mounts`)
  const [creating, setCreating] = useState(false)
  const navigate = useNavigate()
  const list = q.data?.data ?? []
  return (
    <Card
      title={t('mounts.title')}
      actions={
        <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
          {t('mounts.create')}
        </Button>
      }
    >
      <p className="mb-4 text-sm text-zinc-400">{t('mounts.hint')}</p>
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('mounts.empty')} />
      ) : (
        <Table head={[t('mounts.name'), t('mounts.source'), t('mounts.target'), t('mounts.eggs'), t('mounts.nodes'), t('mounts.servers')]}>
          {list.map((m) => (
            <tr key={m.id}>
              <Td>
                <Link to={`/admin/mounts/${m.id}`} className="text-zinc-100 hover:text-ember-400">
                  {m.name}
                </Link>
                {m.read_only && (
                  <span className="ms-2">
                    <Badge>{t('mounts.readOnly')}</Badge>
                  </span>
                )}
              </Td>
              <Td className="font-mono text-xs">{m.source}</Td>
              <Td className="font-mono text-xs">{m.target}</Td>
              <Td>{m.eggs_count}</Td>
              <Td>{m.nodes_count}</Td>
              <Td>{m.servers_count}</Td>
            </tr>
          ))}
        </Table>
      )}
      {creating && <MountModal onClose={() => setCreating(false)} onSaved={async (id) => navigate(`/admin/mounts/${id}`)} />}
    </Card>
  )
}

function MountModal({ mount, onClose, onSaved }: { mount?: Mount; onClose: () => void; onSaved: (id: number) => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState({ name: mount?.name ?? '', description: mount?.description ?? '', source: mount?.source ?? '', target: mount?.target ?? '' })
  const [readOnly, setReadOnly] = useState(mount?.read_only ?? false)
  const [userMountable, setUserMountable] = useState(mount?.user_mountable ?? false)
  const a = useAction()
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value })
  return (
    <Modal open title={mount ? t('mounts.edit') : t('mounts.create')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          const body = { ...f, read_only: readOnly, user_mountable: userMountable }
          let id = mount?.id
          const ok = await a.run(async () => {
            if (mount) await api.patch(`${P}/mounts/${mount.id}`, body)
            else id = (await api.post<Data<{ id: number }>>(`${P}/mounts`, body)).data.id
          })
          if (ok && id) {
            await onSaved(id)
            onClose()
          }
        }}
      >
        <Field label={t('mounts.name')}>
          <Input autoFocus value={f.name} onChange={set('name')} />
        </Field>
        <Field label={t('mounts.description')}>
          <Textarea rows={2} value={f.description} onChange={set('description')} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('mounts.source')} hint={t('mounts.sourceHint')}>
            <Input value={f.source} onChange={set('source')} placeholder="/srv/shared" />
          </Field>
          <Field label={t('mounts.target')} hint={t('mounts.targetHint')}>
            <Input value={f.target} onChange={set('target')} placeholder="/mnt/shared" />
          </Field>
        </div>
        <Toggle checked={readOnly} onChange={setReadOnly} label={t('mounts.readOnly')} />
        <Toggle checked={userMountable} onChange={setUserMountable} label={t('mounts.userMountable')} />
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

export function AdminMountView() {
  const { t } = useTranslation('admin')
  const { mountId } = useParams()
  const navigate = useNavigate()
  const url = `${P}/mounts/${mountId}`
  const q = useQuery<Data<MountDetail>>(url)
  const [editing, setEditing] = useState(false)
  const [adding, setAdding] = useState<'eggs' | 'nodes'>()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const { mount: m, eggs, nodes, servers } = q.data.data
  const list = (kind: 'eggs' | 'nodes', items: Ref[]) => (
    <Card
      title={t(`mounts.${kind}`)}
      actions={
        <Button size="sm" onClick={() => setAdding(kind)}>
          {t('mounts.add')}
        </Button>
      }
    >
      {items.length === 0 ? (
        <Empty title={t('mounts.none')} />
      ) : (
        <ul className="divide-y divide-tint/[0.06]">
          {items.map((i) => (
            <li key={i.id} className="flex items-center justify-between py-2 text-sm">
              <span>
                <span className="text-zinc-100">{i.name}</span> <span className="text-xs text-zinc-500">{i.group}</span>
              </span>
              <ConfirmButton
                label={t('mounts.remove')}
                title={t('mounts.remove')}
                body={t('mounts.removeBody', { name: i.name })}
                onConfirm={async () => (await api.del(`${url}/${kind}/${i.id}`), await q.reload())}
              />
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
  return (
    <div className="space-y-6">
      <Card
        title={
          <span className="flex items-center gap-2">
            <Link to="/admin/mounts" className="text-zinc-500 hover:text-zinc-300">
              {t('tabs.mounts')}
            </Link>
            <span className="text-zinc-600">/</span>
            {m.name}
          </span>
        }
        actions={
          <div className="flex gap-2">
            <Button size="sm" onClick={() => setEditing(true)}>
              {t('ui.edit', { ns: 'common' })}
            </Button>
            <ConfirmButton
              label={t('ui.delete', { ns: 'common' })}
              title={t('mounts.deleteTitle')}
              body={t('mounts.deleteBody', { name: m.name })}
              onConfirm={async () => (await api.del(url), navigate('/admin/mounts'))}
            />
          </div>
        }
      >
        <dl className="grid gap-4 text-sm sm:grid-cols-4">
          <div>
            <dt className="text-xs text-zinc-500">{t('mounts.source')}</dt>
            <dd className="font-mono text-xs text-zinc-300">{m.source}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('mounts.target')}</dt>
            <dd className="font-mono text-xs text-zinc-300">{m.target}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('mounts.readOnly')}</dt>
            <dd>{m.read_only ? t('ui.yes', { ns: 'common' }) : t('ui.no', { ns: 'common' })}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('mounts.userMountable')}</dt>
            <dd>{m.user_mountable ? t('ui.yes', { ns: 'common' }) : t('ui.no', { ns: 'common' })}</dd>
          </div>
        </dl>
        {m.description && <p className="mt-4 text-sm text-zinc-400">{m.description}</p>}
      </Card>
      <div className="grid gap-6 lg:grid-cols-2">
        {list('eggs', eggs)}
        {list('nodes', nodes)}
      </div>
      <Card title={t('mounts.servers')}>
        {servers.length === 0 ? (
          <Empty title={t('mounts.none')} />
        ) : (
          <ul className="space-y-1 text-sm">
            {servers.map((s) => (
              <li key={s.id}>
                <Link to={`/admin/servers/${s.id}`} className="text-ember-400 hover:underline">
                  {s.name}
                </Link>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {editing && <MountModal mount={m} onClose={() => setEditing(false)} onSaved={q.reload} />}
      {adding && <AttachModal kind={adding} url={url} onClose={() => setAdding(undefined)} onSaved={q.reload} />}
    </div>
  )
}

function AttachModal({ kind, url, onClose, onSaved }: { kind: 'eggs' | 'nodes'; url: string; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const nests = useQuery<List<Nest & { relationships?: { eggs?: List<Egg> } }>>(kind === 'eggs' ? `${A}/nests?include=eggs&per_page=100` : null)
  const nodes = useQuery<List<Node>>(kind === 'nodes' ? `${A}/nodes?per_page=100` : null)
  const [picked, setPicked] = useState<string[]>([])
  const a = useAction()
  return (
    <Modal open title={t(`mounts.add${kind === 'eggs' ? 'Eggs' : 'Nodes'}`)} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          if (await a.run(() => api.post(`${url}/${kind}`, { [kind]: picked.map(Number) }))) {
            await onSaved()
            onClose()
          }
        }}
      >
        <p className="text-xs text-zinc-500">{t('mounts.multiHint')}</p>
        <Select multiple size={10} value={picked} onChange={(e) => setPicked(Array.from(e.target.selectedOptions, (o) => o.value))}>
          {kind === 'eggs'
            ? nests.data?.data.map(({ attributes: n }) => (
                <optgroup key={n.id} label={n.name}>
                  {n.relationships?.eggs?.data.map(({ attributes: e }) => (
                    <option key={e.id} value={e.id}>
                      {e.name}
                    </option>
                  ))}
                </optgroup>
              ))
            : nodes.data?.data.map(({ attributes: n }) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
        </Select>
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy} disabled={picked.length === 0}>
            {t('mounts.add')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
