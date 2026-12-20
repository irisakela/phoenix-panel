import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Pager, Select, Table, Td, Textarea, Toggle } from '../../components/ui'
import { api, qs, useAction, useQuery, type Item, type List } from '../../lib/api'
import { mib } from '../../lib/format'
import { Sensitive, useMaskIps } from '../../lib/privacy'
import { A, P, num, type Location, type Node } from './common'

export function AdminNodes() {
  const { t } = useTranslation('admin')
  const q = useQuery<List<Node>>(`${A}/nodes?per_page=100&include=location`)
  const [params, setParams] = useSearchParams()
  // ?new opens the create form, so other admin pages can link straight to it.
  const [creating, setCreating] = useState(params.has('new'))
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <Card
      title={t('nodes.title')}
      actions={
        <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
          {t('nodes.create')}
        </Button>
      }
    >
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('nodes.empty')} />
      ) : (
        <Table head={[t('nodes.name'), t('nodes.fqdn'), t('nodes.memory'), t('nodes.disk'), '']}>
          {list.map((n) => (
            <tr key={n.id} className="hover:bg-tint/[0.02]">
              <Td>
                <Link to={String(n.id)} className="font-medium text-zinc-100 hover:text-ember-400">
                  {n.name}
                </Link>
              </Td>
              <Td className="font-mono text-xs text-zinc-400">
                <Sensitive value={`${n.scheme}://${n.fqdn}:${n.daemon_listen}`} kind="host" />
              </Td>
              <Td className="text-zinc-400 tabular-nums">{mib(n.memory, '∞')}</Td>
              <Td className="text-zinc-400 tabular-nums">{mib(n.disk, '∞')}</Td>
              <Td className="text-end">
                {n.maintenance_mode ? <Badge tone="amber">{t('nodes.maintenance')}</Badge> : n.public ? <Badge tone="green">{t('nodes.public')}</Badge> : <Badge>{t('nodes.private')}</Badge>}
              </Td>
            </tr>
          ))}
        </Table>
      )}
      {creating && <NodeModal onClose={() => (setCreating(false), params.has('new') && setParams((p) => (p.delete('new'), p), { replace: true }))} onSaved={q.reload} />}
    </Card>
  )
}

