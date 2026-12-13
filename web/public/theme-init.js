// Picks light or dark before the first paint (see src/lib/theme.ts). It is a
// file, not an inline script, so the Content-Security-Policy can forbid those.
;(function () {
  try {
    var d = document.documentElement
    var m = localStorage.getItem('phoenix-theme')
    if (m !== 'light' && m !== 'dark' && m !== 'system') {
      var meta = document.querySelector('meta[name="phoenix-default-theme"]')
      m = (meta && meta.content) || 'dark'
    }
    var light = m === 'light' || (m === 'system' && matchMedia('(prefers-color-scheme: light)').matches)
    d.classList.toggle('light', light)
    d.classList.toggle('dark', !light)
  } catch (e) {}
})()
