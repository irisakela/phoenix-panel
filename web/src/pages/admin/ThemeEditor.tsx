import { useState, type CSSProperties } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, ErrorText, Field, Input, Loading, Meter, SuccessText } from '../../components/ui'
import { api, useAction, useQuery } from '../../lib/api'
import { refreshSite, useSite } from '../../lib/site'
import { applyTheme, defaultTheme, modes, presets, themeVars, type Mode, type Theme, type ThemeColors } from '../../lib/theme'
import { P } from './common'

// The theme editor (Admin → Settings → Appearance): colors, presets, the
// default light/dark mode, logo and favicon, with a live preview. Values
// are Phoenix settings (/api/phoenix/admin/settings/phoenix).

const keys = {
  accent: 'phoenix:theme:accent',
  gradient_from: 'phoenix:theme:gradient_from',
  gradient_to: 'phoenix:theme:gradient_to',
  dark_bg: 'phoenix:theme:dark_bg',
  light_bg: 'phoenix:theme:light_bg',
  default_mode: 'phoenix:theme:default_mode',
  logo_url: 'phoenix:branding:logo_url',
  favicon_url: 'phoenix:branding:favicon_url',
} as const

type Form = Omit<Theme, 'default_mode'> & { default_mode: Mode; logo_url: string }

const colorFields: (keyof ThemeColors)[] = ['accent', 'gradient_from', 'gradient_to', 'dark_bg', 'light_bg']
const hex = /^#[0-9a-f]{6}$/i

const defaults: Form = { ...defaultTheme, logo_url: '' }

interface Response {
  data: { settings: Record<string, string> }
}

export function ThemeEditor() {
  const q = useQuery<Response>(`${P}/settings/phoenix`)
  if (!q.data) return q.error ? <ErrorText>{q.error.message}</ErrorText> : <Loading />
  const s = q.data.data.settings
  const initial = { ...defaults }
  for (const [field, key] of Object.entries(keys) as [keyof Form, string][]) {
    const v = s[key]
    if (v === undefined || v === '') continue
    if (colorFields.includes(field as keyof ThemeColors) && !hex.test(v)) continue
    if (field === 'default_mode' && !(modes as string[]).includes(v)) continue
    ;(initial as Record<string, string>)[field] = colorFields.includes(field as keyof ThemeColors) ? v.toLowerCase() : v
  }
  return <Editor initial={initial} reload={q.reload} />
}