export function NodeModal({ node, onClose, onSaved }: { node?: Node; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const locations = useQuery<List<Location>>(`${A}/locations?per_page=100`)
  const [f, setF] = useState({
    name: node?.name ?? '',
    description: node?.description ?? '',
    location_id: String(node?.location_id ?? ''),
    fqdn: node?.fqdn ?? '',
    scheme: node?.scheme ?? 'https',
    behind_proxy: node?.behind_proxy ?? false,
    public: node?.public ?? true,
    maintenance_mode: node?.maintenance_mode ?? false,
    memory: String(node?.memory ?? ''),
    memory_overallocate: String(node?.memory_overallocate ?? 0),
    disk: String(node?.disk ?? ''),
    disk_overallocate: String(node?.disk_overallocate ?? 0),
    upload_size: String(node?.upload_size ?? 100),
    daemon_listen: String(node?.daemon_listen ?? 8080),
    daemon_sftp: String(node?.daemon_sftp ?? 2022),
    daemon_base: node?.daemon_base ?? '/var/lib/pterodactyl/volumes',
  })
  const a = useAction()
  const text = (k: keyof typeof f) => ({ value: f[k] as string, onChange: (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value }) })
  const firstLocation = locations.data?.data[0]?.attributes.id
  return (
    <Modal open wide title={node ? t('nodes.edit') : t('nodes.create')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          const body = {
            ...f,
            location_id: num(f.location_id) ?? firstLocation,
            memory: num(f.memory),
            memory_overallocate: num(f.memory_overallocate),
            disk: num(f.disk),
            disk_overallocate: num(f.disk_overallocate),
            upload_size: num(f.upload_size),
            daemon_listen: num(f.daemon_listen),
            daemon_sftp: num(f.daemon_sftp),
          }
          if (await a.run(() => (node ? api.patch(`${A}/nodes/${node.id}`, body) : api.post(`${A}/nodes`, body)))) {
            await onSaved()
            onClose()
          }
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('nodes.name')}>
            <Input {...text('name')} />
          </Field>
          <Field label={t('nodes.location')}>
            <Select {...text('location_id')}>
              {locations.data?.data.map(({ attributes: l }) => (
                <option key={l.id} value={l.id}>
                  {l.short}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('nodes.fqdn')} hint={t('nodes.fqdnHint')}>
            <Input {...text('fqdn')} />
          </Field>
          <Field label={t('nodes.scheme')}>
            <Select {...text('scheme')}>
              <option value="https">https</option>
              <option value="http">http</option>
            </Select>
          </Field>
          <Field label={t('nodes.memoryMib')}>
            <Input type="number" {...text('memory')} />
          </Field>
          <Field label={t('nodes.overallocate')}>
            <Input type="number" {...text('memory_overallocate')} />
          </Field>
          <Field label={t('nodes.diskMib')}>
            <Input type="number" {...text('disk')} />
          </Field>
          <Field label={t('nodes.overallocate')}>
            <Input type="number" {...text('disk_overallocate')} />
          </Field>
          <Field label={t('nodes.daemonPort')}>
            <Input type="number" {...text('daemon_listen')} />
          </Field>
          <Field label={t('nodes.sftpPort')}>
            <Input type="number" {...text('daemon_sftp')} />
          </Field>
          <Field label={t('nodes.uploadSize')}>
            <Input type="number" {...text('upload_size')} />
          </Field>
          <Field label={t('nodes.daemonBase')}>
            <Input {...text('daemon_base')} />
          </Field>
        </div>
        <Field label={t('nodes.description')}>
          <Textarea rows={2} {...text('description')} />
        </Field>
        <div className="flex flex-wrap gap-6">
          <Toggle checked={f.public} onChange={(v) => setF({ ...f, public: v })} label={t('nodes.public')} />
          <Toggle checked={f.behind_proxy} onChange={(v) => setF({ ...f, behind_proxy: v })} label={t('nodes.behindProxy')} />
          <Toggle checked={f.maintenance_mode} onChange={(v) => setF({ ...f, maintenance_mode: v })} label={t('nodes.maintenance')} />
        </div>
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

interface AdminAllocation {
  id: number
  ip: string
  alias: string | null
  port: number
  notes: string | null
  assigned: boolean
}

export function AdminNodeView() {
  const { t } = useTranslation('admin')
  const { nodeId } = useParams()
  const navigate = useNavigate()
  const url = `${A}/nodes/${nodeId}`
  const q = useQuery<Item<Node>>(url)
  const [editing, setEditing] = useState(false)
  const [config, setConfig] = useState<string>()
  const [deploy, setDeploy] = useState<string>()
  const a = useAction()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const n = q.data.attributes
  return (
    <div className="space-y-6">
      <Card
        title={
          <span className="flex items-center gap-2">
            <Link to="/admin/nodes" className="text-zinc-500 hover:text-zinc-300">
              {t('tabs.nodes')}
            </Link>
            <span className="text-zinc-600">/</span>
            {n.name}
          </span>
        }
        actions={
          <>
            <Button size="sm" variant="primary" busy={a.busy} onClick={() => a.run(async () => setDeploy((await api.post<{ command: string }>(`${P}/nodes/${n.id}/deploy-token`)).command))}>
              {t('nodes.autoDeploy')}
            </Button>
            <Button size="sm" busy={a.busy} onClick={() => a.run(async () => setConfig(JSON.stringify(await api.get(`${url}/configuration`), null, 2)))}>
              {t('nodes.configuration')}
            </Button>
            <Button size="sm" onClick={() => setEditing(true)}>
              {t('ui.edit', { ns: 'common' })}
            </Button>
            <ConfirmButton
              label={t('ui.delete', { ns: 'common' })}
              title={t('nodes.deleteTitle')}
              body={t('nodes.deleteBody', { name: n.name })}
              onConfirm={async () => (await api.del(url), navigate('/admin/nodes'))}
            />
          </>
        }
      >
        <dl className="grid gap-4 text-sm sm:grid-cols-4">
          <div>
            <dt className="text-xs text-zinc-500">{t('nodes.fqdn')}</dt>
            <dd className="font-mono text-zinc-200">
              <Sensitive value={`${n.scheme}://${n.fqdn}:${n.daemon_listen}`} kind="host" />
            </dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('nodes.memory')}</dt>
            <dd className="text-zinc-200">{`${mib(n.allocated_resources?.memory ?? 0, '0')} / ${mib(n.memory, '∞')}`}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('nodes.disk')}</dt>
            <dd className="text-zinc-200">{`${mib(n.allocated_resources?.disk ?? 0, '0')} / ${mib(n.disk, '∞')}`}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('nodes.sftpPort')}</dt>
            <dd className="text-zinc-200">{n.daemon_sftp}</dd>
          </div>
        </dl>
        <ErrorText>{a.error}</ErrorText>
      </Card>
      <Allocations url={`${url}/allocations`} />
      {editing && <NodeModal node={n} onClose={() => setEditing(false)} onSaved={q.reload} />}
      <Modal open={!!deploy} wide title={t('nodes.autoDeploy')} onClose={() => setDeploy(undefined)}>
        <p className="mb-3 text-sm text-zinc-400">{t('nodes.autoDeployHint')}</p>
        <pre className="overflow-auto rounded-xl bg-ink-950 p-4 font-mono text-xs break-all whitespace-pre-wrap text-zinc-300">{deploy}</pre>
        <div className="mt-3 flex justify-end">
          <Button size="sm" onClick={() => void navigator.clipboard.writeText(deploy ?? '')}>
            {t('nodes.copy')}
          </Button>
        </div>
      </Modal>
      <Modal open={!!config} wide title={t('nodes.configuration')} onClose={() => setConfig(undefined)}>
        <p className="mb-3 text-sm text-zinc-400">{t('nodes.configurationHint')}</p>
        <pre className="max-h-[60vh] overflow-auto rounded-xl bg-ink-950 p-4 font-mono text-xs text-zinc-300">{config}</pre>
      </Modal>
    </div>
  )
}

function Allocations({ url }: { url: string }) {
  const { t } = useTranslation('admin')
  const mask = useMaskIps()
  const [page, setPage] = useState(1)
  const q = useQuery<List<AdminAllocation>>(`${url}${qs({ page, per_page: 50 })}`)
  const [form, setForm] = useState({ ip: '', ports: '', alias: '' })
  const a = useAction()
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_2fr]">
      <Card title={t('allocations.create')}>
        <form
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault()
            const body = { ip: form.ip, alias: form.alias || undefined, ports: form.ports.split(/[\s,]+/).filter(Boolean) }
            if (await a.run(() => api.post(url, body))) {
              setForm({ ...form, ports: '' })
              await q.reload()
            }
          }}
        >
          <Field label={t('allocations.ip')}>
            <Input value={form.ip} onChange={(e) => setForm({ ...form, ip: e.target.value })} placeholder="0.0.0.0" />
          </Field>
          <Field label={t('allocations.alias')}>
            <Input value={form.alias} onChange={(e) => setForm({ ...form, alias: e.target.value })} />
          </Field>
          <Field label={t('allocations.ports')} hint={t('allocations.portsHint')}>
            <Input value={form.ports} onChange={(e) => setForm({ ...form, ports: e.target.value })} placeholder="25565, 25570-25580" />
          </Field>
          <ErrorText>{a.error}</ErrorText>
          <div className="flex justify-end">
            <Button type="submit" variant="primary" busy={a.busy}>
              {t('allocations.create')}
            </Button>
          </div>
        </form>
      </Card>
      <Card title={t('allocations.title', { count: q.data?.meta?.pagination?.total ?? 0 })}>
        {q.loading && !q.data ? (
          <Loading />
        ) : list.length === 0 ? (
          <Empty title={t('allocations.empty')} />
        ) : (
          <Table head={[t('allocations.address'), t('allocations.alias'), '']}>
            {list.map((al) => (
              <tr key={al.id}>
                <Td className="font-mono text-xs text-zinc-200">
                  <Sensitive value={`${al.ip}:${al.port}`} />
                </Td>
                <Td className="text-zinc-400">{al.alias && <Sensitive value={al.alias} />}</Td>
                <Td className="text-end">
                  {al.assigned ? (
                    <Badge tone="ember">{t('allocations.assigned')}</Badge>
                  ) : (
                    <ConfirmButton
                      label={t('ui.delete', { ns: 'common' })}
                      title={t('allocations.deleteTitle')}
                      body={t('allocations.deleteBody', { address: mask(`${al.ip}:${al.port}`) })}
                      onConfirm={async () => (await api.del(`${url}/${al.id}`), await q.reload())}
                    />
                  )}
                </Td>
              </tr>
            ))}
          </Table>
        )}
        <Pager page={page} pages={q.data?.meta?.pagination?.total_pages ?? 1} onPage={setPage} />
      </Card>
    </div>
  )
}
