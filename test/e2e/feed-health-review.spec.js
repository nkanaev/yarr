// @ts-check
const { test, expect } = require('@playwright/test')

// Review fixes to Settings > Feed health: a refused rule isn't reported as
// made, and a stale failed load can't cover a newer report.

test('feed health: auto-read says so when the server makes no rule', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    vm.filters = []
    api.filters.create = function () { return Promise.resolve({ error: 'Filter needs an action, and a keyword or a feed.' }) }
    vm.feedHealthAutoRead({ id: 9, title: 'Firehose' })
  })
  await expect(page.locator('.app-toast')).toContainText('Couldn’t add the rule for “Firehose”')
  expect(await page.evaluate(() => vm.filters.length)).toBe(0)
})

test('feed health: an older look-back failing late leaves the newer report alone', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    var rejectOld
    api.feeds.health = function (days) {
      if (days === 30) return new Promise(function (_, reject) { rejectOld = reject })
      return Promise.resolve([])
    }
    window.__rejectOld = function () { rejectOld(new Error('offline')) }
    vm.feedHealthFailed = false
    vm.feedHealthDays = 30
    vm.loadFeedHealth()
    vm.feedHealthDays = 60
    return vm.loadFeedHealth()
  })
  await page.evaluate(() => { window.__rejectOld() })
  await page.waitForTimeout(50)
  expect(await page.evaluate(() => ({ failed: vm.feedHealthFailed, report: Array.isArray(vm.feedHealth) }))).toEqual({ failed: false, report: true })
})
