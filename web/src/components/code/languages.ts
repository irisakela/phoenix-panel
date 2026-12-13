// Languages offered by the file editor, picked from the file name like
// Pterodactyl's editor does. Each grammar loads on demand.
import { StreamLanguage, type LanguageSupport, type StreamParser } from '@codemirror/language'
import type { Extension } from '@codemirror/state'

export interface EditorLanguage {
  id: string
  name: string
  /** File extensions (without the dot) or full lower-case file names. */
  match: string[]
  load?: () => Promise<Extension>
}

const legacy = (p: Promise<StreamParser<unknown>>) => p.then((parser) => StreamLanguage.define(parser) as Extension)
const lang = (p: Promise<LanguageSupport>) => p as Promise<Extension>

export const languages: EditorLanguage[] = [
  { id: 'text', name: 'Plain Text', match: ['txt', 'log'] },
  { id: 'properties', name: 'Properties', match: ['properties', 'ini', 'cfg', 'conf', 'env', 'lang'], load: () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties as StreamParser<unknown>)) },
  { id: 'yaml', name: 'YAML', match: ['yml', 'yaml'], load: () => lang(import('@codemirror/lang-yaml').then((m) => m.yaml())) },
  { id: 'json', name: 'JSON', match: ['json', 'json5', 'mcmeta', 'jsonc'], load: () => lang(import('@codemirror/lang-json').then((m) => m.json())) },
  { id: 'toml', name: 'TOML', match: ['toml'], load: () => legacy(import('@codemirror/legacy-modes/mode/toml').then((m) => m.toml as StreamParser<unknown>)) },
  { id: 'javascript', name: 'JavaScript', match: ['js', 'mjs', 'cjs', 'jsx'], load: () => lang(import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true }))) },
  { id: 'typescript', name: 'TypeScript', match: ['ts', 'mts', 'cts', 'tsx'], load: () => lang(import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true, jsx: true }))) },
  { id: 'python', name: 'Python', match: ['py'], load: () => lang(import('@codemirror/lang-python').then((m) => m.python())) },
  { id: 'java', name: 'Java', match: ['java', 'kt', 'groovy', 'gradle'], load: () => lang(import('@codemirror/lang-java').then((m) => m.java())) },
  { id: 'lua', name: 'Lua', match: ['lua'], load: () => legacy(import('@codemirror/legacy-modes/mode/lua').then((m) => m.lua as StreamParser<unknown>)) },
  { id: 'shell', name: 'Shell', match: ['sh', 'bash', 'zsh', 'command'], load: () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell as StreamParser<unknown>)) },
  { id: 'dockerfile', name: 'Dockerfile', match: ['dockerfile'], load: () => legacy(import('@codemirror/legacy-modes/mode/dockerfile').then((m) => m.dockerFile as StreamParser<unknown>)) },
  { id: 'xml', name: 'XML', match: ['xml', 'svg', 'xsd', 'pom'], load: () => lang(import('@codemirror/lang-xml').then((m) => m.xml())) },
  { id: 'html', name: 'HTML', match: ['html', 'htm'], load: () => lang(import('@codemirror/lang-html').then((m) => m.html())) },
  { id: 'css', name: 'CSS', match: ['css', 'scss', 'less'], load: () => lang(import('@codemirror/lang-css').then((m) => m.css())) },
  { id: 'markdown', name: 'Markdown', match: ['md', 'markdown'], load: () => lang(import('@codemirror/lang-markdown').then((m) => m.markdown())) },
  { id: 'sql', name: 'SQL', match: ['sql'], load: () => lang(import('@codemirror/lang-sql').then((m) => m.sql())) },
  { id: 'php', name: 'PHP', match: ['php'], load: () => lang(import('@codemirror/lang-php').then((m) => m.php())) },
  { id: 'nginx', name: 'Nginx', match: ['nginx'], load: () => legacy(import('@codemirror/legacy-modes/mode/nginx').then((m) => m.nginx as StreamParser<unknown>)) },
]

/** The language for a file name, falling back to plain text. */
export function languageFor(path: string): EditorLanguage {
  const name = path.split('/').pop()?.toLowerCase() ?? ''
  const ext = name.includes('.') ? name.split('.').pop()! : name
  return languages.find((l) => l.match.includes(name) || l.match.includes(ext)) ?? languages[0]
}
