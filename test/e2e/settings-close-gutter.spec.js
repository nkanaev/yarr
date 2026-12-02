// @ts-check
const { test, expect } = require('@playwright/test')

// #315: the Settings close keeps a gutter of its own, so nothing scrolling
// under it is covered; links in Settings' running text are underlined.

function overlaps(a, b) {
  return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height
}

for (const [w, h] of [[1400, 900], [390, 844]]) {
  test(`settings: the close covers no field or text while scrolled (${w}px)`, async ({ page }) => {
    await page.setViewportSize({ width: w, height: h })
    await page.goto('/')
    await page.waitForFunction(() => window.vm)
    await page.evaluate(() => vm.showSettings('settings'))
    const body = page.locator('.custom-modal .modal-body')
    const close = page.getByRole('button', { name: 'Close' })
    for (const top of [300, 900, 1500]) {
      await body.evaluate((el, t) => { el.scrollTop = t }, top)
      const c = await close.boundingBox()
      const hits = await page.evaluate((c) => {
        var els = document.querySelectorAll('.custom-modal .modal-body :is(input, select, textarea, p, .settings-label, .btn):not(.modal-close)')
        return Array.prototype.filter.call(els, function (el) {
          var r = el.getBoundingClientRect()
          return r.width && r.height && r.left < c.x + c.width && c.x < r.right && r.top < c.y + c.height && c.y < r.bottom
        }).map(function (el) { return el.outerHTML.slice(0, 80) })
      }, c)
      expect(hits).toEqual([])
    }
  })
}

test('settings: the Instapaper help link is underlined', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => vm.showSettings('settings'))
  const link = page.getByRole('link', { name: 'Instapaper developer applications' })
  expect(await link.evaluate((el) => getComputedStyle(el).textDecorationLine)).toBe('underline')
})
