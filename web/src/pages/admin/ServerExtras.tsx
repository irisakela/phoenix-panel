// Admin server sections beyond details and resources: startup, network,
// databases, mounts and transfers (the upstream server "manage" tabs).
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, ConfirmButton, Copyable, Empty, ErrorText, Field, Input, Loading, Select, SuccessText, Table, Td, Textarea, Toggle } from '../../components/ui'
import { api, useAction, useQuery, type Item, type List } from '../../lib/api'
import { Sensitive, useMaskIps } from '../../lib/privacy'
import { A, P, type AdminServer, type Data, type DatabaseHost, type Egg, type Mount, type Node } from './common'

interface ServerVariable {
  name: string
  description: string
  env_variable: string
  default_value: string
  server_value: string | null
  rules: string
}

interface Allocation {
  id: number
  ip: string
  alias: string | null
  port: number
  notes: string | null
  assigned: boolean
}

type ServerWith = AdminServer & {
  relationships?: { variables?: List<ServerVariable>; allocations?: List<Allocation> }
}

const mono = 'font-mono text-xs'

export function StartupCard({ server, onSaved }: { server: AdminServer; onSaved: () => Promise<void> }) {
  const q = useQuery<Item<ServerWith>>(`${A}/servers/${server.id}?include=variables`)
  const eggs = useQuery<List<Egg>>(`${A}/nests/${server.nest}/eggs`)
  if (!q.data || !eggs.data) return <Loading />
  return <StartupForm key={q.data.attributes.egg} server={q.data.attributes} eggs={eggs.data.data.map((d) => d.attributes)} onSaved={async () => (await q.reload(), await onSaved())} />
}

function StartupForm({ server, eggs, onSaved }: { server: ServerWith; eggs: Egg[]; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const vars = server.relationships?.variables?.data?.map((d) => d.attributes) ?? []
  const [egg, setEgg] = useState(String(server.egg))
  const [startup, setStartup] = useState(server.container.startup_command)
  const [image, setImage] = useState(server.container.image)
  const [env, setEnv] = useState<Record<string, string>>(Object.fromEntries(vars.map((v) => [v.env_variable, v.server_value ?? v.default_value ?? ''])))
  const [skip, setSkip] = useState(false)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const current = eggs.find((e) => String(e.id) === egg)
  const changedEgg = egg !== String(server.egg)
  return (
    <Card title={t('servers.startupTitle')}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setSaved(false)
          const body = { startup, image, egg: Number(egg), environment: env, skip_scripts: skip }
          if (await a.run(() => api.patch(`${A}/servers/${server.id}/startup`, body))) {
            setSaved(true)
            await onSaved()
          }
        }}
      >
        <Field label={t('servers.startup')}>
          <Textarea rows={3} className={mono} value={startup} onChange={(e) => setStartup(e.target.value)} />
        </Field>
        {current && <DefaultStartup command={current.startup} value={startup} onUse={() => setStartup(current.startup)} />}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('servers.egg')} hint={changedEgg ? t('servers.eggChangeHint') : undefined}>
            <Select
              value={egg}
              onChange={(e) => {
                setEgg(e.target.value)
                const next = eggs.find((x) => String(x.id) === e.target.value)
                if (next) {
                  setStartup(next.startup)
                  setImage(Object.values(next.docker_images)[0] ?? next.docker_image)
                }
              }}
            >
              {eggs.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('servers.image')}>
            <Input className={mono} list="egg-images" value={image} onChange={(e) => setImage(e.target.value)} />
            <datalist id="egg-images">
              {Object.entries(current?.docker_images ?? {}).map(([name, img]) => (
                <option key={img} value={img}>
                  {name}
                </option>
              ))}
            </datalist>
          </Field>
        </div>
        {!changedEgg && vars.length > 0 && (
          <div className="grid gap-4 sm:grid-cols-2">
            {vars.map((v) => (
              <Field key={v.env_variable} label={v.name} hint={<span className={mono}>{v.env_variable}</span>}>
                <Input className={mono} value={env[v.env_variable] ?? ''} onChange={(e) => setEnv({ ...env, [v.env_variable]: e.target.value })} />
              </Field>
            ))}
          </div>
        )}
        <Toggle checked={skip} onChange={setSkip} label={t('servers.skipScripts')} />
        <ErrorText>{a.error}</ErrorText>
        <SuccessText>{saved && t('servers.savedStartup')}</SuccessText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {t('ui.save', { ns: 'common' })}
          </Button>
        </div>
      </form>
    </Card>
  )
}

