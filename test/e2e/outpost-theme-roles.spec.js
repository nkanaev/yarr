// @ts-check
const { test, expect } = require('@playwright/test')
const fs = require('fs')
const path = require('path')

// The Outpost theme against what Outpost actually serves. fixtures/outpost-themes
// holds its generator's output unedited (theme.go CSS(), one file per preset
// and mode, "default" being the preset's own mode), so these tests fail when
// yarr's reading of the stylesheet drifts from the stylesheet itself.
// outpost-theme.spec.js covers the same ground with a hand-written theme.

// routes stand in for the gateway; a service worker would answer around them
test.use({ serviceWorkers: 'block' })

const FIXTURES = path.join(__dirname, 'fixtures', 'outpost-themes')
const themeCSS = name => fs.readFileSync(path.join(FIXTURES, name + '.css'), 'utf8')

async function behindOutpost(page, css, { pref = 'outpost' } = {}) {
  await page.route('**/.outpost/theme.css', route => route.fulfill({ contentType: 'text/css', body: css }))
  // nothing a test clicks is saved for the next test
  await page.route('**/api/settings', route => route.request().method() === 'GET'
    ? route.continue() : route.fulfill({ status: 200, contentType: 'application/json', body: '{}' }))
  await page.route(/\/(\?.*)?$/, async route => {
    const res = await route.fetch()
    let html = await res.text()
    html = html
      .replace('<link rel="stylesheet" href="./static/stylesheets/base.css">',
        '<link rel="stylesheet" href="/.outpost/theme.css"><link rel="stylesheet" href="./static/stylesheets/base.css">')
      .replace(/data-theme-pref="[^"]*"/, `data-theme-pref="${pref}"`)
      .replace(/"theme_name":"[^"]*"/, `"theme_name":"${pref}"`)
      .replace(/"theme_font":"[^"]*"/, '"theme_font":"serif"')
      .replace(/"theme_font_outpost":"[^"]*"/, '"theme_font_outpost":""')
    const headers = { ...res.headers() }
    delete headers['content-encoding']
    delete headers['content-length']
    await route.fulfill({ response: res, body: html, headers })
  })
}

async function open(page, css, opts) {
  await behindOutpost(page, css, opts)
  await page.goto('/')
  await expect(page.locator('#app')).toBeVisible()
}

// WCAG contrast of two colours as the page resolves them
const contrast = (page, fg, bg) => page.evaluate(([fg, bg]) => {
  const c = document.createElement('canvas').getContext('2d')
  const rgb = s => { c.clearRect(0, 0, 1, 1); c.fillStyle = s; c.fillRect(0, 0, 1, 1); return Array.from(c.getImageData(0, 0, 1, 1).data).slice(0, 3) }
  const lum = ([r, g, b]) => [r, g, b].map(v => v / 255).map(v => v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4))
    .reduce((acc, v, i) => acc + v * [0.2126, 0.7152, 0.0722][i], 0)
  const x = lum(rgb(fg)), y = lum(rgb(bg))
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}, [fg, bg])

const bodyClass = page => page.evaluate(() => document.body.className)

test.describe('scheme', () => {
  test('auto mode on a dark device wears the dark rendition', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'dark' })
    await open(page, themeCSS('paper-default'))
    await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
    expect(await bodyClass(page)).toBe('theme-dark')
    // paper's dark ground, and the meta colour with it
    expect(await page.evaluate(() => getComputedStyle(document.body).backgroundColor)).toBe('rgb(28, 30, 34)')
    expect(await page.locator('meta[name=theme-color]').getAttribute('content')).toBe('#1c1e22')
  })

  test('auto mode on a light device: "light dark" reads as light', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'light' })
    await open(page, themeCSS('paper-default'))
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)).toBe('light dark')
    expect(await bodyClass(page)).toBe('theme-light')

    // and it follows the device when the device changes
    await page.emulateMedia({ colorScheme: 'dark' })
    await expect(page.locator('body')).toHaveClass('theme-dark')
  })

  test('two keywords leave it to the device, before paint and after', async ({ page }) => {
    // Outpost before it set color-scheme in the dark block: the dark tokens
    // applied, but the computed scheme stayed "light dark"
    const css = themeCSS('paper-default').replace(/(@media[^{]*\{\s*:root\s*\{\s*)color-scheme:\s*dark;/, '$1')
    expect(css).not.toEqual(themeCSS('paper-default'))
    await page.emulateMedia({ colorScheme: 'dark' })
    await open(page, css)
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)).toBe('light dark')
    expect(await bodyClass(page)).toBe('theme-dark')
    expect(await page.evaluate(() => outpostTheme())).toBe('dark')
  })

  test('a single keyword is authoritative over the device', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'light' })
    await open(page, themeCSS('terminal-default'))
    expect(await bodyClass(page)).toBe('theme-dark')
    await page.emulateMedia({ colorScheme: 'dark' })
    await open(page, themeCSS('paper-light'))
    expect(await bodyClass(page)).toBe('theme-light')
  })
})

test('the list and the reader sit on the ground, the sidebar on a panel', async ({ page }) => {
  await open(page, themeCSS('paper-light'))
  const bg = sel => page.evaluate(s => getComputedStyle(document.querySelector(s)).backgroundColor, sel)
  expect(await bg('#col-item-list')).toBe('rgb(255, 255, 255)')   // --op-bg
  expect(await bg('body')).toBe('rgb(255, 255, 255)')
  expect(await bg('#col-feed-list')).toBe('rgb(246, 247, 249)')   // --op-surface
})

