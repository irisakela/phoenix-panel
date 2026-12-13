import { useLayoutEffect, useRef, type ReactNode } from 'react'

// Tables.

/**
 * A data table. On phones each row turns into a card: the first labelled
 * column becomes the card's title, other columns show as labelled fields and
 * a trailing unlabelled column (row actions) goes along the bottom.
 */
export function Table({ head, children }: { head: ReactNode[]; children: ReactNode }) {
  const ref = useRef<HTMLTableElement>(null)
  const labels = head.map((h) => (typeof h === 'string' || typeof h === 'number' ? String(h) : ''))
  const key = labels.join('\u0000')
  useLayoutEffect(() => {
    const table = ref.current
    if (!table) return
    const names = key.split('\u0000')
    const label = () => {
      for (const row of Array.from(table.tBodies[0]?.rows ?? [])) {
        const cells = Array.from(row.cells)
        // A row that spans columns (an empty or loading row) stays as it is.
        if (cells.length !== names.length) continue
        const title = names.findIndex((n) => n !== '')
        cells.forEach((cell, i) => {
          const role = i === title ? 'title' : names[i] ? 'field' : i < title ? 'lead' : 'actions'
          if (cell.dataset.label !== names[i]) cell.dataset.label = names[i]
          if (cell.dataset.cell !== role) cell.dataset.cell = role
        })
      }
    }
    label()
    const obs = new MutationObserver(label)
    obs.observe(table, { childList: true, subtree: true })
    return () => obs.disconnect()
  }, [key])
  return (
    <div className="-mx-5 -my-5 overflow-x-auto">
      <table ref={ref} className="responsive-table w-full text-sm">
        <thead>
          <tr className="border-b border-tint/[0.06] text-start text-xs tracking-wide text-zinc-500 uppercase">
            {head.map((h, i) => (
              <th key={i} className="px-5 py-3 text-start font-medium">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-tint/[0.04]">{children}</tbody>
      </table>
    </div>
  )
}

export function Td({ children, className = '' }: { children?: ReactNode; className?: string }) {
  return <td className={`px-5 py-3 align-middle ${className}`}>{children}</td>
}
