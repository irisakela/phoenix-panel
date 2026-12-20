import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { nativeName, supportedLanguages } from '../../i18n'
import { useSearchParams } from 'react-router'
import { Badge, Button, Card, ConfirmButton, Empty, ErrorText, Field, Input, Loading, Modal, Pager, Select, Table, Td, Toggle } from '../../components/ui'
import { api, qs, useAction, useQuery, type List } from '../../lib/api'
import { dateTime } from '../../lib/format'
import { Sensitive } from '../../lib/privacy'
import { A, type User } from './common'

export function AdminUsers() {
  const { t } = useTranslation('admin')
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const q = useQuery<List<User>>(`${A}/users${qs({ page, per_page: 25, 'filter[email]': search || undefined })}`)
  const [params, setParams] = useSearchParams()
  // ?new opens the create form, so other admin pages can link straight to it.
  const [editing, setEditing] = useState<User | 'new' | undefined>(params.has('new') ? 'new' : undefined)
  const list = q.data?.data.map((d) => d.attributes) ?? []
  return (
    <Card
      title={t('users.title')}
      actions={
        <>
          <Input type="search" placeholder={t('users.search')} value={search} onChange={(e) => (setSearch(e.target.value), setPage(1))} className="max-w-56 py-1.5" />
          <Button size="sm" variant="primary" onClick={() => setEditing('new')}>
            {t('users.create')}
          </Button>
        </>
      }
    >
      <ErrorText>{q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : list.length === 0 ? (
        <Empty title={t('users.empty')} />
      ) : (
        <Table head={[t('users.user'), t('users.name'), t('users.created'), '']}>
          {list.map((u) => (
            <tr key={u.id}>
              <Td>
                <p className="flex items-center gap-2 text-zinc-100">
                  {u.username}
                  {u.root_admin && <Badge tone="ember">{t('users.admin')}</Badge>}
                  {u['2fa'] && <Badge tone="green">2FA</Badge>}
                </p>
                <p className="text-xs text-zinc-500">
                  <Sensitive value={u.email} kind="email" />
                </p>
              </Td>
              <Td className="text-zinc-300">{`${u.first_name} ${u.last_name}`}</Td>
              <Td className="text-zinc-400">{dateTime(u.created_at)}</Td>
              <Td className="text-end whitespace-nowrap">
                <div className="flex justify-end gap-1">
                  <Button size="sm" variant="ghost" onClick={() => setEditing(u)}>
                    {t('ui.edit', { ns: 'common' })}
                  </Button>
                  <ConfirmButton
                    label={t('ui.delete', { ns: 'common' })}
                    title={t('users.deleteTitle')}
                    body={t('users.deleteBody', { username: u.username })}
                    onConfirm={async () => (await api.del(`${A}/users/${u.id}`), await q.reload())}
                  />
                </div>
              </Td>
            </tr>
          ))}
        </Table>
      )}
      <Pager page={page} pages={q.data?.meta?.pagination?.total_pages ?? 1} onPage={setPage} />
      {editing && (
        <UserModal
          user={editing === 'new' ? undefined : editing}
          onClose={() => (setEditing(undefined), params.has('new') && setParams((p) => (p.delete('new'), p), { replace: true }))}
          onSaved={q.reload}
        />
      )}
    </Card>
  )
}

function UserModal({ user, onClose, onSaved }: { user?: User; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [form, setForm] = useState({
    email: user?.email ?? '',
    username: user?.username ?? '',
    first_name: user?.first_name ?? '',
    last_name: user?.last_name ?? '',
    password: '',
    root_admin: user?.root_admin ?? false,
    language: user?.language ?? 'en',
  })
  const a = useAction()
  const set = (k: 'email' | 'username' | 'first_name' | 'last_name' | 'password') => (e: { target: { value: string } }) => setForm({ ...form, [k]: e.target.value })
  return (
    <Modal open title={user ? t('users.edit', { username: user.username }) : t('users.create')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          const body = { ...form, password: form.password || undefined }
          if (await a.run(() => (user ? api.patch(`${A}/users/${user.id}`, body) : api.post(`${A}/users`, body)))) {
            await onSaved()
            onClose()
          }
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('users.email')}>
            <Input type="email" value={form.email} onChange={set('email')} />
          </Field>
          <Field label={t('users.username')}>
            <Input value={form.username} onChange={set('username')} />
          </Field>
          <Field label={t('users.firstName')}>
            <Input value={form.first_name} onChange={set('first_name')} />
          </Field>
          <Field label={t('users.lastName')}>
            <Input value={form.last_name} onChange={set('last_name')} />
          </Field>
        </div>
        <Field label={t('users.password')} hint={user ? t('users.passwordKeep') : t('users.passwordEmail')}>
          <Input type="password" autoComplete="new-password" value={form.password} onChange={set('password')} />
        </Field>
        <Field label={t('users.language')}>
          <Select value={form.language} onChange={(e) => setForm({ ...form, language: e.target.value })}>
            {supportedLanguages.map((l) => (
              <option key={l} value={l}>
                {nativeName(l)}
              </option>
            ))}
          </Select>
        </Field>
        <Toggle checked={form.root_admin} onChange={(v) => setForm({ ...form, root_admin: v })} label={t('users.rootAdmin')} />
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
