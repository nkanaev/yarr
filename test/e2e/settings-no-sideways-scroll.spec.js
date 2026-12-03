// @ts-check
const { test, expect } = require('@playwright/test')

// The close's gutter (#315) reaches into the dialog body's end padding; the
// body must still never scroll sideways under a trackpad swipe.

for (const [w, h] of [[1400, 900], [390, 844]]) {
  test(`settings: the dialog body doesn't scroll sideways (${w}px)`, async ({ page }) => {
    await page.setViewportSize({ width: w, height: h })
    await page.goto('/')
    await page.waitForFunction(() => window.vm)
    await page.evaluate(() => vm.showSettings('settings'))
    const body = page.locator('.custom-modal .modal-body')
    const box = await body.boundingBox()
    if (!box) throw new Error('no dialog body')
    await page.mouse.move(box.x + box.width / 2, box.y + Math.min(200, box.height / 2))
    await page.mouse.wheel(60, 0)
    await page.waitForTimeout(300)
    expect(await body.evaluate((el) => el.scrollLeft)).toBe(0)
  })
}
