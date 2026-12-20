import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, ConfirmButton, ErrorText, Input, Loading, Table, Td } from '../../components/ui'
import { api, useAction, useQuery, type List } from '../../lib/api'
import type { Allocation } from '../../lib/types'
import { Sensitive } from '../../lib/privacy'
import { useServer } from './context'

export function Network() {
  const { t } = useTranslation('server')
  const { base, server, can } = useServer()
  const q = useQuery<List<Allocation>>(`${base}/network/allocations`)
  const a = useAction()
  const list = q.data?.data.map((d) => d.attributes) ?? []
  const max = server.feature_limits.allocations
  const limit = max ?? '∞'

  return (
    <Card
      title={t('network.title', { count: list.length, limit })}
      actions={
        can('allocation.create') && (
          <Button size="sm" variant="primary" busy={a.busy} disabled={list.length >= (max ?? Infinity)} onClick={() => a.run(async () => (await api.post(`${base}/network/allocations`), await q.reload()))}>
            {t('network.add')}
          </Button>
        )
      }
    >
      <ErrorText>{a.error ?? q.error?.message}</ErrorText>
      {q.loading && !q.data ? (
        <Loading />
      ) : (
        <Table head={[t('network.address'), t('network.notes'), '']}>
          {list.map((al) => (
            <tr key={al.id}>
              <Td>
                <div className="flex items-center gap-2">
                  <Sensitive value={`${al.ip_alias ?? al.ip}:${al.port}`} copy />
                  {al.is_default && <Badge tone="ember">{t('network.primary')}</Badge>}
                </div>
              </Td>
              <Td>
                <Input
                  defaultValue={al.notes ?? ''}
                  placeholder={t('network.notesPlaceholder')}
                  disabled={!can('allocation.update')}
                  onBlur={(e) =>
                    e.target.value !== (al.notes ?? '') &&
                    void a.run(() => api.post(`${base}/network/allocations/${al.id}`, { notes: e.target.value || null }))
                  }
                />
              </Td>
              <Td className="text-end whitespace-nowrap">
                <div className="flex justify-end gap-1">
                  {!al.is_default && can('allocation.update') && (
                    <Button size="sm" variant="ghost" onClick={() => a.run(async () => (await api.post(`${base}/network/allocations/${al.id}/primary`), await q.reload()))}>
                      {t('network.makePrimary')}
                    </Button>
                  )}
                  {!al.is_default && can('allocation.delete') && (
                    <ConfirmButton
                      label={t('ui.delete', { ns: 'common' })}
                      title={t('network.deleteTitle')}
                      body={t('network.deleteBody')}
                      onConfirm={async () => (await api.del(`${base}/network/allocations/${al.id}`), await q.reload())}
                    />
                  )}
                </div>
              </Td>
            </tr>
          ))}
        </Table>
      )}
    </Card>
  )
}
