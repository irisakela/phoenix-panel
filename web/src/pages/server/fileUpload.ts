// Uploads files to Wings with XMLHttpRequest rather than fetch, because only
// XHR reports how much of the request body has been sent, which drives the
// file manager's progress bar.

export type UploadProgress = { loaded: number; total: number; files: number; name: string }

export class UploadAborted extends Error {}

export function sendFiles(
  url: string,
  picked: File[],
  onProgress: (p: UploadProgress) => void,
  signal: AbortSignal,
  failed: string,
): Promise<void> {
  const form = new FormData()
  for (const f of picked) form.append('files', f, f.name)
  const total = picked.reduce((n, f) => n + f.size, 0)
  const name = picked.length === 1 ? picked[0].name : ''
  onProgress({ loaded: 0, total, files: picked.length, name })

  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', url)
    xhr.responseType = 'text'
    // The browser's total includes the multipart framing, so scale it back to
    // the files' own size for the "x of y" label.
    xhr.upload.onprogress = (e) => {
      if (!e.lengthComputable || e.total === 0) return
      onProgress({ loaded: Math.min(total, Math.round((e.loaded / e.total) * total)), total, files: picked.length, name })
    }
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) return resolve()
      // Wings answers {"error": "..."}; show its reason when there is one.
      let reason: string | undefined
      try {
        reason = (JSON.parse(xhr.responseText) as { error?: string }).error
      } catch {
        /* not JSON */
      }
      reject(new Error(reason ? `${failed} ${reason}` : failed))
    }
    xhr.onerror = () => reject(new Error(failed))
    xhr.onabort = () => reject(new UploadAborted())
    signal.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(form)
  })
}

export type SortKey = 'name' | 'size' | 'modified'
export type Sort = { key: SortKey; desc: boolean }

const sortStorage = 'phoenix.files.sort'

export function loadSort(): Sort {
  try {
    const v = JSON.parse(localStorage.getItem(sortStorage) ?? '') as Sort
    if (['name', 'size', 'modified'].includes(v.key)) return { key: v.key, desc: !!v.desc }
  } catch {
    /* no saved choice */
  }
  return { key: 'name', desc: false }
}

export function saveSort(s: Sort) {
  try {
    localStorage.setItem(sortStorage, JSON.stringify(s))
  } catch {
    /* storage full or blocked */
  }
}

type Sortable = { name: string; is_file: boolean; size: number; modified_at: string }

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

/** Folders always come first; within each group, sorts by the chosen column. */
export function sortFiles<T extends Sortable>(files: T[], s: Sort): T[] {
  const dir = s.desc ? -1 : 1
  const byName = (a: T, b: T) => collator.compare(a.name, b.name)
  return [...files].sort((a, b) => {
    if (a.is_file !== b.is_file) return a.is_file ? 1 : -1
    let c = 0
    // Folders have no size of their own, so a size sort keeps them by name.
    if (s.key === 'size' && a.is_file) c = a.size - b.size
    else if (s.key === 'modified') c = Date.parse(a.modified_at) - Date.parse(b.modified_at)
    return (c || byName(a, b)) * (s.key === 'size' && !a.is_file ? 1 : dir)
  })
}
