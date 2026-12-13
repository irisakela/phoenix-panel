// A CodeMirror 6 code editor in Phoenix's colours, used by the file editor.
import { autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap } from '@codemirror/autocomplete'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { bracketMatching, foldGutter, foldKeymap, HighlightStyle, indentOnInput, syntaxHighlighting } from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { Compartment, EditorState } from '@codemirror/state'
import {
  type PluginValue,
  ViewPlugin,
  crosshairCursor,
  drawSelection,
  dropCursor,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  rectangularSelection,
} from '@codemirror/view'
import { tags as t } from '@lezer/highlight'
import { useEffect, useRef } from 'react'
import { yCollab, yUndoManagerKeymap } from 'y-codemirror.next'
import type { Awareness } from 'y-protocols/awareness'
import type * as Y from 'yjs'
import { languages } from './languages'

const theme = EditorView.theme(
  {
    '&': { height: '100%', fontSize: '13px', backgroundColor: 'var(--color-ink-950)', color: '#d4d4d8' },
    '&.cm-focused': { outline: 'none' },
    '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.6' },
    '.cm-content': { caretColor: 'var(--color-ember-400)', padding: '8px 0' },
    '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--color-ember-400)', borderLeftWidth: '2px' },
    '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
      backgroundColor: 'rgb(249 115 22 / 0.28) !important',
    },
    '.cm-activeLine': { backgroundColor: 'rgb(255 255 255 / 0.035)' },
    '.cm-gutters': { backgroundColor: 'var(--color-ink-950)', color: '#52525b', border: 'none', borderRight: '1px solid rgb(255 255 255 / 0.06)' },
    '.cm-activeLineGutter': { backgroundColor: 'rgb(255 255 255 / 0.035)', color: '#d4d4d8' },
    '.cm-lineNumbers .cm-gutterElement': { padding: '0 10px 0 12px', minWidth: '36px' },
    '.cm-foldPlaceholder': { backgroundColor: 'rgb(255 255 255 / 0.08)', border: 'none', color: '#a1a1aa' },
    '.cm-matchingBracket': { backgroundColor: 'rgb(249 115 22 / 0.2)', outline: '1px solid rgb(249 115 22 / 0.5)' },
    '.cm-selectionMatch': { backgroundColor: 'rgb(255 255 255 / 0.08)' },
    '.cm-searchMatch': { backgroundColor: 'rgb(250 204 21 / 0.25)', outline: '1px solid rgb(250 204 21 / 0.5)' },
    '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'rgb(249 115 22 / 0.45)' },
    '.cm-panels': { backgroundColor: 'var(--color-ink-850)', color: '#e4e4e7', borderColor: 'rgb(255 255 255 / 0.08)' },
    '.cm-panels.cm-panels-top': { borderBottom: '1px solid rgb(255 255 255 / 0.08)' },
    '.cm-panel input, .cm-panel button': { fontSize: '12px' },
    '.cm-textfield': { backgroundColor: 'var(--color-ink-800)', border: '1px solid rgb(255 255 255 / 0.1)', borderRadius: '6px', color: '#f4f4f5' },
    '.cm-button': { backgroundImage: 'none', backgroundColor: 'rgb(255 255 255 / 0.06)', border: '1px solid rgb(255 255 255 / 0.1)', borderRadius: '6px', color: '#e4e4e7' },
    '.cm-tooltip': { backgroundColor: 'var(--color-ink-850)', border: '1px solid rgb(255 255 255 / 0.1)', borderRadius: '8px' },
    '.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: 'rgb(249 115 22 / 0.25)', color: '#fff' },
    // Other people's cursors (live co-editing): always show their names.
    // Names show while that person is moving or typing, and on hover, so
    // they do not keep covering the line above.
    '.cm-ySelectionCaret > .cm-ySelectionInfo': {
      transitionDelay: '0s',
      top: '-1.35em',
      padding: '1px 5px',
      borderRadius: '4px 4px 4px 0',
      fontFamily: 'var(--font-sans, system-ui)',
      fontSize: '11px',
      fontWeight: '600',
      color: '#09090b',
    },
    '.cm-ySelectionCaret.cm-yActive > .cm-ySelectionInfo, .cm-ySelectionCaret:hover > .cm-ySelectionInfo': { opacity: 1 },
    '.cm-ySelectionCaret': { borderLeftWidth: '2px', marginLeft: '-1px' },
  },
  { dark: true },
)

const highlight = HighlightStyle.define([
  { tag: [t.comment, t.lineComment, t.blockComment, t.meta], color: '#71717a', fontStyle: 'italic' },
  { tag: [t.keyword, t.operatorKeyword, t.modifier, t.controlKeyword, t.definitionKeyword], color: '#fb7185' },
  { tag: [t.string, t.special(t.string), t.regexp], color: '#a3e635' },
  { tag: [t.number, t.bool, t.null, t.atom], color: '#fdba74' },
  { tag: [t.propertyName, t.attributeName, t.definition(t.propertyName)], color: '#fb923c' },
  { tag: [t.variableName, t.labelName], color: '#e4e4e7' },
  { tag: [t.function(t.variableName), t.function(t.propertyName)], color: '#facc15' },
  { tag: [t.typeName, t.className, t.namespace], color: '#7dd3fc' },
  { tag: [t.tagName, t.heading], color: '#f472b6', fontWeight: '600' },
  { tag: [t.operator, t.punctuation, t.separator, t.bracket], color: '#a1a1aa' },
  { tag: t.link, color: '#7dd3fc', textDecoration: 'underline' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.invalid, color: '#f43f5e' },
])

