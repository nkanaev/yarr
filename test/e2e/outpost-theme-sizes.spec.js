// @ts-check
const { test, expect } = require('@playwright/test')

// The Outpost theme's sizes. As in outpost-theme.spec.js, the suite stands in
// for the gateway: it serves a /.outpost/theme.css and hands the page the link
// and the saved 'outpost' choice the server renders behind it.

const COLOURS = `--op-bg: #ffffff; --op-surface: #f6f6f4; --op-surface-raised: #efefec; --op-rule: #e2e2de;
  --op-text: #1b1b1b; --op-text-press: #000000; --op-text-dim: #5f5f5f; --op-field-edge: #8a8a86;
  --op-accent: #1f5fbf; --op-on-accent: #ffffff; --op-focus: #b5760a; --op-focus-core: #f2c46d;
  --op-danger: #b42318; --op-danger-plate: #b42318; --op-on-danger: #ffffff; --op-danger-ink: #a11b1b;
  --op-ok: #166534; --op-warn: #92400e; --op-font-sans: system-ui, sans-serif; --op-font-mono: monospace;
  --op-radius: 6px; --op-radius-pill: 999px;`
const COMPACT = `--op-text-base: 0.875rem; --op-text-sm: 0.75rem; --op-text-lg: 1rem; --op-text-xl: 1.1875rem;
  --op-text-2xl: 1.3125rem; --op-text-ratio: 1.15; --op-leading: 1.4; --op-weight-strong: 600;
  --op-space: 0.375rem; --op-control-height: 2rem; --op-density: compact;`
const COMFORTABLE = `--op-text-base: 1rem; --op-text-sm: 0.8125rem; --op-text-lg: 1.1875rem; --op-text-xl: 1.4375rem;
  --op-text-2xl: 1.75rem; --op-text-ratio: 1.2; --op-leading: 1.4; --op-weight-strong: 650;
  --op-space: 0.5rem; --op-control-height: 2.75rem; --op-density: comfortable;`

async function behindOutpost(page, tokens) {
  await page.route('**/.outpost/theme.css', route =>
    route.fulfill({ contentType: 'text/css', body: `:root { color-scheme: light; ${tokens} }` }))
  await page.route(/\/(\?.*)?$/, async route => {
    const res = await route.fetch()
    const html = (await res.text())
      .replace('<link rel="stylesheet" href="./static/stylesheets/base.css">',
        '<link rel="stylesheet" href="/.outpost/theme.css"><link rel="stylesheet" href="./static/stylesheets/base.css">')
      .replace(/data-theme-pref="[^"]*"/, 'data-theme-pref="outpost"')
      .replace(/"theme_name":"[^"]*"/, '"theme_name":"outpost"')
    const headers = { ...res.headers() }
    delete headers['content-encoding']
    delete headers['content-length']
    await route.fulfill({ response: res, body: html, headers })
  })
}

const sizes = page => page.evaluate(() => {
  const px = (el, p) => el ? getComputedStyle(el)[p] : null
  return {
    root: px(document.documentElement, 'fontSize'),
    body: px(document.body, 'fontSize'),
    leading: px(document.body, 'lineHeight'),
    toolbar: px(document.querySelector('.toolbar'), 'height'),
  }
})

test('outpost theme sizes: compact sets the type, leading and toolbar', async ({ page }) => {
  await behindOutpost(page, COLOURS + COMPACT)
  await page.goto('/')
  await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
  // the viewer's own default (16px) is the rem again, so 0.875rem is 14px
  expect(await sizes(page)).toEqual({ root: '16px', body: '14px', leading: '19.6px', toolbar: '35px' })
})

test('outpost theme sizes: comfortable controls are 44px tall', async ({ page }) => {
  await behindOutpost(page, COLOURS + COMFORTABLE)
  await page.goto('/')
  await page.evaluate(() => { api.settings.update = function () { return Promise.resolve() } })
  expect((await sizes(page)).body).toBe('16px')
  await page.getByRole('button', { name: 'Menu' }).click()
  await page.getByRole('button', { name: 'Settings', exact: true }).click()
  const box = await page.getByRole('button', { name: 'outpost', exact: true }).boundingBox()
  expect(box && Math.round(box.height)).toBe(44)
})

test('outpost theme sizes: a theme without sizes leaves yarr its own', async ({ page }) => {
  await behindOutpost(page, COLOURS)
  await page.goto('/')
  await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
  expect(await sizes(page)).toEqual({ root: '15px', body: '15px', leading: '22.5px', toolbar: '30px' })
})

test('outpost theme sizes: yarr\'s own theme keeps yarr\'s sizes', async ({ page }) => {
  await page.goto('/')
  await expect(page.locator('#app')).toBeVisible()
  expect(await sizes(page)).toEqual({ root: '15px', body: '15px', leading: '22.5px', toolbar: '30px' })
})

// On a wide touch screen (a tablet in landscape, past the phone layout's
// fixed 3rem toolbar) a compact theme's controls are raised to 44px, so the
// toolbar has to grow with them rather than clip them at the theme's 32px.
test.describe('wide touch screen', () => {
  test.use({ hasTouch: true, viewport: { width: 1280, height: 800 } })
  test('outpost theme sizes: compact toolbar holds its 44px touch controls', async ({ page }) => {
    await behindOutpost(page, COLOURS + COMPACT)
    await page.goto('/')
    await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
    expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches)).toBe(true)
    const fit = await page.evaluate(() => {
      const item = [...document.querySelectorAll('.toolbar .toolbar-item')]
        .find(el => el.getBoundingClientRect().height > 0)
      const bar = item.closest('.toolbar')
      return { bar: bar.getBoundingClientRect().height, item: item.getBoundingClientRect().height }
    })
    expect(fit.item).toBe(44)
    expect(fit.bar).toBeGreaterThanOrEqual(fit.item)
  })
})
