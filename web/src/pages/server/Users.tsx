import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Table, Td } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import { useUser } from '../../lib/user'
import { Sensitive } from '../../lib/privacy'
import { useServer } from './context'

interface Subuser {
  uuid: string
  username: string
  email: string
  image: string
  '2fa_enabled': boolean
  permissions: string[]
}

interface PermissionGroups {
  attributes: { permissions: Record<string, { description: string; keys: Record<string, string> }> }
}

export function Users() {
  const { t } = useTranslation('server')
  const { base, can, permissions: mine } = useServer()
  const { user } = useUser()
  const q = useQuery<List<Subuser>>(`${base}/users`)
  const [editing, setEditing] = useState<Subuser | 'new'>()
  const list = q.data?.data.map((d) => d.attributes) ?? []

  return (
    <Card
      title={t('users.title')}
      actions={
        can('user.create') && (
          <Button size="sm" variant="primary" onClick={() => setEditing('new')}>
            {t('users.add')}
          </Button>
        )
      }
    >
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('users.empty')} body={t('users.emptyBody')} />
      ) : (
        <Table head={[t('users.user'), t('users.permissions'), '']}>
          {list.map((s) => (
            <tr key={s.uuid}>
              <Td>
                <div className="flex items-center gap-3">
                  <img src={s.image} alt="" className="size-8 rounded-full" />
                  <div>
                    <p className="text-zinc-100">
                      {s.username} {s['2fa_enabled'] && <Badge tone="green">2FA</Badge>}
                    </p>
                    <p className="text-xs text-zinc-500">
                      <Sensitive value={s.email} kind="email" />
                    </p>
                  </div>
                </div>
              </Td>
              <Td className="text-zinc-400">{t('users.permissionCount', { count: s.permissions.filter((p) => p !== 'websocket.connect').length })}</Td>
              <Td className="text-end whitespace-nowrap">
                {s.email !== user?.email && (
                  <div className="flex justify-end gap-1">
                    {can('user.update') && (
                      <Button size="sm" variant="ghost" onClick={() => setEditing(s)}>
                        {t('ui.edit', { ns: 'common' })}
                      </Button>
                    )}
                    {can('user.delete') && (
                      <ConfirmButton
                        label={t('ui.delete', { ns: 'common' })}
                        title={t('users.deleteTitle')}
                        body={t('users.deleteBody', { email: s.email })}
                        onConfirm={async () => (await api.del(`${base}/users/${s.uuid}`), await q.reload())}
                      />
                    )}
                  </div>
                )}
              </Td>
            </tr>
          ))}
        </Table>
      )}
      {editing && (
        <SubuserModal
          base={base}
          subuser={editing === 'new' ? undefined : editing}
          mine={mine}
          onClose={() => setEditing(undefined)}
          onSaved={q.reload}
        />
      )}
    </Card>
  )
}

function SubuserModal({ base, subuser, mine, onClose, onSaved }: { base: string; subuser?: Subuser; mine: string[]; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('server')
  const groups = useQuery<PermissionGroups>('/api/client/permissions')
  const [email, setEmail] = useState('')
  const [perms, setPerms] = useState<string[]>(subuser?.permissions ?? [])
  const a = useAction()
  const allowed = (p: string) => mine.includes('*') || mine.includes(p)
  const toggle = (p: string, on: boolean) => setPerms((x) => (on ? [...new Set([...x, p])] : x.filter((y) => y !== p)))

  return (
    <Modal open title={subuser ? t('users.editTitle', { email: subuser.email }) : t('users.add')} onClose={onClose} wide>
      <form
        className="space-y-5"
        onSubmit={async (e) => {
          e.preventDefault()
          const ok = await a.run(() =>
            subuser ? api.post(`${base}/users/${subuser.uuid}`, { permissions: perms }) : api.post(`${base}/users`, { email, permissions: perms }),
          )
          if (ok) {
            await onSaved()
            onClose()
          }
        }}
      >
        {!subuser && (
          <Field label={t('users.email')} hint={t('users.emailHint')}>
            <Input type="email" autoFocus value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
        )}
        {!groups.data ? (
          <Loading />
        ) : (
          <div className="grid max-h-[50vh] gap-4 overflow-y-auto pe-1 sm:grid-cols-2">
            {Object.entries(groups.data.attributes.permissions)
              .filter(([g]) => g !== 'websocket')
              .map(([group, info]) => (
                <div key={group} className="rounded-xl border border-tint/[0.06] p-3">
                  <p className="text-sm font-medium text-zinc-100 capitalize">{group}</p>
                  <p className="mb-2 text-xs text-zinc-500">{info.description}</p>
                  {Object.entries(info.keys).map(([key, desc]) => {
                    const p = `${group}.${key}`
                    return (
                      <label key={p} className={`flex items-start gap-2 py-1 text-sm ${allowed(p) ? '' : 'opacity-40'}`} title={desc}>
                        <input
                          type="checkbox"
                          className="mt-1 accent-ember-500"
                          disabled={!allowed(p)}
                          checked={perms.includes(p)}
                          onChange={(e) => toggle(p, e.target.checked)}
                        />
                        <span>
                          <span className="text-zinc-200">{key}</span>
                          <span className="block text-xs text-zinc-500">{desc}</span>
                        </span>
                      </label>
                    )
                  })}
                </div>
              ))}
          </div>
        )}
        <ErrorText>{a.error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={a.busy}>
            {subuser ? t('ui.save', { ns: 'common' }) : t('users.invite')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
