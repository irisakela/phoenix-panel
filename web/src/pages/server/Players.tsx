import { useState, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, Empty, ErrorText, Field, Input, Loading, Modal, Table, Td, Toggle } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { useServer } from './context'

// The Minecraft player manager (Phoenix): who is online, the whitelist,
// operators and bans, changed with console commands sent through Wings.

interface Online {
  known: boolean
  count: number
  max: number
  players: string[]
}

interface Player {
  name: string
  uuid: string
}

interface Operator extends Player {
  level: number
}

interface Ban extends Player {
  reason: string
  source: string
  created: string
  expires: string
}

interface Info {
  state: string
  online: Online | null
  whitelist_enabled: boolean | null
  whitelist: Player[]
  operators: Operator[]
  banned: Ban[]
  can: { kick: boolean; ban: boolean; whitelist: boolean; op: boolean }
}

type Action = 'kick' | 'ban' | 'pardon' | 'whitelist-add' | 'whitelist-remove' | 'whitelist-on' | 'whitelist-off' | 'op' | 'deop'
type View = 'online' | 'whitelist' | 'operators' | 'banned'

const NAME = /^[.*]?[A-Za-z0-9_]{1,24}$/

const lower = (s: string) => s.toLowerCase()
const has = (list: Player[], name: string) => list.some((p) => lower(p.name) === lower(name))

