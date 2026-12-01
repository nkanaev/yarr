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
    vm.runFeedUndoCommit()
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

// Critique pass 1: Feed health stays put while you clean up, and says why a
// feed is broken in plain words.
async function openHealth(page) {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    var now = Date.now()
    app.settings.feed_health_since = Math.floor((now - 30 * 86400000) / 1000)
    var feeds = [
      { id: 1, title: 'Gone Blog', folder_id: null, link: '', feed_link: 'https://gone.example/rss' },
      { id: 2, title: 'Dead Feed', folder_id: null, link: '', feed_link: 'https://dead.example/rss' },
      { id: 3, title: 'Firehose', folder_id: null, link: '', feed_link: 'https://f.example/rss' },
    ]
    api.feeds.list = function () { return Promise.resolve(feeds) }
    api.feeds.health = function () {
      var recent = new Date(now).toISOString()
      return Promise.resolve([
        { feed_id: 1, arrived: 0, unread: 0, engaged: 0, last_arrived: recent, error: 'Get "https://gone.example/rss": dial tcp: lookup gone.example: no such host' },
        { feed_id: 2, arrived: 0, unread: 0, engaged: 0, last_arrived: recent, error: '404 Not Found' },
        { feed_id: 3, arrived: 41, unread: 0, engaged: 0, last_arrived: recent },
      ])
    }
    api.filters.list = function () { return Promise.resolve([]) }
    api.settings.update = function () { return Promise.resolve() }
    vm.filters = []
    return vm.refreshFeeds()
  })
  await page.evaluate(() => vm.showSettings('settings'))
  return page.locator('#col-settings-feed-health')
}

test('feed health: unsubscribe keeps Settings open and moves to the next feed', async ({ page }) => {
  const section = await openHealth(page)
  await section.getByRole('button', { name: 'Unsubscribe from Gone Blog' }).click()
  await expect(page.locator('.custom-modal')).toBeVisible()
  await expect(section).not.toContainText('Gone Blog')
  // Broken sorts by title (Dead Feed, Gone Blog), then Skipped: Firehose is next
  await expect(page.locator('.health-feed[data-feed-id="3"]')).toBeFocused()
  await expect(page.locator('.app-toast')).toContainText('Unsubscribed from “Gone Blog”')
})

test('feed health: a transport error reads in plain words, the raw one on hover', async ({ page }) => {
  const section = await openHealth(page)
  const reasons = section.locator('.health-group').first().locator('.health-reason')
  await expect(reasons).toHaveText(['404 Not Found', 'Site not found: its address doesn’t resolve'])
  await expect(reasons.last()).toHaveAttribute('title', /no such host/)
  await expect(section.getByRole('button', { name: 'Change link for Gone Blog' })).toBeVisible()
  await expect(section.getByRole('button', { name: /^Change link for / })).toHaveCount(2)
  await expect(section.locator('.health-group-title').first()).toHaveAttribute('aria-label', 'Broken, 2 feeds')
  // the look-back window sits with Skipped, the only group it changes
  await expect(section.locator('.health-group').last().getByRole('group', { name: 'Skipped looks back' })).toBeVisible()
})

test('feed health: the palette opens Settings at Feed health', async ({ page }) => {
  await openHealth(page)
  await page.evaluate(() => vm.settings = '')
  await page.evaluate(() => vm.showFeedHealth())
  await expect(page.locator('#set-feed-health')).toBeFocused()
  await expect(page.locator('#set-feed-health')).toHaveAttribute('role', 'heading')
  expect(await page.evaluate(() => vm.paletteCommands().some(c => c.label === 'Feed health'))).toBe(true)
})

// Critique pass 2: the toast's u keycap works over Settings, and a failed
// check offers the same Retry the article list does.
test('feed health: u undoes an unsubscribe without leaving Settings', async ({ page }) => {
  const section = await openHealth(page)
  await section.getByRole('button', { name: 'Unsubscribe from Gone Blog' }).click()
  await expect(section).not.toContainText('Gone Blog')
  let deleted = 0
  await page.exposeFunction('__deleted', () => { deleted++ })
  await page.evaluate(() => { api.feeds.delete = function () { window.__deleted(); return Promise.resolve() } })
  await page.keyboard.press('u')
  await expect(page.locator('.custom-modal')).toBeVisible()
  await expect(page.locator('.app-toast')).toHaveCount(0)
  expect(await page.evaluate(() => vm.feedUndo)).toBeNull()
  expect(deleted).toBe(0)
})

test('feed health: a failed check offers Retry', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    var calls = 0
    api.feeds.health = function () { calls++; return calls === 1 ? Promise.reject(new Error('offline')) : Promise.resolve([]) }
    return vm.showSettings('settings')
  })
  const section = page.locator('#col-settings-feed-health')
  await expect(section.getByRole('alert')).toContainText('Couldn’t check your feeds.')
  await section.getByRole('button', { name: 'Retry' }).click()
  await expect(page.locator('.custom-modal')).toBeVisible()
  // a fresh e2e DB is still inside the two-week hold
  await expect(section).toContainText('No broken or quiet feeds.')
})

// Critique pass 3: Auto-read keeps keyboard focus in the list, and the ⋯
// row buttons say they open a menu.
test('feed health: auto-read moves focus to the next feed, not the page', async ({ page }) => {
  const section = await openHealth(page)
  await page.evaluate(() => { api.filters.create = function (f) { return Promise.resolve(Object.assign({ id: 5 }, f)) } })
  await section.getByRole('button', { name: 'Auto-read Firehose' }).focus()
  await page.keyboard.press('Enter')
  await expect(section).not.toContainText('Firehose')
  // Firehose was last: focus goes back to the feed before it
  await expect(page.locator('.health-feed[data-feed-id="1"]')).toBeFocused()
})

test('row menu: the ⋯ button says it opens a menu, and whether it is open', async ({ page }) => {
  await page.goto('/')
  await page.waitForFunction(() => window.vm)
  await page.evaluate(() => {
    api.feeds.list = function () { return Promise.resolve([{ id: 1, title: 'Feed A', folder_id: null, link: '', feed_link: 'https://a.example/rss' }]) }
    vm.filterSelected = ''
    return vm.refreshFeeds()
  })
  const more = page.getByRole('button', { name: 'Feed actions for Feed A' })
  await expect(more).toHaveAttribute('aria-haspopup', 'menu')
  await expect(more).toHaveAttribute('aria-expanded', 'false')
  await more.click()
  await expect(more).toHaveAttribute('aria-expanded', 'true')
})

// Decision on #312: Auto-read waits out the same undo window as Unsubscribe.
test('feed health: u undoes an auto-read before any rule is made', async ({ page }) => {
  const section = await openHealth(page)
  await page.evaluate(() => {
    window.__made = 0
    api.filters.create = function (f) { window.__made++; return Promise.resolve(Object.assign({ id: 5 }, f)) }
  })
  await section.getByRole('button', { name: 'Auto-read Firehose' }).click()
  await expect(section).not.toContainText('Firehose')
  await expect(page.locator('.app-toast')).toContainText('Auto-reading “Firehose”')
  await page.keyboard.press('u')
  await expect(section).toContainText('Firehose')
  expect(await page.evaluate(() => window.__made)).toBe(0)
})