/**
 * The egg's own startup command, shown under the startup editor so admins can
 * compare a customised command with the default and put the default back.
 */
function DefaultStartup({ command, value, onUse }: { command: string; value: string; onUse: () => void }) {
  const { t } = useTranslation('admin')
  const [copied, setCopied] = useState(false)
  const same = command.trim() === value.trim()
  return (
    <div className="rounded-xl border border-tint/[0.06] bg-ink-950/40 px-3.5 py-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="flex items-center gap-2 text-xs font-medium tracking-wide text-zinc-500 uppercase">
          {t('servers.defaultStartup')}
          {same ? <Badge tone="green">{t('servers.defaultInUse')}</Badge> : <Badge tone="amber">{t('servers.customStartup')}</Badge>}
        </p>
        <div className="flex gap-1.5">
          <Button size="sm" variant="ghost" onClick={() => void navigator.clipboard?.writeText(command).then(() => (setCopied(true), setTimeout(() => setCopied(false), 1200)))}>
            {copied ? t('servers.copied') : t('servers.copy')}
          </Button>
          <Button size="sm" disabled={same} onClick={onUse}>
            {t('servers.useDefault')}
          </Button>
        </div>
      </div>
      <p className={`mt-2 break-all text-zinc-300 ${mono}`}>{command || '–'}</p>
      <p className="mt-1.5 text-xs text-zinc-500">{t('servers.defaultStartupHint')}</p>
    </div>
  )
}

