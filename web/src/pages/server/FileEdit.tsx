// The file editor page, laid out like Pterodactyl's: the path above, a full
// height code editor, and the language picker with the save button below.
// Existing files are edited live together with everyone else who has them
// open (lib/collab); if the panel's websocket cannot be reached the editor
// works alone, as before.
import { useEffect, useState, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation, useNavigate } from 'react-router'
import { CodeEditor } from '../../components/code/CodeEditor'
import { languageFor, languages } from '../../components/code/languages'
import { Button, ErrorText, Field, Input, Loading, Modal, Select } from '../../components/ui'
import { qs, useAction } from '../../lib/api'
import { CollabSession, type CollabPeer } from '../../lib/collab'
import { requestRaw } from '../../lib/http'
import { useServer } from './context'
import { basename, Breadcrumbs, dirname, join } from './fileShared'

export function FileEdit({ isNew = false }: { isNew?: boolean }) {
  const { t } = useTranslation('server')
  const { base, can, server } = useServer()
  const location = useLocation()
  const navigate = useNavigate()
  const filesBase = `/server/${server.identifier}/files`
  // Like Pterodactyl, the path follows a "#": edit#/plugins/config.yml, new#/plugins.
  const target = decodeURIComponent(location.hash.replace(/^#/, '')) || '/'
  const path = isNew ? '' : target
  const dir = isNew ? target : dirname(target)

  const [content, setContent] = useState<string>()
  const [loadError, setLoadError] = useState<string>()
  const [loadedFor, setLoadedFor] = useState<string>()
  const [value, setValue] = useState('')
  const [lang, setLang] = useState(() => languageFor(path).id)
  const [dirty, setDirty] = useState(false)
  const [saved, setSaved] = useState(false)
  const [naming, setNaming] = useState(false)
  const [savedBy, setSavedBy] = useState<string>()
  // undefined while connecting, null when editing alone.
  const [session, setSession] = useState<CollabSession | null>()
  const a = useAction()
  const canWrite = (isNew ? can('file.create') : can('file.update')) && !(session && session.readOnly)

  const key = `${isNew}:${target}`
  if (loadedFor !== key) {
    setLoadedFor(key)
    setContent(isNew ? '' : undefined)
    setValue('')
    setLoadError(undefined)
    setDirty(false)
    setSaved(false)
    setSavedBy(undefined)
    setSession(isNew ? null : undefined)
    setLang(languageFor(path).id)
  }

  useEffect(() => {
    if (isNew) return
    let live = true
    requestRaw('GET', `${base}/files/contents${qs({ file: path })}`).then(
      (c) => live && (setContent(c), setValue(c)),
      (e: Error) => live && setLoadError(e.message),
    )
    return () => {
      live = false
    }
  }, [base, path, isNew])

  // Join the file's live session once it has loaded.
  const loaded = content !== undefined
  useEffect(() => {
    if (isNew || !loaded) return
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const s = new CollabSession(`${proto}//${window.location.host}${base}/files/collab${qs({ file: path })}`)
    let live = true
    s.start().then(
      () => live && setSession(s),
      () => live && setSession(null),
    )
    const off = s.on((e) => {
      if (e.type === 'saved') {
        setSavedBy(e.by)
        setSaved(true)
      }
      if (e.type === 'dirty' && s.dirty) {
        setSaved(false)
        setSavedBy(undefined)
      }
    })
    return () => {
      live = false
      off()
      s.close()
    }
  }, [base, path, isNew, loaded])
  const live = useCollab(session ?? undefined)
  const unsaved = session ? live.dirty : dirty

  // Warn before leaving the page with unsaved changes, unless someone else
  // still has them open.
  const warn = unsaved && !(session && live.peers.length > 0)
  useEffect(() => {
    if (!warn) return
    const onUnload = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', onUnload)
    return () => window.removeEventListener('beforeunload', onUnload)
  }, [warn])

  const write = (file: string) =>
    a.run(async () => {
      const text = session ? session.text.toString() : value
      await requestRaw('POST', `${base}/files/write${qs({ file })}`, text)
      session?.markSaved(text)
      setDirty(false)
      setSaved(true)
      setSavedBy(undefined)
    })
  const save = () => {
    if (!canWrite || a.busy) return
    if (isNew) setNaming(true)
    else void write(path)
  }
  const create = async (name: string) => {
    const file = join(dir, name)
    if (await write(file)) {
      setNaming(false)
      navigate(`${filesBase}/edit#${encodeURI(file)}`, { replace: true })
    }
  }

  return (
    <div className="flex flex-col gap-3 md:gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Breadcrumbs dir={dir} file={isNew ? undefined : basename(path)} filesBase={filesBase} />
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          {session && <Presence session={session} peers={live.peers} status={live.status} />}
          {session === null && !isNew && (
            <span className="text-xs text-zinc-500" title={t('files.editor.liveOffHint')}>
              {t('files.editor.liveOff')}
            </span>
          )}
          <span className="text-xs text-zinc-500" aria-live="polite">
            {unsaved ? t('files.editor.unsaved') : saved ? (savedBy ? t('files.editor.savedBy', { name: savedBy }) : t('files.editor.saved')) : ''}
          </span>
        </div>
      </div>
      {loadError ? (
        <ErrorText>{loadError}</ErrorText>
      ) : content === undefined || session === undefined ? (
        <Loading />
      ) : (
        <div className="h-[calc(100dvh-19rem-env(safe-area-inset-bottom))] theme-scope dark min-h-80 overflow-hidden rounded-xl border border-tint/[0.06] bg-ink-950 text-zinc-200 md:h-[calc(100dvh-17rem)]">
          <CodeEditor
            key={`${key}:${session ? session.generation : 'solo'}:${live.generation}`}
            className="h-full"
            initial={content}
            collab={session ?? undefined}
            language={lang}
            readOnly={!canWrite}
            label={isNew ? t('files.newFile') : basename(path)}
            onChange={(v) => (setValue(v), setDirty(true), setSaved(false), setSavedBy(undefined))}
            onSave={save}
          />
        </div>
      )}
      <ErrorText>{naming ? undefined : a.error}</ErrorText>
      <div className="flex items-center justify-end gap-2 max-md:sticky max-md:bottom-[calc(4.5rem+env(safe-area-inset-bottom))] max-md:z-10 max-md:rounded-xl max-md:bg-ink-900/90 max-md:p-2 max-md:backdrop-blur-xl">
        <label className="flex min-w-0 items-center gap-2 max-md:flex-1 md:w-52">
          <span className="sr-only">{t('files.editor.language')}</span>
          <Select value={lang} onChange={(e) => setLang(e.target.value)}>
            {languages.map((l) => (
              <option key={l.id} value={l.id}>
                {l.name}
              </option>
            ))}
          </Select>
        </label>
        {canWrite && (
          <Button variant="primary" busy={a.busy && !naming} disabled={content === undefined || session === undefined} onClick={save} className="shrink-0">
            {isNew ? t('files.editor.create') : t('files.editor.save')}
          </Button>
        )}
      </div>
      <NewFileModal open={naming} dir={dir} error={a.error} busy={a.busy} onClose={() => setNaming(false)} onSubmit={(name) => void create(name)} />
    </div>
  )
}

// useCollab follows a session's status, people and unsaved state.
function useCollab(session?: CollabSession) {
  const snap = useSyncExternalStore(
    (cb) => (session ? session.on(cb) : () => {}),
    () => (session ? `${session.status}|${session.dirty}|${session.generation}|${session.peers.map((p) => p.clientId).join(',')}` : ''),
  )
  void snap
  return {
    status: session?.status ?? 'connecting',
    dirty: session?.dirty ?? false,
    generation: session?.generation ?? 0,
    peers: session?.peers ?? [],
  }
}

// Presence shows who else has the file open, in their cursor colours.
function Presence({ session, peers, status }: { session: CollabSession; peers: CollabPeer[]; status: string }) {
  const { t } = useTranslation('server')
  if (status !== 'live') {
    return <span className="text-xs text-amber-400">{t('files.editor.reconnecting')}</span>
  }
  return (
    <div className="flex min-w-0 items-center gap-2 text-xs text-zinc-400" title={t('files.editor.liveHint')}>
      <span className="inline-flex items-center gap-1.5 font-medium text-emerald-400">
        <span className="size-1.5 rounded-full bg-emerald-400" aria-hidden />
        {t('files.editor.live')}
      </span>
      {peers.length > 0 && (
        <>
          <span className="sr-only">{t('files.editor.editingWith')}</span>
          <ul className="flex min-w-0 flex-wrap items-center gap-1.5">
            {session.user && (
              <li className="inline-flex items-center gap-1 rounded-full bg-white/[0.04] py-0.5 pr-2 pl-1">
                <Avatar name={session.user.name} color={session.user.color} />
                {t('files.editor.you')}
              </li>
            )}
            {peers.map((p) => (
              <li key={p.clientId} className="inline-flex max-w-40 items-center gap-1 rounded-full bg-white/[0.04] py-0.5 pr-2 pl-1">
                <Avatar name={p.name} color={p.color} />
                <span className="truncate">{p.name}</span>
                {p.readOnly && <span className="text-zinc-500">({t('files.editor.viewing')})</span>}
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  )
}

function Avatar({ name, color }: { name: string; color: string }) {
  return (
    <span className="grid size-4 shrink-0 place-items-center rounded-full text-[9px] font-bold text-zinc-950 uppercase" style={{ backgroundColor: color }} aria-hidden>
      {name.slice(0, 1)}
    </span>
  )
}

function NewFileModal({ open, dir, error, busy, onClose, onSubmit }: { open: boolean; dir: string; error?: string; busy: boolean; onClose: () => void; onSubmit: (name: string) => void }) {
  const { t } = useTranslation('server')
  const [name, setName] = useState('')
  return (
    <Modal open={open} title={t('files.editor.createTitle')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (name.trim()) onSubmit(name.trim())
        }}
      >
        <Field label={t('files.editor.fileName')} hint={<span className="font-mono">{join(dir, name || '…')}</span>}>
          <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} placeholder="config.yml" autoCapitalize="off" autoCorrect="off" spellCheck={false} />
        </Field>
        <ErrorText>{error}</ErrorText>
        <div className="flex justify-end">
          <Button type="submit" variant="primary" busy={busy} disabled={!name.trim()}>
            {t('files.editor.create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

export function FileNew() {
  return <FileEdit isNew />
}