export function Players() {
  const { t } = useTranslation('server')
  const { base } = useServer()
  const q = useQuery<{ data: Info }>(`${base}/players`)
  const [view, setView] = useState<View>('online')
  const [refreshing, setRefreshing] = useState(false)
  const [asking, setAsking] = useState<{
    action: 'kick' | 'ban'
    player: string
  }>()
  const a = useAction()

  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.data
  const running = d.state === 'running'

  const refresh = async () => {
    setRefreshing(true)
    await q.reload()
    setRefreshing(false)
  }
  // The server writes its list files right after the command, so look a
  // moment later.
  const run = (action: Action, player = '', reason = '') =>
    a.run(async () => {
      await api.post(`${base}/players`, { action, player, reason })
      await new Promise((r) => setTimeout(r, 800))
      await q.reload()
    })

  const views: { id: View; label: string; count: number | null }[] = [
    {
      id: 'online',
      label: t('players.online'),
      count: d.online?.known ? d.online.count : null,
    },
    {
      id: 'whitelist',
      label: t('players.whitelist'),
      count: d.whitelist.length,
    },
    {
      id: 'operators',
      label: t('players.operators'),
      count: d.operators.length,
    },
    { id: 'banned', label: t('players.banned'), count: d.banned.length },
  ]

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          className="flex gap-1 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-1 text-sm max-sm:grid max-sm:w-full max-sm:grid-cols-2"
          role="tablist"
          aria-label={t('players.title')}
        >
          {views.map((v) => (
            <button
              key={v.id}
              type="button"
              role="tab"
              aria-selected={view === v.id}
              onClick={() => setView(v.id)}
              className={`flex items-center gap-1.5 rounded-lg px-3 py-1.5 whitespace-nowrap transition-colors max-md:min-h-9 max-sm:flex-1 max-sm:justify-center ${view === v.id ? 'bg-tint/[0.08] text-fg' : 'text-zinc-400 hover:text-zinc-200'}`}
            >
              {v.label}
              {v.count !== null && <span className="text-xs text-zinc-500 tabular-nums">{v.count}</span>}
            </button>
          ))}
        </div>
        <Button size="sm" onClick={refresh} busy={refreshing} className="max-sm:w-full">
          {t('players.refresh')}
        </Button>
      </div>

      {!running && <Note>{t('players.offline')}</Note>}
      {running && d.online && !d.online.known && <Note>{t('players.noAnswer')}</Note>}
      {!asking && <ErrorText>{a.error}</ErrorText>}

      {view === 'online' && (
        <Card
          title={
            d.online?.known
              ? t('players.onlineCount', {
                  count: d.online.count,
                  max: d.online.max,
                })
              : t('players.online')
          }
        >
          {!running || !d.online?.known || d.online.players.length === 0 ? (
            <Empty title={running ? t('players.nobody') : t('players.offlineTitle')} body={running ? t('players.nobodyBody') : undefined} />
          ) : (
            <Table head={[t('players.player'), t('players.status'), '']}>
              {d.online.players.map((name) => {
                const op = has(d.operators, name)
                const listed = has(d.whitelist, name)
                return (
                  <tr key={name}>
                    <Td>
                      <Name name={name} />
                    </Td>
                    <Td>
                      <div className="flex flex-wrap gap-1">
                        {op && <Badge tone="ember">{t('players.operator')}</Badge>}
                        {listed && <Badge tone="green">{t('players.whitelisted')}</Badge>}
                        {!op && !listed && <span className="text-zinc-500">—</span>}
                      </div>
                    </Td>
                    <Td className="text-end whitespace-nowrap">
                      <div className="flex flex-wrap justify-end gap-1 max-sm:grid max-sm:w-full max-sm:grid-cols-2">
                        {d.can.op && (
                          <Button size="sm" variant="ghost" disabled={a.busy} onClick={() => run(op ? 'deop' : 'op', name)}>
                            {op ? t('players.deop') : t('players.op')}
                          </Button>
                        )}
                        {d.can.whitelist && (
                          <Button size="sm" variant="ghost" disabled={a.busy} onClick={() => run(listed ? 'whitelist-remove' : 'whitelist-add', name)}>
                            {listed ? t('players.unwhitelist') : t('players.addWhitelist')}
                          </Button>
                        )}
                        {d.can.kick && (
                          <Button size="sm" disabled={a.busy} onClick={() => setAsking({ action: 'kick', player: name })}>
                            {t('players.kick')}
                          </Button>
                        )}
                        {d.can.ban && (
                          <Button size="sm" variant="danger" disabled={a.busy} onClick={() => setAsking({ action: 'ban', player: name })}>
                            {t('players.ban')}
                          </Button>
                        )}
                      </div>
                    </Td>
                  </tr>
                )
              })}
            </Table>
          )}
        </Card>
      )}

      {view === 'whitelist' && (
        <Card
          title={t('players.whitelist')}
          actions={
            d.can.whitelist &&
            d.whitelist_enabled !== null && (
              <Toggle
                checked={d.whitelist_enabled}
                label={d.whitelist_enabled ? t('players.whitelistOn') : t('players.whitelistOff')}
                onChange={(on) => running && !a.busy && void run(on ? 'whitelist-on' : 'whitelist-off')}
              />
            )
          }
        >
          <div className="space-y-4">
            {d.can.whitelist && <AddForm disabled={!running || a.busy} label={t('players.addWhitelist')} onAdd={(name) => run('whitelist-add', name)} />}
            <PlayerTable
              players={d.whitelist}
              empty={t('players.whitelistEmpty')}
              action={
                d.can.whitelist
                  ? {
                      label: t('players.remove'),
                      disabled: !running || a.busy,
                      run: (n) => run('whitelist-remove', n),
                    }
                  : undefined
              }
            />
          </div>
        </Card>
      )}

      {view === 'operators' && (
        <Card title={t('players.operators')}>
          <div className="space-y-4">
            {d.can.op && (
              <>
                <p className="text-xs text-amber-300/90">{t('players.opWarning')}</p>
                <AddForm disabled={!running || a.busy} label={t('players.op')} onAdd={(name) => run('op', name)} />
              </>
            )}
            <PlayerTable
              players={d.operators}
              empty={t('players.operatorsEmpty')}
              extra={{
                head: t('players.level'),
                cell: (p) => (p as Operator).level,
              }}
              action={
                d.can.op
                  ? {
                      label: t('players.deop'),
                      disabled: !running || a.busy,
                      run: (n) => run('deop', n),
                    }
                  : undefined
              }
            />
          </div>
        </Card>
      )}

      {view === 'banned' && (
        <Card title={t('players.banned')}>
          <div className="space-y-4">
            {d.can.ban && <AddForm disabled={!running || a.busy} label={t('players.ban')} onAdd={(name) => setAsking({ action: 'ban', player: name })} />}
            <PlayerTable
              players={d.banned}
              empty={t('players.bannedEmpty')}
              extra={{
                head: t('players.reason'),
                cell: (p) => <span className="text-zinc-400">{(p as Ban).reason || '—'}</span>,
              }}
              action={
                d.can.ban
                  ? {
                      label: t('players.pardon'),
                      disabled: !running || a.busy,
                      run: (n) => run('pardon', n),
                    }
                  : undefined
              }
            />
          </div>
        </Card>
      )}

      {asking && (
        <ReasonModal
          action={asking.action}
          player={asking.player}
          error={a.error}
          onClose={() => setAsking(undefined)}
          onConfirm={async (reason) => {
            if (await run(asking.action, asking.player, reason)) setAsking(undefined)
          }}
        />
      )}
    </div>
  )
}

