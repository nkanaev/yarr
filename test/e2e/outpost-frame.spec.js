// @ts-check
const { test, expect } = require('@playwright/test')
const fs = require('fs')
const path = require('path')

// Outpost's newer theme tokens (borders, shadows, scrim, focus ring, motion,
// icons) and its frame (the way home to the portal, who is signed in, and
// sign-out). As in the other outpost-theme specs, the suite stands in for the
// gateway: it serves /.outpost/theme.css and /.outpost/frame.json, and hands
// the page what the server renders behind it (the theme link, the 'outpost'
// default and window.app.gateway = true).

test.use({ serviceWorkers: 'block' })

const FIXTURES = path.join(__dirname, 'fixtures', 'outpost-themes')
const night = fs.readFileSync(path.join(FIXTURES, 'night-default.css'), 'utf8')
// a flat theme's newer tokens, as Outpost's night preset sets them
const NEWER = `:root {
  --op-border-width: 1px; --op-shadow-1: none; --op-shadow-2: none;
  --op-overlay: rgb(10 13 17 / 0.72); --op-focus-width: 3px; --op-focus-offset: 1px;
  --op-duration-fast: 90ms; --op-duration: 210ms; --op-ease: linear;
  --op-icon-size: 1.25em; --op-icon-stroke: 1.5; --op-icon-join: miter; --op-icon-cap: square;
}`

const SIGNED_IN = {
  portal: { name: 'Base Camp', url: 'https://outpost.example.ts.net/' },
  app: { name: 'yarr', title: 'yarr' },
  user: { username: 'alice', name: 'Alice Liddell' },
  sign_out: { url: '/.outpost/logout?next=1', method: 'POST' },
}

async function open(page, { css = night, frame, gateway = true } = {}) {
  let frameAsked = 0
  await page.route('**/.outpost/theme.css', route => route.fulfill({ contentType: 'text/css', body: css }))
  await page.route('**/.outpost/frame.json', route => {
    frameAsked++
    return frame === undefined
      ? route.fulfill({ status: 404, body: 'not found' })
      : route.fulfill({ contentType: 'application/json', headers: { 'Cache-Control': 'no-store' }, body: JSON.stringify(frame) })
  })
  await page.route('**/api/settings', route => route.request().method() === 'GET'
    ? route.continue() : route.fulfill({ status: 200, contentType: 'application/json', body: '{}' }))
  await page.route(/\/(\?.*)?$/, async route => {
    const res = await route.fetch()
    let html = await res.text()
    if (gateway) {
      html = html
        .replace('<link rel="stylesheet" href="./static/stylesheets/base.css">',
          '<link rel="stylesheet" href="/.outpost/theme.css"><link rel="stylesheet" href="./static/stylesheets/base.css">')
        .replace(/data-theme-pref="[^"]*"/, 'data-theme-pref="outpost"')
        .replace(/"theme_name":"[^"]*"/, '"theme_name":"outpost"')
        .replace(/window\.app\.gateway\s*=\s*false/, 'window.app.gateway = true')
    }
    const headers = { ...res.headers() }
    delete headers['content-encoding']
    delete headers['content-length']
    await route.fulfill({ response: res, body: html, headers })
  })
  await page.goto('/')
  await expect(page.locator('#app')).toBeVisible()
  await page.waitForFunction(() => window.vm)
  return () => frameAsked
}

// the bar's last control, the menu, ends inside the bar and clear of the
// column's resize handle
const fits = () => {
  const bar = document.querySelector('.view-toolbar').getBoundingClientRect()
  const menu = document.querySelector('.settings-dropdown').getBoundingClientRect()
  return menu.right <= bar.right - 6
}

async function openMenu(page) {
  await page.getByRole('button', { name: 'Menu' }).first().click()
  await expect(page.locator('.settings-dropdown .dropdown-menu')).toBeVisible()
}