/** A shared document for live co-editing (see lib/collab). */
export interface CodeEditorCollab {
  text: Y.Text
  awareness: Awareness
  undoManager: Y.UndoManager
}

// activeNames marks the carets of people who moved or typed in the last few
// seconds (cm-yActive), so their name label shows. Carets are told apart by
// colour, which the panel keeps unique within a file.
function activeNames(awareness: Awareness) {
  return ViewPlugin.define((view): PluginValue => {
    const recent = new Map<string, number>()
    let timer: ReturnType<typeof setTimeout> | undefined
    const paint = () => {
      const now = Date.now()
      for (const [c, t] of recent) if (now - t > 3000) recent.delete(c)
      view.dom.querySelectorAll<HTMLElement>('.cm-ySelectionCaret').forEach((el) => {
        const style = el.getAttribute('style') ?? ''
        el.classList.toggle('cm-yActive', [...recent.keys()].some((c) => style.includes(c)))
      })
      clearTimeout(timer)
      if (recent.size) timer = setTimeout(paint, 500)
    }
    const onChange = ({ added, updated }: { added: number[]; updated: number[] }) => {
      for (const id of [...added, ...updated]) {
        if (id === awareness.clientID) continue
        const color = (awareness.getStates().get(id) as { user?: { color?: string } } | undefined)?.user?.color
        if (color) recent.set(color, Date.now())
      }
      // After y-codemirror has redrawn the carets.
      requestAnimationFrame(paint)
    }
    awareness.on('change', onChange)
    return {
      update: () => recent.size > 0 && requestAnimationFrame(paint),
      destroy: () => (awareness.off('change', onChange), clearTimeout(timer)),
    }
  })
}

export interface CodeEditorProps {
  collab?: CodeEditorCollab
  initial?: string
  language: string
  readOnly?: boolean
  onChange?: (value: string) => void
  onSave?: () => void
  className?: string
  label?: string
}

export function CodeEditor({ collab, initial, language, readOnly, onChange, onSave, className, label }: CodeEditorProps) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const lang = useRef(new Compartment())
  const ro = useRef(new Compartment())
  // Callbacks change every render; the editor reads the latest through refs.
  const cb = useRef({ onChange, onSave })
  useEffect(() => {
    cb.current = { onChange, onSave }
  })

  useEffect(() => {
    if (!host.current) return
    const v = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: collab ? collab.text.toString() : initial,
        extensions: [
          lineNumbers(),
          highlightActiveLineGutter(),
          highlightSpecialChars(),
          // With live co-editing, undo only takes back your own changes.
          collab ? [yCollab(collab.text, collab.awareness, { undoManager: collab.undoManager }), activeNames(collab.awareness)] : history(),
          foldGutter(),
          drawSelection(),
          dropCursor(),
          EditorState.allowMultipleSelections.of(true),
          indentOnInput(),
          syntaxHighlighting(highlight, { fallback: true }),
          bracketMatching(),
          closeBrackets(),
          autocompletion({ activateOnTyping: false }),
          rectangularSelection(),
          crosshairCursor(),
          highlightActiveLine(),
          highlightSelectionMatches(),
          search({ top: true }),
          keymap.of([
            { key: 'Mod-s', preventDefault: true, run: () => (cb.current.onSave?.(), true) },
            ...closeBracketsKeymap,
            ...defaultKeymap,
            ...searchKeymap,
            ...(collab ? yUndoManagerKeymap : historyKeymap),
            ...foldKeymap,
            ...completionKeymap,
            indentWithTab,
          ]),
          theme,
          lang.current.of([]),
          ro.current.of(EditorState.readOnly.of(!!readOnly)),
          EditorView.contentAttributes.of({ 'aria-label': label ?? 'Code editor', autocapitalize: 'off', autocorrect: 'off', spellcheck: 'false' }),
          EditorView.updateListener.of((u) => u.docChanged && cb.current.onChange?.(u.state.doc.toString())),
        ],
      }),
    })
    view.current = v
    return () => {
      v.destroy()
      view.current = null
    }
    // The editor is created once per file; the parent remounts it with a key.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    let live = true
    const def = languages.find((l) => l.id === language)
    const apply = (ext: Parameters<Compartment['reconfigure']>[0]) => live && view.current?.dispatch({ effects: lang.current.reconfigure(ext) })
    if (!def?.load) apply([])
    else void def.load().then(apply, () => apply([]))
    return () => {
      live = false
    }
  }, [language])

  useEffect(() => {
    view.current?.dispatch({ effects: ro.current.reconfigure(EditorState.readOnly.of(!!readOnly)) })
  }, [readOnly])

  return <div ref={host} className={className} />
}