function Note({ children }: { children: string }) {
  return <div className="rounded-2xl border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm text-amber-200">{children}</div>
}

/** A player's name with a letter tile, so the list scans quickly. */
function Name({ name }: { name: string }) {
  const letter = name.replace(/^[.*]/, '').charAt(0).toUpperCase()
  return (
    <div className="flex items-center gap-3">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-ember-500/15 text-sm font-semibold text-ember-400" aria-hidden>
        {letter}
      </span>
      <span className="font-medium text-zinc-100">{name}</span>
    </div>
  )
}

function AddForm({ label, disabled, onAdd }: { label: string; disabled: boolean; onAdd: (name: string) => Promise<unknown> | void }) {
  const { t } = useTranslation('server')
  const [name, setName] = useState('')
  const valid = NAME.test(name.trim())
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (!valid || disabled) return
    await onAdd(name.trim())
    setName('')
  }
  return (
    <form onSubmit={submit} className="flex gap-2 max-sm:flex-col">
      <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('players.namePlaceholder')} aria-label={t('players.player')} maxLength={25} />
      <Button type="submit" variant="primary" disabled={disabled || !valid} className="shrink-0">
        {label}
      </Button>
    </form>
  )
}

function PlayerTable({
  players,
  empty,
  extra,
  action,
}: {
  players: Player[]
  empty: string
  extra?: { head: string; cell: (p: Player) => ReactNode }
  action?: { label: string; disabled: boolean; run: (name: string) => unknown }
}) {
  const { t } = useTranslation('server')
  if (players.length === 0) return <p className="py-6 text-center text-sm text-zinc-500">{empty}</p>
  return (
    <div className="pt-5">
      <Table head={[t('players.player'), ...(extra ? [extra.head] : []), '']}>
        {players.map((p) => (
          <tr key={p.uuid || p.name}>
            <Td>
              <Name name={p.name} />
            </Td>
            {extra && <Td>{extra.cell(p)}</Td>}
            <Td className="text-end whitespace-nowrap">
              {action && (
                <Button size="sm" variant="ghost" disabled={action.disabled} onClick={() => action.run(p.name)}>
                  {action.label}
                </Button>
              )}
            </Td>
          </tr>
        ))}
      </Table>
    </div>
  )
}

function ReasonModal({
  action,
  player,
  error,
  onClose,
  onConfirm,
}: {
  action: 'kick' | 'ban'
  player: string
  error?: string
  onClose: () => void
  onConfirm: (reason: string) => Promise<void>
}) {
  const { t } = useTranslation('server')
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <Modal open title={action === 'kick' ? t('players.kickTitle', { player }) : t('players.banTitle', { player })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          await onConfirm(reason)
          setBusy(false)
        }}
      >
        <p className="text-sm text-zinc-300">{action === 'kick' ? t('players.kickBody') : t('players.banBody')}</p>
        <Field label={t('players.reason')} hint={t('players.reasonHint')}>
          <Input autoFocus value={reason} maxLength={200} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <ErrorText>{error}</ErrorText>
        <div className="flex justify-end gap-2 max-sm:[&>*]:flex-1">
          <Button variant="ghost" onClick={onClose}>
            {t('ui.cancel', { ns: 'common' })}
          </Button>
          <Button type="submit" variant="danger" busy={busy}>
            {action === 'kick' ? t('players.kick') : t('players.ban')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