test('frame: outside Outpost nothing asks for it and there is no way home', async ({ page }) => {
  const asked = await open(page, { gateway: false, frame: SIGNED_IN })
  await page.waitForTimeout(300)
  expect(asked()).toBe(0)
  await expect(page.locator('.portal-link')).toHaveCount(0)
  await openMenu(page)
  await expect(page.locator('.settings-dropdown form')).toHaveCount(0)
})

test('frame: signed in, the way home leads the bar and the menu names the user', async ({ page }) => {
  await open(page, { frame: SIGNED_IN })
  const home = page.getByRole('link', { name: 'Back to Base Camp' })
  await expect(home).toHaveAttribute('href', 'https://outpost.example.ts.net/')
  await expect(home).toContainText('Base Camp')
  // it comes first in the bar
  expect(await page.evaluate(() => document.querySelector('.view-toolbar').firstElementChild.classList.contains('portal-link'))).toBe(true)
  // and the bar still fits its column
  expect(await page.evaluate(fits)).toBe(true)
  await openMenu(page)
  await expect(page.locator('.dropdown-user')).toHaveText('Signed in as Alice Liddell')
  const form = page.locator('.settings-dropdown form')
  await expect(form).toHaveAttribute('method', 'post')
  await expect(form).toHaveAttribute('action', '/.outpost/logout?next=1')
})

test('frame: a user with no display name shows the username', async ({ page }) => {
  await open(page, { frame: { ...SIGNED_IN, user: { username: 'alice', name: '' } } })
  await openMenu(page)
  await expect(page.locator('.dropdown-user')).toHaveText('Signed in as alice')
})

test('frame: anonymous, the way home but no user and no sign-out', async ({ page }) => {
  await open(page, { frame: { ...SIGNED_IN, user: null, sign_out: null } })
  await expect(page.locator('.portal-link')).toBeVisible()
  await openMenu(page)
  await expect(page.locator('.dropdown-user')).toHaveCount(0)
  await expect(page.locator('.settings-dropdown form')).toHaveCount(0)
})

test('frame: absent, no way home is guessed and sign-out keeps the gateway path', async ({ page }) => {
  const asked = await open(page, {})
  await expect.poll(asked).toBe(1)
  await page.waitForTimeout(200)
  await expect(page.locator('.portal-link')).toHaveCount(0)
  await openMenu(page)
  await expect(page.locator('.settings-dropdown form')).toHaveAttribute('action', '/.outpost/logout')
})

// The view labels' width is the font's. In a sans wider than the one the bar
// was laid out in (the theme's system-ui on Linux) the row ran past the
// column and the menu slid under the article list; here letter-spacing
// stands in for that font, so the check holds whatever fonts are installed.
test('frame: absent, a wide font still leaves the menu in its column', async ({ page }) => {
  await open(page, { css: night + '.view-label { letter-spacing: .25em; }' })
  await expect(page.locator('.view-label').first()).toBeVisible()
  expect(await page.evaluate(() => {
    const col = document.querySelector('#col-feed-list').getBoundingClientRect()
    return document.querySelector('.settings-dropdown').getBoundingClientRect().right <= col.right
  })).toBe(true)
  await openMenu(page)
})

test('frame: an unusable portal URL or a foreign sign-out is ignored', async ({ page }) => {
  await open(page, { frame: { ...SIGNED_IN, portal: { name: 'x', url: 'javascript:alert(1)' } } })
  await page.waitForTimeout(300)
  await expect(page.locator('.portal-link')).toHaveCount(0)
  await page.unrouteAll({ behavior: 'ignoreErrors' })
  await open(page, { frame: { ...SIGNED_IN, sign_out: { url: 'https://elsewhere.example/logout', method: 'POST' } } })
  await expect(page.locator('.portal-link')).toBeVisible()
  await openMenu(page)
  await expect(page.locator('.settings-dropdown form')).toHaveCount(0)
})

