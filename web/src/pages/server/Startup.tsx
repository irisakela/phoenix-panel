import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Card, ErrorText, Field, Input, Loading, Select, SuccessText } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import type { Variable } from '../../lib/types'
import { useMaskIps } from '../../lib/privacy'
import { useServer } from './context'

interface StartupResponse extends List<Variable> {
  meta: { startup_command: string; raw_startup_command: string; docker_images: Record<string, string> }
}

export function Startup() {
  const { t } = useTranslation('server')
  const { base, server, can, reload } = useServer()
  const q = useQuery<StartupResponse>(`${base}/startup`)
  const mask = useMaskIps()
  const a = useAction()
  const [saved, setSaved] = useState<string>()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const images = Object.entries(q.data.meta.docker_images)
  const customImage = !images.some(([, v]) => v === server.docker_image)

  return (
    <div className="space-y-6">
      <Card title={t('startup.command')}>
        <pre className="overflow-x-auto rounded-xl bg-ink-950 p-4 font-mono text-xs text-zinc-300">{mask(q.data.meta.startup_command)}</pre>
      </Card>
      <Card title={t('startup.image')}>
        {customImage || !can('startup.docker-image') || images.length <= 1 ? (
          <p className="font-mono text-sm text-zinc-300">{server.docker_image}</p>
        ) : (
          <Select
            value={server.docker_image}
            onChange={(e) => a.run(async () => (await api.put(`${base}/settings/docker-image`, { docker_image: e.target.value }), await reload()))}
          >
            {images.map(([label, image]) => (
              <option key={image} value={image}>
                {label}
              </option>
            ))}
          </Select>
        )}
      </Card>
      <ErrorText>{a.error}</ErrorText>
      <SuccessText>{saved && t('startup.saved', { name: saved })}</SuccessText>
      <div className="grid gap-4 md:grid-cols-2">
        {q.data.data.map(({ attributes: v }) => (
          <Card key={v.env_variable} title={v.name}>
            <Field label={v.env_variable} hint={v.description}>
              <Input
                defaultValue={v.server_value ?? ''}
                placeholder={v.default_value}
                disabled={!v.is_editable || !can('startup.update')}
                onBlur={(e) =>
                  e.target.value !== (v.server_value ?? '') &&
                  void a.run(async () => {
                    setSaved(undefined)
                    await api.put(`${base}/startup/variable`, { key: v.env_variable, value: e.target.value })
                    setSaved(v.name)
                    await q.reload()
                  })
                }
              />
            </Field>
          </Card>
        ))}
      </div>
    </div>
  )
}
