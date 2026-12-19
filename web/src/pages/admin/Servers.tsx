import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useParams } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Copyable, Empty, ErrorText, Field, Input, Loading, Modal, Pager, Select, SuccessText, Table, Td, Textarea, Toggle } from '../../components/ui'
import { api, qs, useAction, useQuery, type Item, type List } from '../../lib/api'
import { mib } from '../../lib/format'
import { useMaskEmail, useMaskIps } from '../../lib/privacy'
import { A, P, num, type AdminServer, type Egg, type Nest, type Node, type User } from './common'
import { DatabasesCard, MountsCard, NetworkCard, StartupCard, TransferCard } from './ServerExtras'

function statusBadge(s: AdminServer, t: (k: 'servers.suspended' | 'servers.installing' | 'servers.installFailed' | 'servers.active') => string) {
  if (s.suspended) return <Badge tone="red">{t('servers.suspended')}</Badge>
  if (s.status === 'installing') return <Badge tone="amber">{t('servers.installing')}</Badge>
  if (s.status === 'install_failed' || s.status === 'reinstall_failed') return <Badge tone="red">{t('servers.installFailed')}</Badge>
  return <Badge tone="green">{t('servers.active')}</Badge>
}

export function AdminServers() {
  const { t } = useTranslation('admin')
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const q = useQuery<List<AdminServer>>(`${A}/servers${qs({ page, per_page: 25, 'filter[name]': search || undefined, include: 'user,node' })}`)
  const [creating, setCreating] = useState(false)
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <Card
      title={t('servers.title')}
      actions={
        <>
          <Input type="search" placeholder={t('servers.search')} value={search} onChange={(e) => (setSearch(e.target.value), setPage(1))} className="max-w-56 py-1.5" />
          <Button size="sm" variant="primary" onClick={() => setCreating(true)}>
            {t('servers.create')}
          </Button>
        </>
      }
    >
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('servers.empty')} />
      ) : (
        <Table head={[t('servers.name'), t('servers.identifier'), t('servers.memory'), t('servers.disk'), '']}>
          {list.map((s) => (
            <tr key={s.id} className="hover:bg-tint/[0.02]">
              <Td>
                <Link to={String(s.id)} className="font-medium text-zinc-100 hover:text-ember-400">
                  {s.name}
                </Link>
              </Td>
              <Td className="font-mono text-xs text-zinc-400">{s.identifier}</Td>
              <Td className="text-zinc-400 tabular-nums">{mib(s.limits.memory, '∞')}</Td>
              <Td className="text-zinc-400 tabular-nums">{mib(s.limits.disk, '∞')}</Td>
              <Td className="text-end">{statusBadge(s, t)}</Td>
            </tr>
          ))}
        </Table>
      )}
      <Pager page={page} pages={q.data?.meta?.pagination?.total_pages ?? 1} onPage={setPage} />
      {creating && <CreateServer onClose={() => setCreating(false)} onSaved={q.reload} />}
    </Card>
  )
}

interface NodeAllocation {
  id: number
  ip: string
  port: number
  assigned: boolean
}

