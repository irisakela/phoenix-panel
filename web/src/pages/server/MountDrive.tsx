// "Mount as drive": the server's WebDAV address, the user's drive passwords
// and the steps to open it as a drive on Windows, macOS and Linux.
import { useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Button, ConfirmButton, Copyable, ErrorText, Field, Input, Loading, Modal } from '../../components/ui'
import { api, useAction, useQuery, type Item } from '../../lib/api'
import { relative } from '../../lib/format'
import { useMaskIps } from '../../lib/privacy'
import { useServer } from './context'

interface DrivePassword {
  id: number
  name: string
  created_at: string | null
  last_used_at: string | null
  last_used_ip: string | null
  password?: string
}

interface DriveInfo {
  address: string
  username: string
  https: boolean
  passwords: DrivePassword[]
  max_passwords: number
}

type OS = 'windows' | 'mac' | 'linux'

function detectOS(): OS {
  const p = `${navigator.platform} ${navigator.userAgent}`
  if (/Mac|iPhone|iPad/i.test(p)) return 'mac'
  if (/Linux|X11|CrOS/i.test(p) && !/Android/i.test(p)) return 'linux'
  return 'windows'
}

export function MountDriveButton() {
  const { t } = useTranslation('drive')
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button size="sm" variant="ghost" onClick={() => setOpen(true)} className="max-sm:w-full">
        <svg viewBox="0 0 24 24" className="size-4" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
          <path d="M3 13h18v5a2 2 0 01-2 2H5a2 2 0 01-2-2v-5zM3 13l2.5-7.5A2 2 0 017.4 4h9.2a2 2 0 011.9 1.5L21 13M17 17h.01" />
        </svg>
        {t('button')}
      </Button>
      <Modal open={open} title={t('title')} onClose={() => setOpen(false)} wide>
        {open && <MountDrive />}
      </Modal>
    </>
  )
}

function MountDrive() {
  const { t } = useTranslation('drive')
  const { base } = useServer()
  const q = useQuery<Item<DriveInfo>>(`${base}/drive`)
  const [os, setOS] = useState<OS>(detectOS)
  const [created, setCreated] = useState<DrivePassword>()
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const d = q.data.attributes
  const url = new URL(d.address)
  const linux = `${d.https ? 'davs' : 'dav'}://${url.host}${url.pathname}`
  const kde = `${d.https ? 'webdavs' : 'webdav'}://${url.host}${url.pathname}`

  return (
    <div className="space-y-6 text-sm">
      <p className="text-zinc-400">{t('intro')}</p>

      <dl className="grid gap-3 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-4 sm:grid-cols-[auto_1fr] sm:gap-x-6">
        <dt className="text-zinc-500">{t('address')}</dt>
        <dd className="min-w-0 break-all [&>button]:text-start">
          <Copyable value={d.address} />
        </dd>
        <dt className="text-zinc-500">{t('username')}</dt>
        <dd className="min-w-0 break-all [&>button]:text-start">
          <Copyable value={d.username} />
        </dd>
        <dt className="text-zinc-500">{t('password')}</dt>
        <dd className="text-zinc-300">{t('passwordHint')}</dd>
      </dl>

      <Passwords info={d} created={created} onCreated={setCreated} reload={q.reload} />

      <section className="space-y-3">
        <div className="flex flex-wrap gap-1 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-1 sm:inline-flex" role="tablist">
          {(['windows', 'mac', 'linux'] as const).map((o) => (
            <button
              key={o}
              type="button"
              role="tab"
              aria-selected={os === o}
              onClick={() => setOS(o)}
              className={`rounded-lg px-3 py-1.5 transition-colors max-sm:flex-1 ${os === o ? 'bg-tint/[0.08] text-fg' : 'text-zinc-400 hover:text-zinc-200'}`}
            >
              {t(`os.${o}`)}
            </button>
          ))}
        </div>
        {os === 'windows' && (
          <Steps
            items={[
              <Trans key="1" t={t} i18nKey="windows.step1" components={{ b: <b className="text-zinc-100" /> }} />,
              <Trans key="2" t={t} i18nKey="windows.step2" components={{ b: <b className="text-zinc-100" /> }} />,
              <Trans key="3" t={t} i18nKey="windows.step3" components={{ b: <b className="text-zinc-100" /> }} />,
              t('windows.step4'),
            ]}
            notes={[!d.https && t('windows.http'), t('windows.sizeLimit')]}
          />
        )}
        {os === 'mac' && (
          <Steps
            items={[
              <Trans key="1" t={t} i18nKey="mac.step1" components={{ b: <b className="text-zinc-100" /> }} />,
              t('mac.step2'),
              <Trans key="3" t={t} i18nKey="mac.step3" components={{ b: <b className="text-zinc-100" /> }} />,
              t('mac.step4'),
            ]}
          />
        )}
        {os === 'linux' && (
          <div className="space-y-4">
            <Steps
              items={[
                <Trans key="1" t={t} i18nKey="linux.gnome" components={{ b: <b className="text-zinc-100" /> }} />,
                <span key="2">
                  {t('linux.gnomeAddress')} <Code value={linux} />
                </span>,
                <span key="3">
                  {t('linux.kde')} <Code value={kde} />
                </span>,
              ]}
            />
            <div className="space-y-2">
              <p className="text-zinc-400">{t('linux.terminal')}</p>
              <pre className="overflow-x-auto rounded-xl border border-tint/[0.06] bg-ink-950 p-3 font-mono text-xs text-zinc-200">
                {`sudo apt install davfs2\nsudo mkdir -p /mnt/server\nsudo mount -t davfs ${d.address} /mnt/server`}
              </pre>
            </div>
          </div>
        )}
      </section>
      <p className="text-xs text-zinc-500">{t('footer')}</p>
    </div>
  )
}