// The Pencil Floor under every theme Outpost ships: dim text on a hovered row
// clears AA, in both renditions.
for (const [name, scheme] of [
  ['paper-default', 'light'], ['paper-default', 'dark'], ['ledger-default', 'light'], ['ledger-default', 'dark'],
  ['graphite-default', 'dark'], ['graphite-light', 'light'], ['night-default', 'dark'], ['night-light', 'light'],
  ['terminal-default', 'dark'], ['terminal-light', 'light'],
]) {
  test(`pencil floor on a hovered row: ${name}, ${scheme} device`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await open(page, themeCSS(name))
    // the first (empty) list lands before the stand-in rows go in
    await page.waitForFunction(() => vm.loading.items === false)
    await page.evaluate(() => {
      vm.feeds = [{ id: 9001, title: 'Feed', folder_id: null }]
      vm.items = [1, 2, 3].map(i => ({ id: 9100 + i, feed_id: 9001, title: 'Row ' + i, status: 'read', date: new Date().toISOString() }))
    })
    const row = page.locator('.item-row').nth(1)
    await row.hover()
    const hover = await page.evaluate(() => {
      const d = document.createElement('div'); d.style.backgroundColor = 'var(--surface-hover)'; document.body.appendChild(d)
      const c = getComputedStyle(d).backgroundColor; d.remove(); return c
    })
    // once the hover's fade has run
    await expect.poll(() => row.evaluate(el => getComputedStyle(el).backgroundColor)).toBe(hover)
    const dim = await row.evaluate(el => getComputedStyle(el.querySelector('.item-meta')).color)
    expect(await contrast(page, dim, hover)).toBeGreaterThanOrEqual(4.5)
  })
}

for (const [name, scheme] of [['paper-default', 'light'], ['paper-default', 'dark'], ['graphite-default', 'dark']]) {
  test(`fields: the theme's edge at 3:1 on the dialog, no rounder than it: ${name}, ${scheme} device`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await open(page, themeCSS(name))
    await page.evaluate(() => vm.showSettings('settings'))
    const field = page.locator('.settings-panel .form-control').first()
    await expect(field).toBeVisible()
    const m = await field.evaluate(el => {
      const dialog = el.closest('.modal-content')
      return {
        edge: getComputedStyle(el).borderTopColor, fill: getComputedStyle(dialog).backgroundColor,
        r: parseFloat(getComputedStyle(el).borderTopLeftRadius), dr: parseFloat(getComputedStyle(dialog).borderTopLeftRadius),
        opEdge: getComputedStyle(document.documentElement).getPropertyValue('--op-field-edge').trim(),
      }
    })
    expect(await contrast(page, m.edge, m.opEdge)).toBeCloseTo(1, 2)
    expect(await contrast(page, m.edge, m.fill)).toBeGreaterThanOrEqual(3)
    expect(m.r).toBeLessThanOrEqual(m.dr)
  })
}

test('roles: primary is ink, native controls take the accent', async ({ page }) => {
  await open(page, themeCSS('paper-light'))
  const s = await page.evaluate(() => {
    const b = document.createElement('button'); b.className = 'btn btn-primary'; document.body.appendChild(b)
    const out = { fill: getComputedStyle(b).backgroundColor, label: getComputedStyle(b).color, accent: getComputedStyle(document.body).accentColor }
    b.remove(); return out
  })
  expect(s.fill).toBe('rgb(29, 33, 39)')     // --op-text
  expect(s.label).toBe('rgb(255, 255, 255)') // --op-bg
  expect(s.accent).toBe('rgb(42, 100, 207)') // --op-accent
})

test('reading font: the theme face by default, the reader\'s pick still applies', async ({ page }) => {
  await open(page, themeCSS('paper-light'))
  // yarr's own default (theme_font serif) is not what the theme wears
  expect(await page.evaluate(() => [vm.readingFont, vm.readingFontClass['font-serif']])).toEqual(['', false])
  await page.evaluate(() => vm.setReadingFont('serif'))
  expect(await page.evaluate(() => [vm.theme.fontOutpost, vm.theme.font, vm.readingFontClass['font-serif']])).toEqual(['serif', 'serif', true])
  await page.evaluate(() => vm.setReadingFont('monospace'))
  expect(await page.evaluate(() => [vm.theme.fontOutpost, vm.theme.font])).toEqual(['monospace', 'serif'])

  // leaving the theme hands yarr's own setting back, untouched
  await page.evaluate(() => { vm.theme.name = 'light' })
  expect(await page.evaluate(() => [vm.readingFont, vm.readingFontClass['font-serif']])).toEqual(['serif', true])
})

test('settings say where the colours come from', async ({ page }) => {
  await open(page, themeCSS('paper-light'))
  await page.evaluate(() => vm.showSettings('settings'))
  await expect(page.getByText('Matches your Outpost; colours come from its theme.')).toBeVisible()
  await expect(page.getByText('Set by the Outpost theme.', { exact: false })).toBeVisible()
  await page.getByRole('button', { name: 'light', exact: true }).click()
  await expect(page.getByText('Matches your Outpost', { exact: false })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'violet', exact: true })).toBeVisible()
})

test('settings: Outpost chosen but not served says so and lets the filing colour back', async ({ page }) => {
  // a stylesheet with no tokens in it: what the page sees when nothing serves one
  await open(page, '')
  await expect(page.locator('body')).not.toHaveAttribute('data-outpost', '')
  // behind the gateway, where Outpost stays on offer
  await page.evaluate(() => { vm.gateway = true; vm.showSettings('settings') })
  await expect(page.getByText('isn’t reaching this page', { exact: false })).toBeVisible()
  await expect(page.getByRole('button', { name: 'violet', exact: true })).toBeVisible()
  // once left, it can't be chosen again while there is nothing to wear
  await page.getByRole('button', { name: 'light', exact: true }).click()
  await expect(page.getByRole('button', { name: 'outpost', exact: true })).toBeDisabled()
})