function CreateServer({ onClose, onSaved }: { onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const mask = useMaskIps()
  const maskEmail = useMaskEmail()
  const navigate = useNavigate()
  const users = useQuery<List<User>>(`${A}/users?per_page=100`)
  const nodes = useQuery<List<Node>>(`${A}/nodes?per_page=100`)
  const nests = useQuery<List<Nest>>(`${A}/nests?per_page=100`)
  const [f, setF] = useState({
    name: '',
    description: '',
    user: '',
    node: '',
    allocation: '',
    nest: '',
    egg: '',
    docker_image: '',
    startup: '',
    memory: '1024',
    swap: '0',
    disk: '5120',
    io: '500',
    cpu: '100',
    databases: '0',
    allocations: '0',
    backups: '0',
    start_on_completion: true,
  })
  const [env, setEnv] = useState<Record<string, string>>({})
  const eggs = useQuery<List<Egg>>(f.nest ? `${A}/nests/${f.nest}/eggs?include=variables` : null)
  const allocs = useQuery<List<NodeAllocation>>(f.node ? `${A}/nodes/${f.node}/allocations?per_page=500` : null)
  const egg = eggs.data?.data.find((e) => String(e.attributes.id) === f.egg)?.attributes
  const a = useAction()
  const text = (k: keyof typeof f) => ({ value: f[k] as string, onChange: (e: { target: { value: string } }) => setF((x) => ({ ...x, [k]: e.target.value })) })

  // Picking an egg fills in its image, startup command and variable defaults.
  const pickEgg = (id: string) => {
    const e = eggs.data?.data.find((x) => String(x.attributes.id) === id)?.attributes
    setF((x) => ({ ...x, egg: id, docker_image: e ? (Object.values(e.docker_images)[0] ?? e.docker_image) : '', startup: e?.startup ?? '' }))
    setEnv(Object.fromEntries((e?.relationships?.variables?.data ?? []).map((v) => [v.attributes.env_variable, v.attributes.default_value])))
  }

  const free = allocs.data?.data.map((d) => d.attributes).filter((al) => !al.assigned) ?? []
  return (
    <Modal open wide title={t('servers.create')} onClose={onClose}>
      <form
        className="space-y-5"
        onSubmit={async (e) => {
          e.preventDefault()
          await a.run(async () => {
            const r = await api.post<Item<AdminServer>>(`${A}/servers`, {
              name: f.name,
              description: f.description,
              user: num(f.user),
              egg: num(f.egg),
              docker_image: f.docker_image,
              startup: f.startup,
              environment: env,
              limits: { memory: num(f.memory), swap: num(f.swap), disk: num(f.disk), io: num(f.io), cpu: num(f.cpu) },
              feature_limits: { databases: num(f.databases), allocations: num(f.allocations), backups: num(f.backups) },
              allocation: { default: num(f.allocation) },
              start_on_completion: f.start_on_completion,
            })
            await onSaved()
            navigate(`/admin/servers/${r.attributes.id}`)
          })
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('servers.name')}>
            <Input autoFocus {...text('name')} />
          </Field>
          <Field label={t('servers.owner')}>
            <Select {...text('user')}>
              <option value="">–</option>
              {users.data?.data.map(({ attributes: u }) => (
                <option key={u.id} value={u.id}>
                  {`${u.username} (${maskEmail(u.email)})`}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('servers.node')}>
            <Select {...text('node')}>
              <option value="">–</option>
              {nodes.data?.data.map(({ attributes: n }) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('servers.allocation')}>
            <Select {...text('allocation')} disabled={!f.node}>
              <option value="">–</option>
              {free.map((al) => (
                <option key={al.id} value={al.id}>
                  {mask(`${al.ip}:${al.port}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('servers.nest')}>
            <Select {...text('nest')}>
              <option value="">–</option>
              {nests.data?.data.map(({ attributes: n }) => (
                <option key={n.id} value={n.id}>
                  {n.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('servers.egg')}>
            <Select value={f.egg} onChange={(e) => pickEgg(e.target.value)} disabled={!f.nest}>
              <option value="">–</option>
              {eggs.data?.data.map(({ attributes: e }) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <Field label={t('servers.description')}>
          <Textarea rows={2} {...text('description')} />
        </Field>
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-4">
          <Field label={t('servers.memoryMib')}>
            <Input type="number" {...text('memory')} />
          </Field>
          <Field label={t('servers.swapMib')}>
            <Input type="number" {...text('swap')} />
          </Field>
          <Field label={t('servers.diskMib')}>
            <Input type="number" {...text('disk')} />
          </Field>
          <Field label={t('servers.cpu')}>
            <Input type="number" {...text('cpu')} />
          </Field>
          <Field label={t('servers.io')}>
            <Input type="number" {...text('io')} />
          </Field>
          <Field label={t('servers.databases')}>
            <Input type="number" {...text('databases')} />
          </Field>
          <Field label={t('servers.allocations')}>
            <Input type="number" {...text('allocations')} />
          </Field>
          <Field label={t('servers.backups')}>
            <Input type="number" {...text('backups')} />
          </Field>
        </div>
        {egg && (
          <>
            <Field label={t('servers.image')}>
              <Input {...text('docker_image')} />
            </Field>
            <Field label={t('servers.startup')}>
              <Textarea rows={2} className="font-mono text-xs" {...text('startup')} />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              {(egg.relationships?.variables?.data ?? []).map(({ attributes: v }) => (
                <Field key={v.env_variable} label={v.name} hint={v.description}>
                  <Input value={env[v.env_variable] ?? ''} onChange={(e) => setEnv({ ...env, [v.env_variable]: e.target.value })} />
                </Field>
              ))}
            </div>
          </>
        )}
        <Toggle checked={f.start_on_completion} onChange={(v) => setF({ ...f, start_on_completion: v })} label={t('servers.startOnCompletion')} />
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('servers.create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export function AdminServerView() {
  const { t } = useTranslation('admin')
  const { serverId } = useParams()
  const navigate = useNavigate()
  const url = `${A}/servers/${serverId}`
  const q = useQuery<Item<AdminServer>>(url)
  const a = useAction()
  const [saved, setSaved] = useState<string>()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const s = q.data.attributes
  const run = (label: string, fn: () => Promise<unknown>) =>
    a.run(async () => {
      setSaved(undefined)
      await fn()
      await q.reload()
      setSaved(label)
    })

  return (
    <div className="space-y-6">
      <Card
        title={
          <span className="flex items-center gap-2">
            <Link to="/admin/servers" className="text-zinc-500 hover:text-zinc-300">
              {t('tabs.servers')}
            </Link>
            <span className="text-zinc-600">/</span>
            {s.name}
            {statusBadge(s, t)}
          </span>
        }
        actions={
          <Link to={`/server/${s.identifier}`} className="text-sm text-ember-400 hover:underline">
            {t('servers.openConsole')}
          </Link>
        }
      >
        <dl className="grid gap-4 text-sm sm:grid-cols-3">
          <div>
            <dt className="text-xs text-zinc-500">{t('servers.uuid')}</dt>
            <dd>
              <Copyable value={s.uuid} />
            </dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('servers.image')}</dt>
            <dd className="font-mono text-xs text-zinc-300">{s.container.image}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('servers.startup')}</dt>
            <dd className="truncate font-mono text-xs text-zinc-300" title={s.container.startup_command}>
              {s.container.startup_command}
            </dd>
          </div>
        </dl>
      </Card>
      <ErrorText>{a.error}</ErrorText>
      <SuccessText>{saved}</SuccessText>
      <div className="grid gap-6 lg:grid-cols-2">
        <DetailsForm server={s} onSave={(body) => run(t('servers.savedDetails'), () => api.patch(`${url}/details`, body))} busy={a.busy} />
        <BuildForm server={s} onSave={(body) => run(t('servers.savedBuild'), () => api.patch(`${url}/build`, body))} busy={a.busy} />
      </div>
      <div className="grid gap-6 lg:grid-cols-2">
        <StartupCard server={s} onSaved={q.reload} />
        <div className="space-y-6">
          <NetworkCard server={s} onSaved={q.reload} />
          <MountsCard server={s} />
        </div>
      </div>
      <DatabasesCard server={s} />
      <TransferCard server={s} onSaved={q.reload} />
      <Card title={t('servers.manage')}>
        <div className="flex flex-wrap gap-3">
          <ConfirmButton
            size="md"
            variant="secondary"
            label={t('servers.reinstall')}
            title={t('servers.reinstall')}
            body={t('servers.reinstallBody')}
            onConfirm={() => run(t('servers.reinstalled'), () => api.post(`${url}/reinstall`))}
          />
          {s.suspended ? (
            <Button busy={a.busy} onClick={() => run(t('servers.unsuspended'), () => api.post(`${url}/unsuspend`))}>
              {t('servers.unsuspend')}
            </Button>
          ) : (
            <ConfirmButton
              size="md"
              variant="secondary"
              label={t('servers.suspend')}
              title={t('servers.suspend')}
              body={t('servers.suspendBody')}
              onConfirm={() => run(t('servers.suspendedDone'), () => api.post(`${url}/suspend`))}
            />
          )}
          {s.status !== 'install_failed' && (
            <ConfirmButton
              size="md"
              variant="secondary"
              label={t('servers.toggleInstall')}
              title={t('servers.toggleInstall')}
              body={t('servers.toggleInstallBody')}
              onConfirm={() => run(t('servers.installToggled'), () => api.post(`${P}/servers/${s.id}/toggle-install`))}
            />
          )}
          <ConfirmButton
            size="md"
            label={t('servers.delete')}
            title={t('servers.delete')}
            body={t('servers.deleteBody', { name: s.name })}
            onConfirm={async () => (await api.del(url), navigate('/admin/servers'))}
          />
          <ConfirmButton
            size="md"
            label={t('servers.forceDelete')}
            title={t('servers.forceDelete')}
            body={t('servers.forceDeleteBody')}
            onConfirm={async () => (await api.del(`${url}/force`), navigate('/admin/servers'))}
          />
        </div>
      </Card>
    </div>
  )
}

function DetailsForm({ server, onSave, busy }: { server: AdminServer; onSave: (b: unknown) => void; busy: boolean }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState({ name: server.name, description: server.description, user: String(server.user), external_id: server.external_id ?? '' })
  return (
    <Card title={t('servers.details')}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          onSave({ ...f, user: Number(f.user), external_id: f.external_id || null })
        }}
      >
        <Field label={t('servers.name')}>
          <Input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} />
        </Field>
        <Field label={t('servers.ownerId')}>
          <Input type="number" value={f.user} onChange={(e) => setF({ ...f, user: e.target.value })} />
        </Field>
        <Field label={t('servers.externalId')}>
          <Input value={f.external_id} onChange={(e) => setF({ ...f, external_id: e.target.value })} />
        </Field>
        <Field label={t('servers.description')}>
          <Textarea rows={2} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} />
        </Field>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function BuildForm({ server, onSave, busy }: { server: AdminServer; onSave: (b: unknown) => void; busy: boolean }) {
  const { t } = useTranslation('admin')
  const s = (n: number) => String(n)
  const [f, setF] = useState({
    memory: s(server.limits.memory),
    swap: s(server.limits.swap),
    disk: s(server.limits.disk),
    io: s(server.limits.io),
    cpu: s(server.limits.cpu),
    threads: server.limits.threads ?? '',
    databases: s(server.feature_limits.databases),
    allocations: s(server.feature_limits.allocations),
    backups: s(server.feature_limits.backups),
  })
  const [oom, setOom] = useState(server.limits.oom_disabled)
  const field = (k: keyof typeof f, label: string) => (
    <Field label={label}>
      <Input type={k === 'threads' ? 'text' : 'number'} value={f[k]} onChange={(e) => setF({ ...f, [k]: e.target.value })} />
    </Field>
  )
  return (
    <Card title={t('servers.build')}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          onSave({
            allocation: server.allocation,
            memory: num(f.memory),
            swap: num(f.swap),
            disk: num(f.disk),
            io: num(f.io),
            cpu: num(f.cpu),
            threads: f.threads || null,
            oom_disabled: oom,
            feature_limits: { databases: num(f.databases), allocations: num(f.allocations), backups: num(f.backups) },
          })
        }}
      >
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
          {field('memory', t('servers.memoryMib'))}
          {field('swap', t('servers.swapMib'))}
          {field('disk', t('servers.diskMib'))}
          {field('cpu', t('servers.cpu'))}
          {field('io', t('servers.io'))}
          {field('threads', t('servers.threads'))}
          {field('databases', t('servers.databases'))}
          {field('allocations', t('servers.allocations'))}
          {field('backups', t('servers.backups'))}
        </div>
        <Toggle checked={oom} onChange={setOom} label={t('servers.oomDisabled')} />
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Card>
  )
}
