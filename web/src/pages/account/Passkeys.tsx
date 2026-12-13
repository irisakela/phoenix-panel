import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, ConfirmButton, ErrorText, Field, Input, Loading, SuccessText } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { relative } from '../../lib/format'
import { addPasskey, isCancelled, passkeysSupported } from '../../lib/passkey'

interface Passkey {
  id: number
  name: string
  created_at: string | null
  last_used_at: string | null
}

/** Lists the account's passkeys and adds new ones. */
export function Passkeys() {
  const { t } = useTranslation('account')
  const q = useQuery<{ data: Passkey[] }>('/api/phoenix/account/passkeys')
  const add = useAction()
  const [name, setName] = useState('')
  const [added, setAdded] = useState(false)
  const supported = passkeysSupported()

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setAdded(false)
    const ok = await add.run(async () => {
      try {
        await addPasskey(name.trim() || t('passkeys.defaultName'))
      } catch (err) {
        if (isCancelled(err)) throw new Error(t('passkeys.cancelled'))
        throw err
      }
    })
    if (ok) {
      setName('')
      setAdded(true)
      await q.reload()
    }
  }

  const keys = q.data?.data ?? []
  return (
    <Card title={t('passkeys.title')}>
      <p className="mb-4 text-sm text-zinc-400">{t('passkeys.hint')}</p>
      {!q.data ? (
        <Loading />
      ) : (
        keys.length > 0 && (
          <ul className="mb-4 divide-y divide-tint/[0.06]">
            {keys.map((k) => (
              <li key={k.id} className="flex items-center justify-between gap-3 py-3">
                <div className="min-w-0">
                  <p className="truncate text-sm text-zinc-100">{k.name}</p>
                  <p className="text-xs text-zinc-500">
                    {t('passkeys.added', { when: k.created_at ? relative(k.created_at) : '–' })}
                    {' · '}
                    {k.last_used_at ? t('passkeys.lastUsed', { when: relative(k.last_used_at) }) : t('passkeys.neverUsed')}
                  </p>
                </div>
                <ConfirmButton
                  label={t('passkeys.remove')}
                  title={t('passkeys.removeTitle', { name: k.name })}
                  body={t('passkeys.removeBody')}
                  confirm={t('passkeys.remove')}
                  onConfirm={async () => {
                    await api.del(`/api/phoenix/account/passkeys/${k.id}`)
                    await q.reload()
                  }}
                />
              </li>
            ))}
          </ul>
        )
      )}
      {supported ? (
        <form onSubmit={submit} className="flex flex-col gap-3 sm:flex-row sm:items-end">
          <div className="flex-1">
            <Field label={t('passkeys.name')}>
              <Input value={name} maxLength={191} placeholder={t('passkeys.namePlaceholder')} onChange={(e) => setName(e.target.value)} />
            </Field>
          </div>
          <Button type="submit" variant="primary" busy={add.busy}>
            {t('passkeys.add')}
          </Button>
        </form>
      ) : (
        <p className="text-sm text-zinc-500">{t('passkeys.unsupported')}</p>
      )}
      <div className="mt-3">
        <ErrorText>{add.error}</ErrorText>
        {added && <SuccessText>{t('passkeys.addedDone')}</SuccessText>}
      </div>
    </Card>
  )
}
