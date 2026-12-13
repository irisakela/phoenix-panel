// Pieces shared by the file manager and the file editor.
import { Fragment } from 'react'
import { Link } from 'react-router'

export interface FileObject {
  name: string
  mode: string
  mode_bits?: string
  size: number
  is_file: boolean
  is_symlink: boolean
  mimetype: string
  modified_at: string
}

export function join(dir: string, name: string) {
  return `${dir.replace(/\/+$/, '')}/${name}`.replace(/\/{2,}/g, '/').replace(/^\/*/, '/')
}

export function dirname(path: string) {
  return path.split('/').slice(0, -1).join('/') || '/'
}

export function basename(path: string) {
  return path.split('/').filter(Boolean).pop() ?? ''
}

/** The file manager's URL for a directory. */
export function filesUrl(base: string, dir: string) {
  return dir === '/' || dir === '' ? base : `${base}?dir=${encodeURIComponent(dir)}`
}

/**
 * "/home/container/plugins/config.yml", each folder a link back to the file
 * manager, like the path bar above Pterodactyl's file manager and editor.
 */
export function Breadcrumbs({ dir, file, filesBase, onOpen }: { dir: string; file?: string; filesBase: string; onOpen?: (dir: string) => void }) {
  const crumbs = dir.split('/').filter(Boolean)
  const part = (label: string, to: string, key: string) =>
    onOpen ? (
      <button key={key} type="button" className="text-zinc-300 hover:text-ember-400" onClick={() => onOpen(to)}>
        {label}
      </button>
    ) : (
      <Link key={key} to={filesUrl(filesBase, to)} className="text-zinc-300 hover:text-ember-400">
        {label}
      </Link>
    )
  return (
    <nav aria-label="Path" className="flex min-w-0 flex-wrap items-center gap-x-1 font-mono text-sm text-zinc-500">
      <span className="text-zinc-500">/home/</span>
      {part('container', '/', 'root')}
      <span>/</span>
      {crumbs.map((c, i) => (
        <Fragment key={i}>
          {part(c, `/${crumbs.slice(0, i + 1).join('/')}`, `c${i}`)}
          <span>/</span>
        </Fragment>
      ))}
      {file && <span className="break-all text-fg">{file}</span>}
    </nav>
  )
}
