// @ts-check
const { test, expect } = require('@playwright/test')

// The Outpost theme. The suite runs without Outpost's gateway, so these tests
// stand in for it: they serve a /.outpost/theme.css of their own and hand the
// page the link and the saved 'outpost' choice the server renders behind it.

const THEME_CSS = `
:root { color-scheme: light; --op-bg: #fbf7ee; --op-surface: #fffdf8; --op-surface-raised: #f3ede0;
  --op-rule: #e4dccb; --op-text: #2a2418; --op-text-press: #000000; --op-text-dim: #6b604c;
  --op-field-edge: #b9ad94; --op-accent: #1f6f5c; --op-on-accent: #ffffff; --op-focus: #c2410c;
  --op-focus-core: #fdba74; --op-danger: #b91c1c; --op-danger-plate: #b91c1c; --op-on-danger: #ffffff;
  --op-danger-ink: #a11b1b; --op-ok: #166534; --op-warn: #92400e;
  --op-font-sans: Georgia, serif; --op-font-mono: Menlo, monospace; --op-radius: 10px; --op-radius-pill: 999px; }
@media (prefers-color-scheme: dark) {
  :root { color-scheme: dark; --op-bg: #17140f; --op-surface: #1f1b15; --op-text: #efe7d6; --op-focus: #fb923c; }
}`

async function behindOutpost(page, { serveTheme = true, pref = 'outpost' } = {}) {
  await page.route('**/.outpost/theme.css', route =>
    serveTheme ? route.fulfill({ contentType: 'text/css', body: THEME_CSS }) : route.fulfill({ status: 404, body: '' }))
  await page.route(/\/(\?.*)?$/, async route => {
    const res = await route.fetch()
    let html = await res.text()
    html = html
      .replace('<link rel="stylesheet" href="./static/stylesheets/base.css">',
        '<link rel="stylesheet" href="/.outpost/theme.css"><link rel="stylesheet" href="./static/stylesheets/base.css">')
      .replace(/data-theme-pref="[^"]*"/, `data-theme-pref="${pref}"`)
      .replace(/"theme_name":"[^"]*"/, `"theme_name":"${pref}"`)
    const headers = { ...res.headers() }
    delete headers['content-encoding']
    delete headers['content-length']
    await route.fulfill({ response: res, body: html, headers })
  })
}

const style = (page, sel, prop) => page.evaluate(([s, p]) => {
  const el = document.querySelector(s)
  return p.startsWith('--') ? getComputedStyle(el).getPropertyValue(p).trim() : getComputedStyle(el)[p]
}, [sel, prop])

test('outpost theme: the page wears the served tokens, light and dark', async ({ page }) => {
  await behindOutpost(page)
  await page.goto('/')
  await expect(page.locator('#app')).toBeVisible()
  const body = page.locator('body')
  await expect(body).toHaveAttribute('data-outpost', '')
  await expect(body).toHaveClass(/theme-light/)
  expect(await style(page, 'body', 'backgroundColor')).toBe('rgb(251, 247, 238)')
  expect(await style(page, 'body', '--accent')).toBe('#1f6f5c')
  // one lamp: focus is the theme's focus, not its accent
  expect(await style(page, 'body', '--focus-ring')).toBe('#c2410c')
  expect(await style(page, 'body', '--status-error')).toBe('#a11b1b')
  expect(await page.locator('meta[name=theme-color]').getAttribute('content')).toBe('#fbf7ee')

  // the theme's auto mode follows the device, and yarr's scheme follows it
  await page.emulateMedia({ colorScheme: 'dark' })
  await expect(body).toHaveClass(/theme-dark/)
  expect(await style(page, 'body', 'backgroundColor')).toBe('rgb(23, 20, 15)')
})

test('outpost theme: offered in Settings, and the filing colour steps aside', async ({ page }) => {
  await behindOutpost(page)
  await page.goto('/')
  await page.evaluate(() => { api.settings.update = function () { return Promise.resolve() } })
  await page.getByRole('button', { name: 'Menu' }).click()
  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  await expect(page.getByRole('button', { name: 'outpost', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('button', { name: 'violet', exact: true })).toHaveCount(0)

  // leaving it restores yarr's own palette
  await page.getByRole('button', { name: 'light', exact: true }).click()
  await expect(page.locator('body')).not.toHaveAttribute('data-outpost', '')
  expect(await style(page, 'body', 'backgroundColor')).toBe('rgb(246, 247, 245)')
  await expect(page.getByRole('button', { name: 'violet', exact: true })).toBeVisible()
})

test('outpost theme: with no theme served, yarr keeps its own palette', async ({ page }) => {
  await behindOutpost(page, { serveTheme: false })
  await page.goto('/')
  await expect(page.locator('#app')).toBeVisible()
  await expect(page.locator('body')).not.toHaveAttribute('data-outpost', '')
  await expect(page.locator('body')).toHaveClass(/theme-light/)
  expect(await style(page, 'body', 'backgroundColor')).toBe('rgb(246, 247, 245)')
})
