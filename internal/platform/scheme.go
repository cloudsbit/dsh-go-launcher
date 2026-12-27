package platform

import "strings"

// SchemeReport is what the launcher's document-start script logs to the page
// console once the page resolved its colour scheme, and whenever it changes:
// this prefix, then "dark" or "light". The launcher has no other way from a
// page it does not serve back to Go that needs no bound service.
const SchemeReport = "[DSH-launcher] titlebar theme "

// TitleBarThemeScript runs at document-start in the page and mirrors the web
// app's resolved colour scheme into the native window frame. DSH owns the
// palette (`body[data-ds-dark-theme]`, published from the Host-backed
// preference) and publishes the preference on `html[data-ds-theme-source]`,
// so the launcher follows the page instead of guessing from the OS. Before
// the boot script has run, the renderer's `prefers-color-scheme` (which
// WebView2 derives from the Windows app theme) is the best available answer.
//
// The page is DSH's, not the launcher's own, so the script reports through
// the page console, which Page.OnConsoleMessage delivers to Go: the other
// way from a page to Go is a bound service, which links mygo's TypeScript
// client generator. Nothing else the page logs is kept, as its console may
// hold the launch token.
const TitleBarThemeScript = `(() => {
  const DARK = 'data-ds-dark-theme'
  const SOURCE = 'data-ds-theme-source'
  const media = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : undefined
  let last
  const current = () => {
    const body = document.body
    if (body && body.hasAttribute(DARK)) return true
    const root = document.documentElement
    if (root) {
      const source = root.getAttribute(SOURCE)
      if (source === 'dark') return true
      if (source === 'light') return false
    }
    return media !== undefined && media.matches
  }
  const sync = () => {
    const dark = current()
    if (dark === last) return
    last = dark
    console.info("` + SchemeReport + `" + (dark ? 'dark' : 'light'))
  }
  new MutationObserver(sync).observe(document, {
    attributes: true,
    attributeFilter: [DARK, SOURCE],
    childList: true,
    subtree: true,
  })
  if (media !== undefined && typeof media.addEventListener === 'function') {
    media.addEventListener('change', sync)
  }
  sync()
})()`

// ParseSchemeReport reads a console message of the page: the scheme it
// reports, and whether it was one of the script's.
func ParseSchemeReport(text string) (dark, ok bool) {
	s, _ := strings.CutPrefix(text, SchemeReport)
	switch strings.TrimSpace(s) {
	case "dark":
		return true, true
	case "light":
		return false, true
	}
	return false, false
}

// SplitMessage divides the text of an error dialog into its caption, the
// first line, and the detail under it.
func SplitMessage(message string) (caption, detail string) {
	if i := strings.Index(message, "\n"); i >= 0 {
		return strings.TrimRight(message[:i], " \n"), strings.TrimLeft(message[i:], "\n")
	}
	return message, ""
}