test('frame: on a phone the way home and the name share the bar, the rest folds into the menu', async ({ browser }) => {
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, serviceWorkers: 'block' })
  const page = await ctx.newPage()
  await open(page, { frame: SIGNED_IN })
  await page.evaluate(() => { vm.feedSelected = null })
  await expect(page.locator('.portal-link')).toBeVisible()
  await expect(page.locator('.view-toolbar .wordmark')).toBeVisible()
  const box = await page.locator('.portal-link').boundingBox()
  expect(box && Math.round(box.height)).toBeGreaterThanOrEqual(44)
  expect(await page.evaluate(fits)).toBe(true)
  await ctx.close()
})

// What the newer roles compute to on a menu, the dialog scrim, a toolbar
// control and an icon.
const look = page => page.evaluate(async () => {
  document.querySelector('.settings-dropdown .dropdown-toggle').click()
  await new Promise(r => setTimeout(r, 50))
  const menu = getComputedStyle(document.querySelector('.settings-dropdown .dropdown-menu'))
  const item = document.querySelector('.view-toolbar .toolbar-item:not(.portal-link)')
  const svg = getComputedStyle(document.querySelector('.settings-dropdown .dropdown-toggle .icon > svg'))
  const btn = document.createElement('button')
  btn.className = 'btn btn-default'
  btn.textContent = 'x'
  document.body.appendChild(btn)
  const out = {
    menuShadow: menu.boxShadow, menuEdge: menu.borderTopColor, menuEdgeWidth: menu.borderTopWidth,
    hover: [getComputedStyle(item).transitionDuration.split(',')[0].trim(), getComputedStyle(item).transitionTimingFunction.split(',')[0].trim()],
    icon: [svg.width, svg.strokeWidth, svg.strokeLinejoin, svg.strokeLinecap],
  }
  document.querySelector('.settings-dropdown .dropdown-toggle').click()
  vm.openPalette()
  await new Promise(r => setTimeout(r, 50))
  out.scrim = getComputedStyle(document.querySelector('.custom-modal')).backgroundColor
  vm.closePalette()
  return out
})

test('newer tokens: a flat theme\'s menu stands off on its rim, and motion, scrim and icons follow it', async ({ page }) => {
  await open(page, { css: night + NEWER })
  await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
  const rule = await page.evaluate(() => { const s = document.createElement('span'); s.style.color = 'var(--op-rule)'; document.body.appendChild(s); return getComputedStyle(s).color })
  const got = await look(page)
  expect(got.menuShadow).toBe('none')
  expect(got.menuEdge).toBe(rule)
  expect(got.menuEdgeWidth).toBe('1px')
  expect(got.hover).toEqual(['0.09s', 'linear'])
  expect(got.icon[1]).toBe('1.5px')
  expect(got.icon.slice(2)).toEqual(['miter', 'square'])
  expect(got.scrim).toBe('rgba(10, 13, 17, 0.72)')
})

test('newer tokens: a toolbar control\'s focus ring takes the theme\'s width and fits the bar', async ({ page }) => {
  await open(page, { css: night + NEWER })
  await page.locator('.view-toolbar .toolbar-item').first().focus()
  await page.keyboard.press('Tab')
  await page.keyboard.press('Shift+Tab')
  const ring = await page.evaluate(() => {
    const el = document.activeElement, cs = getComputedStyle(el)
    return { width: cs.outlineWidth, offset: parseFloat(cs.outlineOffset) }
  })
  expect(ring.width).toBe('3px')
  expect(ring.offset).toBeLessThanOrEqual(1)
})

test('newer tokens: a theme without them leaves yarr\'s own', async ({ page }) => {
  await open(page, { css: night })
  await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
  const got = await look(page)
  expect(got.hover).toEqual(['0.12s', 'ease'])
  expect(got.icon).toEqual(['15px', '2px', 'round', 'round'])
  expect(got.menuEdgeWidth).toBe('1px')
})

test('reduced motion: keyboard scrolling in the reader jumps instead of gliding', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  expect(await page.evaluate(() => scrollBehavior())).toBe('auto')
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  expect(await page.evaluate(() => scrollBehavior())).toBe('smooth')
})
