// The file manager, laid out like Pterodactyl's: the path with a select-all
// box, create/upload buttons, one row per file with a "⋯" actions menu, and a
// bar of bulk actions at the bottom of the screen while files are selected.
// A filter box and sortable column headers help in big folders, and uploads
// show a progress bar that can be cancelled.
import { useMemo, useRef, useState, type DragEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { Button, Empty, ErrorText, Input, Loading, Select } from '../../components/ui'
import { api, qs, useAction, useQuery, type Item, type List } from '../../lib/api'
import { bytes, relative } from '../../lib/format'
import { useSite } from '../../lib/site'
import { useServer } from './context'
import { Breadcrumbs, join, type FileObject } from './fileShared'
import { MountDriveButton } from './MountDrive'
import { ConfirmModal, Glyph, NameModal, paths, RowMenu } from './fileMenus'
import { loadSort, saveSort, sendFiles, sortFiles, UploadAborted, type Sort, type SortKey, type UploadProgress } from './fileUpload'

const archive = /\.(zip|tar|tar\.gz|tgz|gz|rar|7z|tar\.bz2|tbz2|tar\.xz|txz)$/i

function editable(f: FileObject) {
  return f.is_file && !/^(application\/(jar|java-archive|octet-stream|zip|gzip|x-gzip|x-tar)|inode\/directory|image\/(?!svg)|video\/|audio\/)/.test(f.mimetype)
}

function FileIcon({ f }: { f: FileObject }) {
  if (!f.is_file) return <Glyph d={paths.folder} className="size-5 text-ember-400" />
  if (f.is_symlink) return <Glyph d={paths.link} className="size-5 text-zinc-400" />
  if (archive.test(f.name)) return <Glyph d={paths.archive} className="size-5 text-amber-300/80" />
  return <Glyph d={editable(f) ? paths.text : paths.file} className="size-5 text-zinc-400" />
}

type Dialog = { kind: 'rename' | 'move' | 'chmod' | 'delete'; file: FileObject } | { kind: 'folder' } | { kind: 'moveMany' } | { kind: 'deleteMany' }

export function Files() {
  const { t } = useTranslation('server')
  const { base, can, server } = useServer()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const dir = params.get('dir') || '/'
  const q = useQuery<List<FileObject>>(`${base}/files/list${qs({ directory: dir })}`)
  const [selected, setSelected] = useState<string[]>([])
  const [dialog, setDialog] = useState<Dialog>()
  const [dragging, setDragging] = useState(false)
  const action = useAction()
  const upload = useRef<HTMLInputElement>(null)
  const filesBase = `/server/${server.identifier}/files`
  const site = useSite()
  const canMount = !!site?.features.drive && can('file.sftp')

  const [filter, setFilter] = useState('')
  const [sort, setSortState] = useState<Sort>(loadSort)
  const [progress, setProgress] = useState<UploadProgress>()
  const cancelUpload = useRef<AbortController>(undefined)

  const all = q.data?.data
  const sorted = useMemo(() => sortFiles(all?.map((d) => d.attributes) ?? [], sort), [all, sort])
  const needle = filter.trim().toLowerCase()
  const files = useMemo(() => (needle ? sorted.filter((f) => f.name.toLowerCase().includes(needle)) : sorted), [sorted, needle])
  const setSort = (key: SortKey, desc?: boolean) => {
    // Clicking the active column flips its order; a new column starts A to Z,
    // or largest and newest first for size and date.
    const next = { key, desc: desc ?? (key === sort.key ? !sort.desc : key !== 'name') }
    setSortState(next)
    saveSort(next)
  }
  const changeFilter = (v: string) => {
    setFilter(v)
    // Keep only the selected files that stay visible, so a bulk delete never
    // reaches files the filter hides.
    const n = v.trim().toLowerCase()
    if (n) setSelected((s) => s.filter((name) => name.toLowerCase().includes(n)))
  }
  const open = (d: string) => {
    setSelected([])
    setFilter('')
    setParams(d === '/' ? {} : { dir: d })
  }
  const refresh = async () => {
    setSelected([])
    await q.reload()
  }
  const editUrl = (f: FileObject) => `${filesBase}/edit#${encodeURI(join(dir, f.name))}`

  const download = (f: FileObject) =>
    action.run(async () => {
      const r = await api.get<Item<{ url: string }>>(`${base}/files/download${qs({ file: join(dir, f.name) })}`)
      window.location.assign(r.attributes.url)
    })
  const uploadFiles = (list: FileList | File[] | null) => {
    // Copy the files first: a FileList is live, and clearing the file input
    // (so the same file can be picked again) empties it before the upload runs.
    const picked = Array.from(list ?? [])
    if (picked.length === 0) return
    const ctl = new AbortController()
    cancelUpload.current = ctl
    return action.run(async () => {
      try {
        const r = await api.get<Item<{ url: string }>>(`${base}/files/upload`)
        await sendFiles(`${r.attributes.url}&directory=${encodeURIComponent(dir)}`, picked, setProgress, ctl.signal, t('files.uploadFailed'))
      } catch (e) {
        if (e instanceof UploadAborted) return
        throw e
      } finally {
        setProgress(undefined)
        cancelUpload.current = undefined
      }
      await refresh()
    })
  }
  const run = (fn: () => Promise<unknown>) => action.run(async () => (await fn(), await refresh()))
  const compress = (names: string[]) => run(() => api.post(`${base}/files/compress`, { root: dir, files: names }))
  const decompress = (f: FileObject) => run(() => api.post(`${base}/files/decompress`, { root: dir, file: f.name }))
  const copy = (f: FileObject) => run(() => api.post(`${base}/files/copy`, { location: join(dir, f.name) }))

  const allSelected = files.length > 0 && selected.length === files.length
  const onDrop = (e: DragEvent) => {
    e.preventDefault()
    setDragging(false)
    if (can('file.create') && e.dataTransfer.files.length) void uploadFiles(e.dataTransfer.files)
  }

  return (
    <div
      className="relative space-y-3 md:space-y-4"
      onDragOver={(e) => {
        if (!can('file.create') || !e.dataTransfer.types.includes('Files')) return
        e.preventDefault()
        setDragging(true)
      }}
      onDragLeave={(e) => e.currentTarget === e.target && setDragging(false)}
      onDrop={onDrop}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
          <input
            type="checkbox"
            aria-label={t('files.selectAll')}
            className="size-4 shrink-0 accent-ember-500 max-md:size-5"
            checked={allSelected}
            disabled={files.length === 0}
            onChange={(e) => setSelected(e.target.checked ? files.map((f) => f.name) : [])}
          />
          <Breadcrumbs dir={dir} filesBase={filesBase} onOpen={open} />
        </div>
        {canMount && !can('file.create') && <MountDriveButton />}
        {can('file.create') && (
          <div className="flex gap-2 max-sm:grid max-sm:w-full max-sm:grid-cols-3 [&>button]:whitespace-nowrap">
            {canMount && (
              <div className="max-sm:col-span-3">
                <MountDriveButton />
              </div>
            )}
            <Button size="sm" onClick={() => setDialog({ kind: 'folder' })}>
              <span className="sm:hidden">{t('files.newFolderShort')}</span>
              <span className="max-sm:hidden">{t('files.newFolder')}</span>
            </Button>
            <Button size="sm" onClick={() => upload.current?.click()} busy={action.busy}>
              {t('files.upload')}
            </Button>
            <Button size="sm" variant="primary" onClick={() => navigate(`${filesBase}/new#${encodeURI(dir)}`)}>
              {t('files.newFile')}
            </Button>
            <input ref={upload} type="file" multiple hidden onChange={(e) => (void uploadFiles(e.target.files), (e.target.value = ''))} />
          </div>
        )}
      </div>
      {progress && (
        <div className="glass flex items-center gap-3 rounded-xl px-4 py-3" role="status">
          <Glyph d={paths.upload} className="size-5 shrink-0 text-ember-400" />
          <div className="min-w-0 flex-1">
            <div className="flex justify-between gap-3 text-sm">
              <span className="truncate text-zinc-200">
                {progress.name ? t('files.uploadingName', { name: progress.name }) : t('files.uploadingCount', { count: progress.files })}
              </span>
              <span className="shrink-0 text-zinc-400 tabular-nums">
                <span className="max-sm:hidden">{t('files.uploadedOf', { done: bytes(progress.loaded), total: bytes(progress.total) })} · </span>
                {progress.total ? Math.floor((progress.loaded / progress.total) * 100) : 0}%
              </span>
            </div>
            <div
              className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-tint/[0.06]"
              role="progressbar"
              aria-label={t('files.uploadProgress')}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={progress.total ? Math.floor((progress.loaded / progress.total) * 100) : 0}
            >
              <div className="phoenix-gradient h-full rounded-full transition-[width] duration-200" style={{ width: `${progress.total ? (progress.loaded / progress.total) * 100 : 0}%` }} />
            </div>
          </div>
          <Button size="sm" onClick={() => cancelUpload.current?.abort()}>
            {t('files.cancelUpload')}
          </Button>
        </div>
      )}
      <ErrorText>{action.error ?? q.error?.message}</ErrorText>
      {(sorted.length > 0 || filter) && (
        <div className="flex items-center gap-2">
          <Input
            type="search"
            value={filter}
            onChange={(e) => changeFilter(e.target.value)}
            onKeyDown={(e) => e.key === 'Escape' && changeFilter('')}
            placeholder={t('files.filter')}
            aria-label={t('files.filter')}
            className="min-w-0 flex-1 py-1.5 sm:max-w-72"
          />
          {/* Phones have no column headers, so the sort is a menu there. */}
          <Select
            aria-label={t('files.sortBy')}
            className="!w-40 shrink-0 py-1.5 sm:hidden"
            value={`${sort.key}:${sort.desc ? 'desc' : 'asc'}`}
            onChange={(e) => {
              const [key, order] = e.target.value.split(':')
              setSort(key as SortKey, order === 'desc')
            }}
          >
            <option value="name:asc">{t('files.sortNameAsc')}</option>
            <option value="name:desc">{t('files.sortNameDesc')}</option>
            <option value="size:desc">{t('files.sortSizeDesc')}</option>
            <option value="size:asc">{t('files.sortSizeAsc')}</option>
            <option value="modified:desc">{t('files.sortNewest')}</option>
            <option value="modified:asc">{t('files.sortOldest')}</option>
          </Select>
          {needle && (
            <span className="whitespace-nowrap text-xs text-zinc-500 max-sm:hidden">{t('files.shown', { count: files.length, total: sorted.length })}</span>
          )}
        </div>
      )}
      <div className="glass overflow-hidden rounded-xl">
        {q.loading && !q.data ? (
          <Loading />
        ) : files.length === 0 && dir === '/' ? (
          <Empty title={t('files.empty')} />
        ) : (
          <ul className="divide-y divide-tint/[0.04]">
            {sorted.length > 0 && (
              <li className="flex items-center gap-3 px-4 py-2 text-xs font-medium tracking-wide text-zinc-500 uppercase max-sm:hidden">
                <span className="size-4 shrink-0" />
                <SortHeader label={t('files.name')} k="name" sort={sort} onSort={setSort} className="flex-1 ps-8" />
                <SortHeader label={t('files.size')} k="size" sort={sort} onSort={setSort} className="w-24 justify-end" />
                <SortHeader label={t('files.modified')} k="modified" sort={sort} onSort={setSort} className="w-36 justify-end max-md:hidden" />
                <span className="size-9 shrink-0" />
              </li>
            )}
            {dir !== '/' && (
              <li>
                <button
                  type="button"
                  className="flex w-full items-center gap-3 px-4 py-2.5 text-start text-sm text-zinc-400 hover:bg-tint/[0.03] hover:text-fg max-md:min-h-12"
                  onClick={() => open(dir.split('/').slice(0, -1).join('/') || '/')}
                >
                  <span className="size-4 max-md:size-5" />
                  <Glyph d={paths.folder} className="size-5 text-zinc-500" />
                  ..
                </button>
              </li>
            )}
            {files.length === 0 && (
              <li className="px-4 py-8 text-center text-sm text-zinc-500">{needle ? t('files.noMatch', { filter: filter.trim() }) : t('files.empty')}</li>
            )}
            {files.map((f) => {
              const isSel = selected.includes(f.name)
              const name = (
                <>
                  <FileIcon f={f} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm text-zinc-100">{f.name}</span>
                    {/* On phones the size and date sit under the name. */}
                    <span className="block truncate text-xs text-zinc-500 sm:hidden">
                      {f.is_file ? `${bytes(f.size)} · ` : ''}
                      {relative(f.modified_at)}
                    </span>
                  </span>
                </>
              )
              const nameCls = 'flex min-w-0 flex-1 items-center gap-3 py-2.5 text-start max-md:min-h-12'
              return (
                <li key={f.name} className={`group flex items-center gap-3 px-4 transition-colors hover:bg-tint/[0.03] ${isSel ? 'bg-ember-500/[0.06]' : ''}`}>
                  <input
                    type="checkbox"
                    aria-label={f.name}
                    className="size-4 shrink-0 accent-ember-500 max-md:size-5"
                    checked={isSel}
                    onChange={(e) => setSelected((s) => (e.target.checked ? [...s, f.name] : s.filter((x) => x !== f.name)))}
                  />
                  {!f.is_file ? (
                    <button type="button" className={nameCls} onClick={() => open(join(dir, f.name))}>
                      {name}
                    </button>
                  ) : editable(f) && can('file.read-content') ? (
                    <Link to={editUrl(f)} className={nameCls}>
                      {name}
                    </Link>
                  ) : (
                    <div className={nameCls}>{name}</div>
                  )}
                  <span className="hidden w-24 shrink-0 text-end text-sm text-zinc-400 tabular-nums sm:block">{f.is_file ? bytes(f.size) : ''}</span>
                  <span className="hidden w-36 shrink-0 text-end text-sm text-zinc-500 md:block" title={new Date(f.modified_at).toLocaleString()}>
                    {relative(f.modified_at)}
                  </span>
                  <RowMenu
                    label={`${t('files.actions')}: ${f.name}`}
                    items={[
                      can('file.update') && { label: t('files.rename'), onClick: () => setDialog({ kind: 'rename', file: f }) },
                      can('file.update') && { label: t('files.move'), onClick: () => setDialog({ kind: 'move', file: f }) },
                      can('file.update') && { label: t('files.permissions'), onClick: () => setDialog({ kind: 'chmod', file: f }) },
                      f.is_file && can('file.create') && { label: t('files.copy'), onClick: () => void copy(f) },
                      archive.test(f.name) && f.is_file
                        ? can('file.archive') && { label: t('files.unarchive'), onClick: () => void decompress(f) }
                        : can('file.archive') && { label: t('files.compress'), onClick: () => void compress([f.name]) },
                      f.is_file && can('file.read-content') && { label: t('files.download'), onClick: () => void download(f) },
                      can('file.delete') && { label: t('files.delete'), danger: true, onClick: () => setDialog({ kind: 'delete', file: f }) },
                    ]}
                  />
                </li>
              )
            })}
          </ul>
        )}
      </div>
      {dragging && (
        <div className="pointer-events-none fixed inset-0 z-40 flex items-center justify-center bg-ink-950/80 backdrop-blur-sm">
          <div className="flex flex-col items-center gap-3 rounded-2xl border-2 border-dashed border-ember-500/60 px-12 py-10 text-zinc-200">
            <Glyph d={paths.upload} className="size-10 text-ember-400" />
            {t('files.upload')}
          </div>
        </div>
      )}
      {selected.length > 0 && (
        <div className="fixed inset-x-0 bottom-[calc(4.75rem+env(safe-area-inset-bottom))] z-30 flex justify-center px-3 md:bottom-6 md:ps-60">
          <div className="sheet-in flex items-center gap-2 rounded-2xl border border-tint/10 bg-ink-850/95 p-2 ps-4 text-sm shadow-2xl backdrop-blur-xl">
            <span className="me-1 whitespace-nowrap text-zinc-300">{t('files.selected', { count: selected.length })}</span>
            {can('file.update') && (
              <Button size="sm" onClick={() => setDialog({ kind: 'moveMany' })}>
                {t('files.move')}
              </Button>
            )}
            {can('file.archive') && (
              <Button size="sm" onClick={() => void compress(selected)} busy={action.busy}>
                {t('files.compress')}
              </Button>
            )}
            {can('file.delete') && (
              <Button size="sm" variant="danger" onClick={() => setDialog({ kind: 'deleteMany' })}>
                {t('files.delete')}
              </Button>
            )}
          </div>
        </div>
      )}
      {/* Room for the bulk action bar so it never covers the last row. */}
      {selected.length > 0 && <div className="h-16" aria-hidden />}

      <NameModal
        open={dialog?.kind === 'folder'}
        title={t('files.newFolder')}
        label={t('files.folderName')}
        initial=""
        onClose={() => setDialog(undefined)}
        onSubmit={async (name) => (await api.post(`${base}/files/create-folder`, { root: dir, name }), await refresh())}
      />
      <NameModal
        open={dialog?.kind === 'rename'}
        title={t('files.rename')}
        label={t('files.name')}
        initial={dialog?.kind === 'rename' ? dialog.file.name : ''}
        onClose={() => setDialog(undefined)}
        onSubmit={async (to) => dialog?.kind === 'rename' && (await api.put(`${base}/files/rename`, { root: dir, files: [{ from: dialog.file.name, to }] }), await refresh())}
      />
      <NameModal
        open={dialog?.kind === 'move' || dialog?.kind === 'moveMany'}
        title={t('files.moveTitle')}
        label={t('files.move')}
        hint={t('files.moveHint')}
        initial={dialog?.kind === 'move' ? dialog.file.name : dialog?.kind === 'moveMany' ? '../' : ''}
        onClose={() => setDialog(undefined)}
        onSubmit={async (to) => {
          const names = dialog?.kind === 'move' ? [dialog.file.name] : selected
          // Several files move into the folder given; one file can also be renamed.
          const files = names.map((from) => ({ from, to: names.length > 1 || to.endsWith('/') ? `${to.replace(/\/+$/, '')}/${from}` : to }))
          await api.put(`${base}/files/rename`, { root: dir, files })
          await refresh()
        }}
      />
      <NameModal
        open={dialog?.kind === 'chmod'}
        title={t('files.permissionsTitle')}
        label={t('files.mode')}
        hint={t('files.modeHint')}
        initial={dialog?.kind === 'chmod' ? (dialog.file.mode_bits ?? (dialog.file.is_file ? '644' : '755')) : ''}
        onClose={() => setDialog(undefined)}
        onSubmit={async (mode) =>
          dialog?.kind === 'chmod' && (await api.post(`${base}/files/chmod`, { root: dir, files: [{ file: dialog.file.name, mode }] }), await refresh())
        }
      />
      <ConfirmModal
        open={dialog?.kind === 'delete' || dialog?.kind === 'deleteMany'}
        title={t('files.deleteTitle')}
        body={dialog?.kind === 'delete' ? t('files.deleteOne', { name: dialog.file.name }) : t('files.deleteBody', { count: selected.length })}
        onClose={() => setDialog(undefined)}
        onConfirm={async () => {
          const names = dialog?.kind === 'delete' ? [dialog.file.name] : selected
          await api.post(`${base}/files/delete`, { root: dir, files: names })
          await refresh()
        }}
      />
    </div>
  )
}

function SortHeader({ label, k, sort, onSort, className }: { label: string; k: SortKey; sort: Sort; onSort: (k: SortKey) => void; className: string }) {
  const active = sort.key === k
  const end = className.includes('justify-end')
  const arrow = active && (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} className="size-3" aria-hidden>
      <path d={sort.desc ? 'M6 9l6 6 6-6' : 'M6 15l6-6 6 6'} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
  return (
    <span className={`flex shrink-0 ${className}`} aria-sort={active ? (sort.desc ? 'descending' : 'ascending') : undefined}>
      <button
        type="button"
        onClick={() => onSort(k)}
        className={`flex items-center gap-1 uppercase hover:text-zinc-200 ${active ? 'text-zinc-300' : ''}`}
      >
        {/* Right-aligned columns put the arrow first, so the label lines up with the values. */}
        {end && arrow}
        {label}
        {!end && arrow}
      </button>
    </span>
  )
}