export function NetworkCard({ server, onSaved }: { server: AdminServer; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const mask = useMaskIps()
  const q = useQuery<Item<ServerWith>>(`${A}/servers/${server.id}?include=allocations`)
  const free = useQuery<List<Allocation>>(`${A}/nodes/${server.node}/allocations?per_page=500`)
  const [add, setAdd] = useState('')
  const a = useAction()
  const mine = q.data?.attributes.relationships?.allocations?.data?.map((d) => d.attributes) ?? []
  const available = free.data?.data.map((d) => d.attributes).filter((x) => !x.assigned) ?? []
  const build = (patch: Record<string, unknown>) =>
    a.run(async () => {
      const s = server
      await api.patch(`${A}/servers/${s.id}/build`, {
        allocation: s.allocation,
        memory: s.limits.memory,
        swap: s.limits.swap,
        disk: s.limits.disk,
        io: s.limits.io,
        cpu: s.limits.cpu,
        threads: s.limits.threads,
        feature_limits: s.feature_limits,
        ...patch,
      })
      await Promise.all([q.reload(), free.reload(), onSaved()])
    })
  return (
    <Card title={t('servers.network')}>
      {!q.data ? (
        <Loading />
      ) : (
        <div className="space-y-4">
          <ul className="divide-y divide-tint/[0.06]">
            {mine.map((al) => (
              <li key={al.id} className="flex items-center justify-between gap-2 py-2 text-sm">
                <span className={mono}>
                  <Sensitive value={`${al.alias ?? al.ip}:${al.port}`} />
                  {al.id === server.allocation && (
                    <span className="ms-2">
                      <Badge tone="ember">{t('servers.primary')}</Badge>
                    </span>
                  )}
                </span>
                {al.id !== server.allocation && (
                  <div className="flex gap-1">
                    <Button size="sm" variant="ghost" busy={a.busy} onClick={() => build({ allocation: al.id })}>
                      {t('servers.makePrimary')}
                    </Button>
                    <Button size="sm" variant="ghost" busy={a.busy} onClick={() => build({ remove_allocations: [al.id] })}>
                      {t('servers.removeAllocation')}
                    </Button>
                  </div>
                )}
              </li>
            ))}
          </ul>
          <div className="flex gap-2">
            <Select value={add} onChange={(e) => setAdd(e.target.value)}>
              <option value="">{t('servers.addAllocation')}</option>
              {available.map((al) => (
                <option key={al.id} value={al.id}>
                  {mask(`${al.alias ?? al.ip}:${al.port}`)}
                </option>
              ))}
            </Select>
            <Button disabled={!add} busy={a.busy} onClick={async () => (await build({ add_allocations: [Number(add)] })) && setAdd('')}>
              {t('mounts.add')}
            </Button>
          </div>
          <ErrorText>{a.error}</ErrorText>
        </div>
      )}
    </Card>
  )
}

interface ServerDatabase {
  id: number
  database: string
  username: string
  remote: string
  host: number
  relationships?: { password?: { attributes: { password: string } }; host?: { attributes: { name: string; host: string; port: number } } }
}

export function DatabasesCard({ server }: { server: AdminServer }) {
  const { t } = useTranslation('admin')
  const url = `${A}/servers/${server.id}/databases`
  const q = useQuery<List<ServerDatabase>>(`${url}?include=password,host`)
  const hosts = useQuery<Data<DatabaseHost[]>>(`${P}/databases`)
  const [f, setF] = useState({ database: '', remote: '%', host: '' })
  const a = useAction()
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <Card title={t('servers.databasesTitle')}>
      <div className="space-y-4">
        {!q.data ? (
          <Loading />
        ) : list.length === 0 ? (
          <Empty title={t('servers.noDatabases')} />
        ) : (
          <Table head={[t('databases.database'), t('databases.username'), t('databases.password'), t('databases.remote'), t('databases.host'), '']}>
            {list.map((d) => (
              <tr key={d.id}>
                <Td className={`${mono} text-zinc-100`}>{d.database}</Td>
                <Td className={mono}>{d.username}</Td>
                <Td>{d.relationships?.password && <Copyable value={d.relationships.password.attributes.password} />}</Td>
                <Td className={mono}>{d.remote}</Td>
                <Td className="text-zinc-400">{d.relationships?.host?.attributes.name}</Td>
                <Td className="text-end whitespace-nowrap">
                  <div className="flex justify-end gap-1">
                    <Button size="sm" variant="ghost" onClick={() => a.run(async () => (await api.post(`${url}/${d.id}/reset-password`), await q.reload()))}>
                      {t('servers.rotatePassword')}
                    </Button>
                    <ConfirmButton
                      label={t('ui.delete', { ns: 'common' })}
                      title={t('servers.deleteDatabase')}
                      body={t('servers.deleteDatabaseBody', { name: d.database })}
                      onConfirm={async () => (await api.del(`${url}/${d.id}`), await q.reload())}
                    />
                  </div>
                </Td>
              </tr>
            ))}
          </Table>
        )}
        <form
          className="grid gap-3 sm:grid-cols-4"
          onSubmit={async (e) => {
            e.preventDefault()
            const host = f.host || String(hosts.data?.data[0]?.id ?? '')
            if (await a.run(async () => (await api.post(url, { database: f.database, remote: f.remote, host: Number(host) }), await q.reload()))) setF({ ...f, database: '' })
          }}
        >
          <Input placeholder={t('servers.databaseName')} value={f.database} onChange={(e) => setF({ ...f, database: e.target.value })} />
          <Input placeholder={t('servers.databaseRemote')} value={f.remote} onChange={(e) => setF({ ...f, remote: e.target.value })} />
          <Select value={f.host} onChange={(e) => setF({ ...f, host: e.target.value })}>
            {hosts.data?.data.map((h) => (
              <option key={h.id} value={h.id}>
                {h.name}
              </option>
            ))}
          </Select>
          <Button type="submit" variant="primary" busy={a.busy} disabled={!f.database || !hosts.data?.data.length}>
            {t('servers.createDatabase')}
          </Button>
        </form>
        <ErrorText>{a.error}</ErrorText>
      </div>
    </Card>
  )
}