function Code({ value }: { value: string }) {
  return (
    <span className="inline-block rounded bg-ink-950 px-1.5 py-0.5 break-all [&>button]:text-start">
      <Copyable value={value} />
    </span>
  )
}

function Steps({ items, notes = [] }: { items: ReactNode[]; notes?: (string | false)[] }) {
  return (
    <div className="space-y-3">
      <ol className="list-decimal space-y-2 ps-5 text-zinc-300 marker:text-zinc-500">
        {items.map((item, i) => (
          <li key={i}>{item}</li>
        ))}
      </ol>
      {notes.filter(Boolean).map((n) => (
        <p key={n as string} className="rounded-xl border border-amber-500/20 bg-amber-500/[0.06] px-3 py-2 text-xs text-amber-200/90">
          {n}
        </p>
      ))}
    </div>
  )
}

function Passwords({
  info,
  created,
  onCreated,
  reload,
}: {
  info: DriveInfo
  created?: DrivePassword
  onCreated: (p: DrivePassword | undefined) => void
  reload: () => Promise<void>
}) {
  const { t } = useTranslation('drive')
  const { base } = useServer()
  const mask = useMaskIps()
  const [name, setName] = useState('')
  const a = useAction()
  const full = info.passwords.length >= info.max_passwords

  const create = () =>
    a.run(async () => {
      const r = await api.post<Item<DrivePassword>>(`${base}/drive/passwords`, { name: name.trim() || t('defaultName') })
      onCreated(r.attributes)
      setName('')
      await reload()
    })

  return (
    <section className="space-y-3">
      <h3 className="font-medium text-fg">{t('passwords')}</h3>
      {created?.password && (
        <div className="space-y-2 rounded-xl border border-emerald-500/25 bg-emerald-500/[0.06] p-4">
          <p className="text-emerald-200">{t('created', { name: created.name })}</p>
          <div className="rounded-lg bg-ink-950 px-3 py-2 break-all [&>button]:text-start [&>button]:text-sm">
            <Copyable value={created.password} />
          </div>
          <p className="text-xs text-zinc-400">{t('createdHint')}</p>
        </div>
      )}
      {info.passwords.length > 0 && (
        <ul className="divide-y divide-tint/[0.04] rounded-xl border border-tint/[0.06]">
          {info.passwords.map((p) => (
            <li key={p.id} className="flex items-center gap-3 px-4 py-2.5">
              <div className="min-w-0 flex-1">
                <p className="truncate text-zinc-100">{p.name}</p>
                <p className="truncate text-xs text-zinc-500">
                  {t('createdAt', { when: relative(p.created_at) })} ·{' '}
                  {p.last_used_at ? t('lastUsed', { when: relative(p.last_used_at), ip: mask(p.last_used_ip ?? '') }) : t('neverUsed')}
                </p>
              </div>
              <ConfirmButton
                label={t('revoke')}
                title={t('revokeTitle')}
                body={t('revokeBody', { name: p.name })}
                confirm={t('revoke')}
                onConfirm={async () => {
                  await api.del(`${base}/drive/passwords/${p.id}`)
                  if (created?.id === p.id) onCreated(undefined)
                  await reload()
                }}
              />
            </li>
          ))}
        </ul>
      )}
      <form
        className="flex items-end gap-2 max-sm:flex-col max-sm:items-stretch"
        onSubmit={(e) => {
          e.preventDefault()
          void create()
        }}
      >
        <div className="flex-1">
          <Field label={t('newName')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('defaultName')} maxLength={100} disabled={full} />
          </Field>
        </div>
        <Button type="submit" variant="primary" busy={a.busy} disabled={full}>
          {t('create')}
        </Button>
      </form>
      {full && <p className="text-xs text-zinc-500">{t('full', { count: info.max_passwords })}</p>}
      <ErrorText>{a.error}</ErrorText>
    </section>
  )
}
