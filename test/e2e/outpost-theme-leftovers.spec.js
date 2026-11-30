// @ts-check
const { test, expect } = require('@playwright/test')
const fs = require('fs')
const path = require('path')

// The last of yarr's own colours that sat under the Outpost theme: the
// offline strip, the key caps, the Instapaper pill and the sync chip's focus.
// Each follows the theme's tokens when it is on, and is yarr's own when not.

test.use({ serviceWorkers: 'block' })

const FIXTURES = path.join(__dirname, 'fixtures', 'outpost-themes')
const themeCSS = name => fs.readFileSync(path.join(FIXTURES, name + '.css'), 'utf8')

async function open(page, css, pref) {
  await page.route('**/.outpost/theme.css', route => route.fulfill({ contentType: 'text/css', body: css }))
  await page.route('**/api/settings', route => route.request().method() === 'GET'
    ? route.continue() : route.fulfill({ status: 200, contentType: 'application/json', body: '{}' }))
  await page.route(/\/(\?.*)?$/, async route => {
    const res = await route.fetch()
    const html = (await res.text())
      .replace('<link rel="stylesheet" href="./static/stylesheets/base.css">',
        '<link rel="stylesheet" href="/.outpost/theme.css"><link rel="stylesheet" href="./static/stylesheets/base.css">')
      .replace(/data-theme-pref="[^"]*"/, `data-theme-pref="${pref}"`)
      .replace(/"theme_name":"[^"]*"/, `"theme_name":"${pref}"`)
    const headers = { ...res.headers() }
    delete headers['content-encoding']
    delete headers['content-length']
    await route.fulfill({ response: res, body: html, headers })
  })
  await page.goto('/')
  await expect(page.locator('#app')).toBeVisible()
}

// What each leftover computes to, beside the tokens it should follow.
const sample = page => page.evaluate(() => {
  const add = html => {
    const d = document.createElement('div')
    d.innerHTML = html
    const el = d.firstElementChild
    document.body.appendChild(el)
    return el
  }
  const token = name => {
    const el = add('<span></span>')
    el.style.color = `var(${name})`
    const v = getComputedStyle(el).color
    el.remove()
    return v
  }
  const cs = el => getComputedStyle(el)
  const banner = cs(add('<div class="offline-banner visible">offline</div>'))
  const kbd = cs(add('<kbd>k</kbd>'))
  const pill = cs(add('<div class="card-action-pill action-instapaper visible">Instapaper</div>'))
  const btn = add('<div class="sync-chip"><button class="sync-chip-btn">sync</button></div>').querySelector('button')
  btn.focus()
  return {
    banner: [banner.backgroundColor, banner.color],
    kbd: [kbd.backgroundColor, kbd.color, kbd.borderTopLeftRadius],
    pill: [pill.backgroundColor, pill.color],
    focus: cs(btn).outlineColor,
    tokens: {
      warn: token('--op-warn'), bg: token('--op-bg'), raised: token('--op-surface-raised'),
      text: token('--op-text'), accent: token('--op-accent'), onAccent: token('--op-on-accent'),
      focus: token('--op-focus'),
      radius: getComputedStyle(document.documentElement).getPropertyValue('--op-radius').trim(),
    },
  }
})

for (const preset of ['night-default', 'paper-light', 'terminal-default']) {
  test(`${preset}: the leftovers take the theme's tokens`, async ({ page }) => {
    await open(page, themeCSS(preset), 'outpost')
    await expect(page.locator('body')).toHaveAttribute('data-outpost', '')
    await page.keyboard.press('Tab') // so a scripted focus shows as focus-visible
    const s = await sample(page)
    const t = s.tokens
    expect(s.banner).toEqual([t.warn, t.bg])
    expect(s.kbd).toEqual([t.raised, t.text, t.radius])
    expect(s.pill).toEqual([t.accent, t.onAccent])
    expect(s.focus).toBe(t.focus)
  })
}

test('without the Outpost theme the leftovers are yarr\'s own', async ({ page }) => {
  await open(page, themeCSS('night-default'), 'light')
  await expect(page.locator('body')).not.toHaveAttribute('data-outpost', '')
  await page.keyboard.press('Tab')
  const s = await sample(page)
  expect(s.banner).toEqual(['rgb(180, 83, 9)', 'rgb(255, 255, 255)'])
  expect(s.kbd.slice(0, 1)).toEqual(['rgba(0, 0, 0, 0)'])
  expect(s.pill).toEqual(['rgb(255, 102, 0)', 'rgb(17, 18, 20)'])
  expect(s.focus).toBe('rgb(255, 255, 255)')
})