function Editor({ initial, reload }: { initial: Form; reload: () => Promise<void> }) {
  const { t } = useTranslation('admin')
  const [f, setF] = useState<Form>(initial)
  const [saved, setSaved] = useState(false)
  const a = useAction()
  const update = (patch: Partial<Form>) => {
    setSaved(false)
    setF((cur) => ({ ...cur, ...patch }))
  }
  const preset = presets.find((p) => colorFields.every((k) => p.colors[k] === f[k]))?.id
  const dirty = (Object.keys(keys) as (keyof Form)[]).some((k) => f[k] !== initial[k])
  const isDefault = (Object.keys(keys) as (keyof Form)[]).every((k) => f[k] === defaults[k])

  const save = async () => {
    setSaved(false)
    const body: Record<string, string> = {}
    for (const [field, key] of Object.entries(keys) as [keyof Form, string][]) body[key] = f[field].trim()
    if (await a.run(() => api.patch(`${P}/settings/phoenix`, body))) {
      setSaved(true)
      const site = await refreshSite().catch(() => undefined)
      applyTheme(site?.theme ?? { ...f })
      await reload()
    }
  }

  return (
    <div className="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]">
      <div className="space-y-6">
        <Card title={t('settings.appearance.presets')}>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
            {presets.map((p) => (
              <button
                key={p.id}
                type="button"
                aria-pressed={preset === p.id}
                onClick={() => update(p.colors)}
                className={`flex items-center gap-3 rounded-xl border p-2.5 text-start text-sm transition-colors max-md:min-h-11 ${
                  preset === p.id ? 'border-ember-500/60 bg-ember-500/10 text-fg' : 'border-tint/[0.06] bg-tint/[0.02] text-zinc-300 hover:bg-tint/[0.05]'
                }`}
              >
                <span
                  aria-hidden
                  className="size-7 shrink-0 rounded-lg ring-1 ring-tint/10"
                  style={{ backgroundImage: `linear-gradient(135deg, ${p.colors.gradient_from} 0%, ${p.colors.accent} 55%, ${p.colors.gradient_to} 100%)` }}
                />
                {t(`settings.appearance.preset.${p.id}`)}
              </button>
            ))}
          </div>
        </Card>

        <Card title={t('settings.appearance.colors')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.appearance.colorsHint')}</p>
            <div className="grid gap-4 sm:grid-cols-2">
              {colorFields.map((k) => (
                <ColorField key={k} label={t(`settings.appearance.color.${k}`)} hint={t(`settings.appearance.colorHint.${k}`)} value={f[k]} onChange={(v) => update({ [k]: v })} />
              ))}
            </div>
          </div>
        </Card>

        <Card title={t('settings.appearance.mode')}>
          <div className="space-y-3">
            <p className="text-sm text-zinc-400">{t('settings.appearance.modeHint')}</p>
            <div role="radiogroup" aria-label={t('settings.appearance.mode')} className="inline-flex gap-0.5 rounded-xl border border-tint/[0.06] bg-tint/[0.02] p-0.5 max-sm:flex max-sm:w-full">
              {modes.map((m) => (
                <button
                  key={m}
                  type="button"
                  role="radio"
                  aria-checked={f.default_mode === m}
                  onClick={() => update({ default_mode: m })}
                  className={`rounded-lg px-3 py-1.5 text-sm transition-colors max-sm:flex-1 max-md:min-h-10 ${
                    f.default_mode === m ? 'bg-tint/[0.08] text-fg' : 'text-zinc-400 hover:text-zinc-200'
                  }`}
                >
                  {t(`theme.${m}`, { ns: 'common' })}
                </button>
              ))}
            </div>
          </div>
        </Card>

        <Card title={t('settings.appearance.branding')}>
          <div className="space-y-4">
            <p className="text-sm text-zinc-400">{t('settings.appearance.brandingHint')}</p>
            <ImageField label={t('settings.appearance.logo')} hint={t('settings.appearance.logoHint')} value={f.logo_url} fallback="/favicon.svg" placeholder="https://example.com/logo.svg" onChange={(v) => update({ logo_url: v })} />
            <ImageField label={t('settings.appearance.favicon')} hint={t('settings.appearance.faviconHint')} value={f.favicon_url} fallback="/favicon.svg" placeholder="https://example.com/favicon.png" onChange={(v) => update({ favicon_url: v })} />
          </div>
        </Card>

        <div className="space-y-3">
          <ErrorText>{a.error}</ErrorText>
          <SuccessText>{saved && t('settings.appearance.saved')}</SuccessText>
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button variant="ghost" disabled={isDefault} onClick={() => update(defaults)}>
              {t('settings.appearance.reset')}
            </Button>
            <Button disabled={!dirty} onClick={() => update(initial)}>
              {t('settings.appearance.discard')}
            </Button>
            <Button variant="primary" busy={a.busy} onClick={() => void save()}>
              {t('ui.save', { ns: 'common' })}
            </Button>
          </div>
        </div>
      </div>

      <div className="space-y-3 xl:sticky xl:top-8">
        <div className="flex items-baseline justify-between gap-3">
          <h2 className="text-sm font-medium text-fg">{t('settings.appearance.preview')}</h2>
          {dirty && <span className="text-xs text-ember-400">{t('settings.appearance.unsaved')}</span>}
        </div>
        <ThemePreview colors={f} mode="dark" logo={f.logo_url} />
        <ThemePreview colors={f} mode="light" logo={f.logo_url} />
      </div>
    </div>
  )
}

function ColorField({ label, hint, value, onChange }: { label: string; hint: string; value: string; onChange: (v: string) => void }) {
  const [text, setText] = useState(value)
  const [last, setLast] = useState(value)
  if (last !== value) {
    // A preset or reset changed the value: show it.
    setLast(value)
    setText(value)
  }
  const valid = hex.test(text)
  return (
    <Field label={label} hint={hint} error={valid ? undefined : '#rrggbb'}>
      <div className="flex items-center gap-2">
        <input
          type="color"
          aria-label={label}
          value={value}
          onChange={(e) => onChange(e.target.value.toLowerCase())}
          className="h-10 w-12 shrink-0 cursor-pointer rounded-xl border border-tint/10 bg-ink-800 p-1 max-md:h-11"
        />
        <Input
          value={text}
          spellCheck={false}
          maxLength={7}
          className="font-mono"
          onChange={(e) => {
            let v = e.target.value.trim()
            if (v && !v.startsWith('#')) v = `#${v}`
            setText(v)
            if (hex.test(v)) onChange(v.toLowerCase())
          }}
        />
      </div>
    </Field>
  )
}

function ImageField({
  label,
  hint,
  value,
  fallback,
  placeholder,
  onChange,
}: {
  label: string
  hint: string
  value: string
  fallback: string
  placeholder: string
  onChange: (v: string) => void
}) {
  const [broken, setBroken] = useState('')
  const src = value.trim() || fallback
  return (
    <Field label={label} hint={hint}>
      <div className="flex items-center gap-2">
        <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-tint/10 bg-ink-800 max-md:size-11">
          {broken !== src && <img src={src} alt="" className="size-6 object-contain" onError={() => setBroken(src)} />}
        </span>
        <Input value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} />
      </div>
    </Field>
  )
}

