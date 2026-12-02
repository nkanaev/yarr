// @ts-check
const { test, expect } = require('@playwright/test')

// #314: in triage a plain toast docks in the action line, where the swipe
// undo sits, so it never covers Star or Listen.

async function openTriage(page) {
  await page.setViewportSize({ width: 1400, height: 900 })
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    var list = [1, 2, 3].map(function (n) {
      return { id: 870000 + n, feed_id: 1, title: 'Dock ' + n, status: 'unread', link: 'https://example.com/' + n, content: '<p>body</p>', date: new Date().toISOString() }
    })
    api.items.list = function () { return Promise.resolve({ list: list, has_more: false }) }
    api.items.update = function () { return Promise.resolve() }
    api.settings.update = function () { return Promise.resolve() }
    vm.filterSelected = 'triage'
  })
  await expect.poll(() => page.evaluate(() => vm.cardItems.length)).toBe(3)
}

function overlaps(a, b) {
  return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height
}

test('triage: a plain toast sits in the action line, clear of Star', async ({ page }) => {
  await openTriage(page)
  await page.evaluate(() => vm.showToast('Nothing to read aloud on this card', 5000))
  const toast = page.locator('.card-action-row .app-toast-docked')
  await expect(toast).toHaveText('Nothing to read aloud on this card')
  await expect(page.locator('.app-toast')).toHaveCount(1)
  const star = await page.locator('.card-star-btn').boundingBox()
  const box = await toast.boundingBox()
  expect(overlaps(box, star)).toBe(false)
  await expect(page.locator('[role="status"][aria-live="polite"]').first()).toHaveText('Nothing to read aloud on this card')
})

test('triage: a toast over a waiting undo hides it, then the undo comes back', async ({ page }) => {
  await openTriage(page)
  await page.keyboard.press('ArrowLeft')
  await expect(page.locator('.card-action-row .card-undo-toast')).toBeVisible()
  await page.evaluate(() => vm.showToast('Saved', 400))
  await expect(page.locator('.card-action-row .app-toast-docked')).toHaveText('Saved')
  await expect(page.locator('.card-undo-btn')).toHaveCount(0)
  await expect(page.locator('.card-undo-btn')).toBeVisible()
})

test('triage: over Settings a toast still floats above the dialog', async ({ page }) => {
  await openTriage(page)
  await page.evaluate(() => vm.showSettings('settings'))
  await page.evaluate(() => vm.showToast('Couldn’t save', 5000))
  await expect(page.locator('.app-toast')).toHaveText('Couldn’t save')
  await expect(page.locator('.app-toast-docked')).toHaveCount(0)
})
