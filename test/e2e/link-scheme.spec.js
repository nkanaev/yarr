// @ts-check
const { test, expect } = require('@playwright/test')

// #313: a feed's javascript: link never reaches an href or window.open.

test('links: safeLink keeps http, https and mailto, drops script schemes', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  const got = await page.evaluate(() => [
    'https://a.example/p', 'http://a.example/p', 'mailto:x@a.example', '/p',
    'javascript:alert(1)', ' JavaScript:alert(1)', 'java\tscript:alert(1)', 'data:text/html,x', '',
  ].map(safeLink))
  expect(got).toEqual(['https://a.example/p', 'http://a.example/p', 'mailto:x@a.example', '/p', '', '', '', '', ''])
})

test('links: the row menu leaves out a javascript: website link', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    api.feeds.list = function () { return Promise.resolve([{ id: 1, title: 'Feed A', folder_id: null, link: 'javascript:alert(1)', feed_link: 'https://a.example/rss' }]) }
    api.settings.update = function () { return Promise.resolve() }
    vm.filterSelected = ''
    return vm.refreshFeeds()
  })
  await page.getByRole('button', { name: 'Feed actions for Feed A' }).click()
  await expect(page.getByRole('menuitem', { name: 'Feed link' })).toHaveAttribute('href', 'https://a.example/rss')
  await expect(page.getByRole('menuitem', { name: 'Website' })).toHaveCount(0)
})

test('links: o and Open original do nothing for a javascript: article link', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  const opened = await page.evaluate(() => {
    var calls = []
    window.open = function (u) { calls.push(u) }
    vm.itemSelectedDetails = { id: 1, link: 'javascript:alert(1)' }
    shortcutFunctions.openItemLink()
    vm.cardOpenOriginal.call({ currentCard: { id: 2, link: 'javascript:alert(2)' }, noteOpened: function () {} })
    return calls
  })
  expect(opened).toEqual([])
})
