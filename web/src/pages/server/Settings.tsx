import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, ConfirmButton, Copyable, ErrorText, Field, Input, SuccessText, Textarea } from '../../components/ui'
import { api, useAction } from '../../lib/api'
import { useUser } from '../../lib/user'
import { HIDDEN, Sensitive } from '../../lib/privacy'
import { useServer } from './context'

export function Settings() {
  const { t } = useTranslation('server')
  const { base, server, can, reload } = useServer()
  const { user } = useUser()
  const [name, setName] = useState(server.name)
  const [description, setDescription] = useState(server.description)
  const a = useAction()
  const [done, setDone] = useState(false)
  const sftpUser = `${user?.username ?? ''}.${server.identifier}`

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      {can('file.sftp') && (
        <Card title={t('settings.sftp')}>
          <dl className="space-y-3 text-sm">
            <div>
              <dt className="text-xs text-zinc-500">{t('settings.sftpAddress')}</dt>
              <dd>
                <Sensitive value={`sftp://${server.sftp_details.ip}:${server.sftp_details.port}`} kind="host" copy />
              </dd>
            </div>
            <div>
              <dt className="text-xs text-zinc-500">{t('settings.sftpUser')}</dt>
              <dd>
                <Copyable value={sftpUser} />
              </dd>
            </div>
          </dl>
          <div className="mt-4 flex flex-wrap items-center justify-between gap-3">
            <p className="min-w-0 flex-1 text-xs text-zinc-500">{t('settings.sftpHint')}</p>
            {!server.sftp_details.ip.includes(HIDDEN) && (
            <a
              href={`sftp://${encodeURIComponent(sftpUser)}@${server.sftp_details.ip}:${server.sftp_details.port}`}
              className="inline-flex items-center justify-center rounded-xl border border-tint/10 bg-tint/[0.04] px-4 py-2 text-sm font-medium text-zinc-200 transition hover:bg-tint/[0.08] max-md:min-h-11 max-sm:w-full"
            >
              {t('settings.launchSftp')}
            </a>
            )}
          </div>
        </Card>
      )}
      <Card title={t('settings.debug')}>
        <dl className="space-y-3 text-sm">
          <div>
            <dt className="text-xs text-zinc-500">{t('settings.node')}</dt>
            <dd className="text-zinc-200">{server.node}</dd>
          </div>
          <div>
            <dt className="text-xs text-zinc-500">{t('settings.uuid')}</dt>
            <dd>
              <Copyable value={server.uuid} />
            </dd>
          </div>
        </dl>
      </Card>
      {can('settings.rename') && (
        <Card title={t('settings.rename')}>
          <form
            className="space-y-4"
            onSubmit={async (e) => {
              e.preventDefault()
              setDone(false)
              if (await a.run(() => api.post(`${base}/settings/rename`, { name, description }))) {
                setDone(true)
                await reload()
              }
            }}
          >
            <Field label={t('settings.name')}>
              <Input value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field label={t('settings.description')}>
              <Textarea rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
            </Field>
            <ErrorText>{a.error}</ErrorText>
            <SuccessText>{done && t('settings.saved')}</SuccessText>
            <div className="flex justify-end">
              <Button type="submit" variant="primary" busy={a.busy}>
                {t('ui.save', { ns: 'common' })}
              </Button>
            </div>
          </form>
        </Card>
      )}
      {can('settings.reinstall') && (
        <Card title={t('settings.reinstall')}>
          <p className="mb-4 text-sm text-zinc-400">{t('settings.reinstallBody')}</p>
          <ConfirmButton
            size="md"
            label={t('settings.reinstall')}
            title={t('settings.reinstallTitle')}
            body={t('settings.reinstallConfirm')}
            onConfirm={async () => (await api.post(`${base}/settings/reinstall`), await reload())}
          />
        </Card>
      )}
    </div>
  )
}