/** A small mock of the panel in the colors being edited. */
function ThemePreview({ colors, mode, logo }: { colors: ThemeColors; mode: 'dark' | 'light'; logo: string }) {
  const { t } = useTranslation('admin')
  const site = useSite()
  const name = site?.name || t('appName', { ns: 'common' })
  const p = (k: 'title' | 'server' | 'address' | 'memory' | 'primary' | 'secondary' | 'link') => t(`settings.appearance.sample.${k}`)
  return (
    <div
      aria-label={t(`theme.${mode}`, { ns: 'common' })}
      role="img"
      className={`theme-scope ${mode} overflow-hidden rounded-2xl border border-tint/10 bg-ink-900 text-zinc-200 shadow-sm`}
      style={themeVars(colors) as CSSProperties}
    >
      <div className="flex min-h-56" aria-hidden>
        <div className="flex w-32 shrink-0 flex-col gap-1 border-e border-tint/[0.06] bg-ink-950/60 p-2.5 max-sm:hidden">
          <div className="mb-3 flex min-w-0 items-center gap-1.5 px-1 py-1">
            <img src={logo.trim() || '/favicon.svg'} alt="" className="size-5 shrink-0 rounded object-contain" />
            <span className="phoenix-gradient truncate bg-clip-text text-sm font-semibold text-transparent">{name}</span>
          </div>
          <span className="rounded-lg bg-tint/[0.06] px-2 py-1.5 text-xs text-fg shadow-[inset_2px_0_0] shadow-ember-500">{t('nav.dashboard', { ns: 'common' })}</span>
          <span className="rounded-lg px-2 py-1.5 text-xs text-zinc-400">{t('nav.account', { ns: 'common' })}</span>
          <span className="rounded-lg px-2 py-1.5 text-xs text-zinc-400">{t('nav.admin', { ns: 'common' })}</span>
        </div>
        <div className="min-w-0 flex-1 space-y-3 p-4">
          <div className="flex items-center justify-between gap-2">
            <p className="truncate text-base font-semibold text-fg">{p('title')}</p>
            <Badge tone="ember">{t(`theme.${mode}`, { ns: 'common' })}</Badge>
          </div>
          <div className="glass space-y-3 rounded-xl p-3">
            <div className="flex items-center justify-between gap-2">
              <p className="truncate text-sm font-medium text-fg">{p('server')}</p>
              <Badge tone="green">{t('status.online', { ns: 'common' })}</Badge>
            </div>
            <p className="truncate text-xs text-zinc-500">{p('address')}</p>
            <Meter value={62} max={100} label={p('memory')} />
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="phoenix-gradient rounded-lg px-3 py-1.5 text-xs font-medium text-white">{p('primary')}</span>
            <span className="rounded-lg border border-tint/10 bg-tint/[0.04] px-3 py-1.5 text-xs text-zinc-200">{p('secondary')}</span>
            <span className="text-xs text-ember-400">{p('link')}</span>
          </div>
        </div>
      </div>
    </div>
  )
}
