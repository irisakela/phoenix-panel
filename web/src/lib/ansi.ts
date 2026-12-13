// A small ANSI escape code parser for the server console, so coloured output
// (Minecraft, Wings' daemon lines, install scripts) keeps its colours the way
// Pterodactyl's xterm console shows them. Only SGR codes (colours and text
// style) are kept; cursor movement and other control codes are dropped.

export interface Style {
  fg?: string
  bg?: string
  bold?: boolean
  dim?: boolean
  italic?: boolean
  underline?: boolean
  inverse?: boolean
  strike?: boolean
}

export interface Segment extends Style {
  text: string
}

// The 16 basic colours, tuned for Phoenix's dark console background.
const basic = [
  '#3f3f46', '#f87171', '#4ade80', '#facc15', '#60a5fa', '#c084fc', '#22d3ee', '#d4d4d8',
  '#71717a', '#fca5a5', '#86efac', '#fde047', '#93c5fd', '#d8b4fe', '#67e8f9', '#fafafa',
]

function color256(n: number): string | undefined {
  if (n < 0 || n > 255) return undefined
  if (n < 16) return basic[n]
  if (n >= 232) {
    const v = 8 + (n - 232) * 10
    return `rgb(${v},${v},${v})`
  }
  const i = n - 16
  const c = (x: number) => (x === 0 ? 0 : 55 + x * 40)
  return `rgb(${c(Math.floor(i / 36))},${c(Math.floor(i / 6) % 6)},${c(i % 6)})`
}

/** Applies one SGR sequence ("1;33", "38;5;208", ...) to a style. */
function sgr(style: Style, params: string): Style {
  const codes = params === '' ? [0] : params.split(/[;:]/).map((p) => (p === '' ? 0 : Number(p)))
  let s = { ...style }
  for (let i = 0; i < codes.length; i++) {
    const c = codes[i]
    if (c === 0) s = {}
    else if (c === 1) s.bold = true
    else if (c === 2) s.dim = true
    else if (c === 3) s.italic = true
    else if (c === 4) s.underline = true
    else if (c === 7) s.inverse = true
    else if (c === 9) s.strike = true
    else if (c === 21 || c === 22) s = { ...s, bold: false, dim: false }
    else if (c === 23) s.italic = false
    else if (c === 24) s.underline = false
    else if (c === 27) s.inverse = false
    else if (c === 29) s.strike = false
    else if (c >= 30 && c <= 37) s.fg = basic[c - 30]
    else if (c >= 90 && c <= 97) s.fg = basic[c - 90 + 8]
    else if (c === 39) s.fg = undefined
    else if (c >= 40 && c <= 47) s.bg = basic[c - 40]
    else if (c >= 100 && c <= 107) s.bg = basic[c - 100 + 8]
    else if (c === 49) s.bg = undefined
    else if (c === 38 || c === 48) {
      let value: string | undefined
      if (codes[i + 1] === 5) {
        value = color256(codes[i + 2])
        i += 2
      } else if (codes[i + 1] === 2) {
        const [r, g, b] = codes.slice(i + 2, i + 5)
        value = `rgb(${r ?? 0},${g ?? 0},${b ?? 0})`
        i += 4
      }
      if (c === 38) s.fg = value
      else s.bg = value
    }
  }
  return s
}

// SGR, other CSI sequences, OSC sequences, and lone escapes / control bytes.
const token = /\x1b\[([0-9;:?]*)([A-Za-z])|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Za-z0-9]|\x1b[=>78]|[\x00-\x08\x0b-\x1f\x7f]/g // eslint-disable-line no-control-regex

/**
 * Parses one line of output, starting from the style the previous line ended
 * with, and returns its segments and the style it ends with.
 */
export function parseLine(line: string, start: Style): { segments: Segment[]; end: Style } {
  // A carriage return redraws the line (progress bars): keep what is drawn last.
  const cr = line.lastIndexOf('\r')
  if (cr >= 0 && cr < line.length - 1) line = line.slice(cr + 1)
  const segments: Segment[] = []
  let style = start
  let last = 0
  const add = (text: string) => {
    if (!text) return
    const prev = segments[segments.length - 1]
    if (prev && sameStyle(prev, style)) prev.text += text
    else segments.push({ ...style, text })
  }
  for (const m of line.matchAll(token)) {
    add(line.slice(last, m.index))
    last = m.index + m[0].length
    if (m[2] === 'm') style = sgr(style, m[1] ?? '')
  }
  add(line.slice(last))
  return { segments, end: style }
}

function sameStyle(a: Style, b: Style) {
  return a.fg === b.fg && a.bg === b.bg && !!a.bold === !!b.bold && !!a.dim === !!b.dim && !!a.italic === !!b.italic && !!a.underline === !!b.underline && !!a.inverse === !!b.inverse && !!a.strike === !!b.strike
}

/** Removes every escape code, for copying or searching plain text. */
export function stripAnsi(text: string) {
  return text.replace(token, '')
}