export function MountsCard({ server }: { server: AdminServer }) {
  const { t } = useTranslation('admin')
  const url = `${P}/servers/${server.id}/mounts`
  const q = useQuery<Data<(Mount & { attached: boolean })[]>>(url)
  const a = useAction()
  return (
    <Card title={t('servers.mounts')}>
      {!q.data ? (
        <Loading />
      ) : q.data.data.length === 0 ? (
        <Empty title={t('servers.noMounts')} body={t('servers.noMountsHint')} />
      ) : (
        <ul className="divide-y divide-tint/[0.06]">
          {q.data.data.map((m) => (
            <li key={m.id} className="flex items-center justify-between gap-2 py-2 text-sm">
              <span>
                <span className="text-zinc-100">{m.name}</span>{' '}
                <span className={`${mono} text-zinc-500`}>
                  {m.source} → {m.target}
                </span>
              </span>
              <Button
                size="sm"
                variant={m.attached ? 'ghost' : 'secondary'}
                busy={a.busy}
                onClick={() => a.run(async () => (m.attached ? await api.del(`${url}/${m.id}`) : await api.post(url, { mount_id: m.id }), await q.reload()))}
              >
                {m.attached ? t('mounts.remove') : t('mounts.add')}
              </Button>
            </li>
          ))}
        </ul>
      )}
      <ErrorText>{a.error}</ErrorText>
    </Card>
  )
}

export function TransferCard({ server, onSaved }: { server: AdminServer; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const mask = useMaskIps()
  const nodes = useQuery<List<Node>>(`${A}/nodes?per_page=100`)
  const [node, setNode] = useState('')
  const allocs = useQuery<List<Allocation>>(node ? `${A}/nodes/${node}/allocations?per_page=500` : null)
  const [allocation, setAllocation] = useState('')
  const [extra, setExtra] = useState<string[]>([])
  const [done, setDone] = useState(false)
  const a = useAction()
  const free = allocs.data?.data.map((d) => d.attributes).filter((x) => !x.assigned) ?? []
  return (
    <Card title={t('servers.transfer')}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setDone(false)
          const body = { node_id: Number(node), allocation_id: Number(allocation), allocation_additional: extra.map(Number) }
          if (await a.run(() => api.post(`${P}/servers/${server.id}/transfer`, body))) {
            setDone(true)
            await onSaved()
          }
        }}
      >
        <p className="text-sm text-zinc-400">{t('servers.transferHint')}</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('servers.node')}>
            <Select
              value={node}
              onChange={(e) => {
                setNode(e.target.value)
                setAllocation('')
                setExtra([])
              }}
            >
              <option value="">–</option>
              {nodes.data?.data
                .filter((d) => d.attributes.id !== server.node)
                .map(({ attributes: n }) => (
                  <option key={n.id} value={n.id}>
                    {n.name}
                  </option>
                ))}
            </Select>
          </Field>
          <Field label={t('servers.allocation')}>
            <Select value={allocation} onChange={(e) => setAllocation(e.target.value)} disabled={!node}>
              <option value="">–</option>
              {free.map((al) => (
                <option key={al.id} value={al.id}>
                  {mask(`${al.ip}:${al.port}`)}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        {free.length > 1 && (
          <Field label={t('servers.additionalAllocations')} hint={t('mounts.multiHint')}>
            <Select multiple size={5} value={extra} onChange={(e) => setExtra(Array.from(e.target.selectedOptions, (o) => o.value))}>
              {free
                .filter((al) => String(al.id) !== allocation)
                .map((al) => (
                  <option key={al.id} value={al.id}>
                    {mask(`${al.ip}:${al.port}`)}
                  </option>
                ))}
            </Select>
          </Field>
        )}
        <ErrorText>{a.error}</ErrorText>
        <SuccessText>{done && t('servers.transferStarted')}</SuccessText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy} disabled={!node || !allocation}>
            {t('servers.startTransfer')}
          </Button>
        </div>
      </form>
    </Card>
  )
}
