'use strict';

var TITLE = document.title

// Reading time: computed client-side from an item's content (the list payload
// already ships content), memoized per item id so re-renders are cheap.
// Returns whole minutes at ~200 wpm (min 1), '60+' past an hour, or null when
// there's no prose to estimate (link-only posts) so the UI shows nothing.
var readingTimeCache = {}
function readingMinutes(item) {
  if (!item || item.id == null) return null
  if (readingTimeCache[item.id] !== undefined) return readingTimeCache[item.id]
  var text = (item.content || '').replace(/<[^>]+>/g, ' ').replace(/&[a-z#0-9]+;/gi, ' ').trim()
  var words = text ? text.split(/\s+/).length : 0
  var mins = words ? Math.max(1, Math.round(words / 200)) : null
  if (mins && mins > 60) mins = '60+'
  readingTimeCache[item.id] = mins
  return mins
}

// Fuzzy matcher for the command palette: subsequence match with a score so
// tighter/earlier/word-start matches rank first. Returns a score (higher is
// better) or -1 when query isn't a subsequence of text. No dependency.
function fuzzyMatch(query, text) {
  if (!query) return 0
  var q = query.toLowerCase(), t = (text || '').toLowerCase()
  var qi = 0, score = 0, streak = 0, ti = 0
  for (; ti < t.length && qi < q.length; ti++) {
    if (t[ti] === q[qi]) {
      qi++
      streak++
      score += streak                                   // reward consecutive hits
      if (ti === 0 || /[\s\W_]/.test(t[ti - 1])) score += 6  // word-start bonus
    } else {
      streak = 0
    }
  }
  if (qi !== q.length) return -1
  // Text that starts with the query, or has it whole at a word start, beats
  // initials scattered across words: "ref" is Refresh feeds, not Rename feed.
  if (t.indexOf(q) === 0) score += 40
  else if (new RegExp('(^|[\\s\\W_])' + q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).test(t)) score += 20
  return score - ti * 0.01                              // tiebreak: earlier finish
}

// Resume position: remember where you left off in a long article. Per-device,
// per-item scroll offsets in localStorage — ephemeral, no server round-trip.
// Bounded (oldest evicted past CAP) so it never grows without limit.
var readingScroll = (function() {
  var KEY = 'yarr:scroll', CAP = 100, map = {}
  try { map = JSON.parse(localStorage.getItem(KEY)) || {} } catch (e) { map = {} }
  function persist() { try { localStorage.setItem(KEY, JSON.stringify(map)) } catch (e) {} }
  return {
    get: function(id) { return (map[id] && map[id].y) || 0 },
    set: function(id, y) {
      map[id] = {y: y, t: Date.now()}
      var keys = Object.keys(map)
      if (keys.length > CAP) {
        keys.sort(function(a, b) { return map[a].t - map[b].t })
        delete map[keys[0]]
        persist()
      } else {
        persist()
      }
    },
  }
})()

// Clipboard write, with a fallback. navigator.clipboard only exists in a
// secure context (https or localhost) and a self-hosted yarr is routinely
// reached over plain http on a LAN address, so keep the legacy path: a
// throwaway textarea plus execCommand. Returns a promise resolving to whether
// the text made it to the clipboard — nothing here reports success blindly.
function copyText(text) {
  if (navigator.clipboard && navigator.clipboard.writeText) {
    return navigator.clipboard.writeText(text)
      .then(function() { return true })
      .catch(function() { return copyTextLegacy(text) })
  }
  return Promise.resolve(copyTextLegacy(text))
}

function copyTextLegacy(text) {
  var el = document.createElement('textarea')
  el.value = text
  el.setAttribute('readonly', '')
  // Off-screen but focusable; display:none or visibility:hidden won't select.
  el.style.position = 'fixed'
  el.style.top = '0'
  el.style.left = '-9999px'
  el.style.opacity = '0'
  document.body.appendChild(el)

  // Preserve whatever the user had selected — copying a link shouldn't wipe a
  // text selection in the article.
  var selection = window.getSelection ? window.getSelection() : null
  var previous = selection && selection.rangeCount > 0 ? selection.getRangeAt(0) : null

  el.select()
  el.setSelectionRange(0, text.length)  // iOS Safari ignores select() alone
  var ok = false
  try { ok = document.execCommand('copy') } catch (e) { ok = false }
  document.body.removeChild(el)
  if (previous && selection) {
    selection.removeAllRanges()
    selection.addRange(previous)
  }
  return ok
}

// Listen to article: on-device text-to-speech via the browser's Web Speech
// API. No network, no deps, no telemetry. speechSynthesis is browser-global
// (keeps talking across SPA state changes), so a single engine owns all of it
// and cancellation is centralized. Long text is split into sentence-sized
// chunks and spoken in sequence: Chrome truncates a single long utterance, and
// the per-chunk queue gives a reliable "finished" signal for triage continuation.
var ttsEngine = (function() {
  var supported = typeof window !== 'undefined' && 'speechSynthesis' in window
  var chunks = [], index = 0, playing = false, paused = false
  var onEnd = null

  // Split into ~200-char pieces on sentence boundaries, falling back to hard
  // slices for runaway sentences so no chunk trips the engine's length limit.
  function chunkText(text) {
    var sentences = (text || '').replace(/\s+/g, ' ').trim().match(/[^.!?]+[.!?]+|\S[^.!?]*$/g) || []
    var out = [], buf = ''
    sentences.forEach(function(s) {
      s = s.trim()
      while (s.length > 220) { out.push(s.slice(0, 220)); s = s.slice(220) }
      if ((buf + ' ' + s).trim().length > 200) { if (buf) out.push(buf.trim()); buf = s }
      else { buf = (buf + ' ' + s).trim() }
    })
    if (buf) out.push(buf.trim())
    return out
  }

  function speakNext() {
    if (index >= chunks.length) { finish(); return }
    var u = new SpeechSynthesisUtterance(chunks[index])
    u.onend = function() { if (!playing) return; index++; speakNext() }
    u.onerror = function() { if (!playing) return; index++; speakNext() }
    window.speechSynthesis.speak(u)
  }

  function finish() {
    var cb = onEnd
    reset()
    if (cb) cb()
  }

  function reset() { chunks = []; index = 0; playing = false; paused = false; onEnd = null }

  return {
    supported: supported,
    playing: function() { return playing && !paused },
    paused: function() { return paused },
    active: function() { return playing },
    // Speak text to completion. opts.onend fires only on natural completion
    // (not on stop/replacement), which triage uses to advance to the next card.
    speak: function(text, opts) {
      if (!supported) return
      window.speechSynthesis.cancel()
      chunks = chunkText(text)
      index = 0
      onEnd = (opts && opts.onend) || null
      if (!chunks.length) { reset(); return }
      playing = true; paused = false
      speakNext()
    },
    pause: function() {
      if (!supported || !playing || paused) return
      paused = true
      window.speechSynthesis.pause()
    },
    resume: function() {
      if (!supported || !playing || !paused) return
      paused = false
      window.speechSynthesis.resume()
    },
    stop: function() {
      if (!supported) return
      reset()
      window.speechSynthesis.cancel()
    },
  }
})()

// Theme preference is one of auto/light/dark/outpost (persisted as
// theme_name). 'auto' follows the OS; 'outpost' wears the theme Outpost's
// gateway serves; legacy values map night -> dark, sepia -> light.
function normalizeThemePref(pref) {
  if (pref === 'night') return 'dark'
  if (pref === 'sepia') return 'light'
  if (pref === 'light' || pref === 'dark' || pref === 'auto' || pref === 'outpost') return pref
  return 'auto'
}

// The reader's text size, kept within what the A/A stepper can reach so a
// stale or hand-edited setting can't render the article at 5x (#127).
var THEME_SIZE_MIN = 0.8, THEME_SIZE_MAX = 1.8
function clampThemeSize(size) {
  size = +size
  if (!isFinite(size) || size <= 0) return 1.2
  return Math.min(Math.max(+size.toFixed(1), THEME_SIZE_MIN), THEME_SIZE_MAX)
}

function systemTheme() {
  var dark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches
  return dark ? 'dark' : 'light'
}

// The scheme Outpost's /.outpost/theme.css resolved to, or '' when its tokens
// aren't there: the gateway is off, or this is the offline shell. It sets
// color-scheme on :root beside them. One keyword is the rendition in force;
// two ("light dark", the operator's mode is auto) say only that the theme
// follows the device, so the device decides, as the theme's own media query
// did when it picked the tokens. index.html repeats this pre-paint.
function outpostTheme() {
  var root = getComputedStyle(document.documentElement)
  if (!root.getPropertyValue('--op-bg').trim()) return ''
  var scheme = root.colorScheme.trim().split(/\s+/)
  if (scheme.length === 1 && (scheme[0] === 'dark' || scheme[0] === 'light')) return scheme[0]
  return systemTheme()
}

// Whether Outpost's theme is being served to this page at all.
function outpostServed() {
  return !!getComputedStyle(document.documentElement).getPropertyValue('--op-bg').trim()
}

// Resolve a preference to a concrete theme (auto -> the OS theme; outpost ->
// the theme's own scheme, or the OS one when there is no theme).
function resolveTheme(pref) {
  if (pref === 'outpost') return outpostTheme() || systemTheme()
  return pref === 'auto' ? systemTheme() : pref
}

// Put a preference on <body>: the resolved scheme as its class, and
// data-outpost, which maps app.css onto the theme's tokens, only while the
// Outpost theme is both chosen and served (index.html does the same pre-paint).
function applyTheme(pref) {
  var resolved = resolveTheme(pref)
  document.body.classList.value = 'theme-' + resolved
  if (pref === 'outpost' && outpostServed()) document.body.setAttribute('data-outpost', '')
  else document.body.removeAttribute('data-outpost')
  return resolved
}

// Articles (and readability output) often open with their own title as a
// heading; under the reader's title it reads twice. Drop it when it is the
// first thing in the body and says the same.
// How long an article stays open before it counts as read on purpose, not
// passed through with j/k (feed health)
var OPENED_AFTER_MS = 8000

function dropLeadingTitle(html, title) {
  if (!html || !title) return html
  var norm = function(t) { return t.replace(/\s+/g, ' ').trim().toLowerCase() }
  var doc = new DOMParser().parseFromString(html, 'text/html')
  var h = doc.body.querySelector('h1, h2, h3')
  if (!h || norm(h.textContent) !== norm(title)) return html
  var before = doc.createRange()
  before.setStart(doc.body, 0)
  before.setEndBefore(h)
  var lead = before.cloneContents()
  if (lead.textContent.trim() || lead.querySelector('img, video, iframe, picture')) return html
  h.remove()
  return doc.body.innerHTML
}

function scrollto(target, scroll) {
  var padding = 10
  var targetRect = target.getBoundingClientRect()
  var scrollRect = scroll.getBoundingClientRect()

  // target
  var relativeOffset = targetRect.y - scrollRect.y
  var absoluteOffset = relativeOffset + scroll.scrollTop

  if (padding <= relativeOffset && relativeOffset + targetRect.height <= scrollRect.height - padding) return

  var newPos = scroll.scrollTop
  if (relativeOffset < padding) {
    newPos = absoluteOffset - padding
  } else {
    newPos = absoluteOffset - scrollRect.height + targetRect.height + padding
  }
  scroll.scrollTop = Math.round(newPos)
}

var debounce = function(callback, wait) {
  var timeout
  return function() {
    var ctx = this, args = arguments
    clearTimeout(timeout)
    timeout = setTimeout(function() {
      callback.apply(ctx, args)
    }, wait)
  }
}

// Vue 3: create the app from the root options (defined below; the function
// declaration is hoisted), register directives/components on it, then mount
// at the bottom.
var vueApp = Vue.createApp(rootComponent())

vueApp.directive('scroll', {
  mounted: function(el, binding) {
    el.addEventListener('scroll', debounce(function(event) {
      binding.value(event, el)
    }, 200))
  },
})

vueApp.directive('focus', {
  mounted: function(el) {
    el.focus()
  }
})

vueApp.component('drag', {
  props: ['width'],
  template: '<div class="drag"></div>',
  mounted: function() {
    var self = this
    var startX = undefined
    var initW = undefined
    var onMouseMove = function(e) {
      var offset = e.clientX - startX
      var newWidth = initW + offset
      self.$emit('resize', newWidth)
    }
    var onMouseUp = function(e) {
      document.removeEventListener('mousemove', onMouseMove)
      document.removeEventListener('mouseup', onMouseUp)
    }
    this.$el.addEventListener('mousedown', function(e) {
      startX = e.clientX
      initW = self.width
      document.addEventListener('mousemove', onMouseMove)
      document.addEventListener('mouseup', onMouseUp)
    })
  },
})

vueApp.component('dropdown', {
  // Vue 3: `class`/`ref` are reserved and can't be props; a passed class now
  // auto-merges onto the root element, so we drop the explicit :class binding.
  // `fixed` opts the menu into viewport-fixed positioning so it isn't clipped
  // by an overflow:auto ancestor (the sidebar feed list scrolls).
  props: {
    toggleClass: String,
    drop: String,
    title: String,
    fixed: Boolean,
  },
  data: function() {
    return {open: false}
  },
  template: `
    <div class="dropdown">
      <button ref="btn" @click="toggle" :class="btnToggleClass" :title="$props.title" :aria-label="$props.title" aria-haspopup="true" :aria-expanded="open ? 'true' : 'false'"><slot name="button"></slot></button>
      <div ref="menu" class="dropdown-menu" :class="{show: open}"><slot v-if="open"></slot></div>
    </div>
  `,
  computed: {
    btnToggleClass: function() {
      var c = this.$props.toggleClass || ''
      c += ' dropdown-toggle dropdown-toggle-no-caret'
      c += this.open ? ' show' : ''
      return c.trim()
    }
  },
  methods: {
    toggle: function(e) {
      this.open ? this.hide() : this.show(e)
    },
    show: function(e) {
      this.open = true
      var menu = this.$refs.menu
      // opening from the keyboard (a click with no pointer detail) puts focus
      // on the first item; arrows, Home and End move between them
      var fromKeyboard = e && e.detail === 0
      this.$nextTick(function() {
        var items = this.menuItems()
        if (fromKeyboard && items.length) items[0].focus()
      }.bind(this))
      var drop = this.$props.drop

      // Feed-row menus sit inside an overflow:auto scroll container that would
      // clip an absolutely-positioned menu; position:fixed escapes the clip.
      // Measure after the slot renders (nextTick) so the menu can flip above
      // the button when there isn't room below, and hide on scroll since a
      // fixed menu no longer tracks the row it belongs to.
      if (this.$props.fixed) {
        menu.style.position = 'fixed'
        menu.style.visibility = 'hidden'
        this.$nextTick(function() {
          var r = this.$refs.btn.getBoundingClientRect()
          var mh = menu.offsetHeight, mw = menu.offsetWidth
          var flipUp = (r.bottom + mh > window.innerHeight) && (r.top - mh > 0)
          menu.style.top = (flipUp ? r.top - mh : r.bottom) + 'px'
          menu.style.left = Math.max(4, r.right - mw) + 'px'
          menu.style.right = 'auto'
          menu.style.visibility = ''
        }.bind(this))
        document.addEventListener('click', this.clickHandler)
        document.addEventListener('keydown', this.keyHandler)
        window.addEventListener('scroll', this.hide, true)
        return
      }

      menu.style.top = this.$refs.btn.offsetHeight + 'px'
      if (drop === 'right') {
        menu.style.left = 'auto'
        menu.style.right = '0'
      } else if (drop === 'center') {
        this.$nextTick(function() {
          var btnWidth = this.$refs.btn.getBoundingClientRect().width
          var menuWidth = menu.getBoundingClientRect().width
          menu.style.left = '-' + ((menuWidth - btnWidth) / 2) + 'px'
        }.bind(this))
      }

      document.addEventListener('click', this.clickHandler)
      document.addEventListener('keydown', this.keyHandler)
    },
    hide: function() {
      this.open = false
      if (this.$refs.menu) {
        var s = this.$refs.menu.style
        s.position = s.visibility = s.top = s.left = s.right = ''
      }
      document.removeEventListener('click', this.clickHandler)
      document.removeEventListener('keydown', this.keyHandler)
      window.removeEventListener('scroll', this.hide, true)
    },
    clickHandler: function(e) {
      var dropdown = e.target.closest('.dropdown')
      if (dropdown == null || dropdown != this.$el) return this.hide()
      if (e.target.closest('.dropdown-item') != null) return this.hide()
    },
    menuItems: function() {
      if (!this.$refs.menu) return []
      return Array.prototype.filter.call(this.$refs.menu.querySelectorAll('.dropdown-item'), function(el) {
        return !el.disabled && !el.classList.contains('disabled')
      })
    },
    keyHandler: function(e) {
      if (e.key === 'Escape') { this.hide(); this.$refs.btn.focus(); return }
      // Tabbing out of the menu closes it, like clicking elsewhere does
      if (e.key === 'Tab') {
        setTimeout(function() {
          if (this.open && !this.$el.contains(document.activeElement)) this.hide()
        }.bind(this))
        return
      }
      var keys = {ArrowDown: 1, ArrowUp: -1, Home: 'first', End: 'last'}
      if (!(e.key in keys)) return
      var items = this.menuItems()
      if (!items.length) return
      e.preventDefault()
      e.stopPropagation()
      var i = items.indexOf(document.activeElement)
      var k = keys[e.key]
      var next = k === 'first' ? 0 : k === 'last' ? items.length - 1 : (i < 0 ? (k > 0 ? 0 : items.length - 1) : (i + k + items.length) % items.length)
      items[next].focus()
    }
  },
})

// Open modals, innermost last. A prompt can open over the New feed dialog;
// only the top one answers Escape, outside clicks and Tab.
var openModals = []

vueApp.component('modal', {
  props: ['open', 'label'],
  emits: ['hide'],
  template: `
    <div class="modal custom-modal" tabindex="-1" v-if="$props.open">
      <div class="modal-dialog">
        <div class="modal-content" ref="content" tabindex="-1" role="dialog" aria-modal="true" :aria-label="$props.label">
          <div class="modal-body">
            <slot v-if="$props.open"></slot>
          </div>
        </div>
      </div>
    </div>
  `,
  data: function() {
    return {opening: false}
  },
  watch: {
    'open': function(newVal) {
      if (newVal) {
        this.opening = true
        this._prevFocus = document.activeElement
        openModals.push(this)
        document.addEventListener('click', this.handleClick)
        document.addEventListener('keydown', this.handleKey)
        // move focus into the dialog for keyboard/screen-reader users
        this.$nextTick(function() {
          if (this.$refs.content) this.$refs.content.focus()
        }.bind(this))
      } else {
        openModals = openModals.filter(function(m) { return m !== this }, this)
        document.removeEventListener('click', this.handleClick)
        document.removeEventListener('keydown', this.handleKey)
        // restore focus to whatever opened the modal
        if (this._prevFocus && this._prevFocus.focus) this._prevFocus.focus()
      }
    },
  },
  methods: {
    handleClick: function(e) {
      if (openModals[openModals.length - 1] !== this) return
      if (this.opening) {
        this.opening = false
        return
      }
      // a control that removed itself on click (a Feed health row's
      // Unsubscribe) is detached by now: that isn't a click outside
      if (!e.target.isConnected) return
      if (e.target.closest('.modal-content') == null) this.$emit('hide')
    },
    handleKey: function(e) {
      if (openModals[openModals.length - 1] !== this) return
      // an Esc something inside already handled (the prompt input closes its
      // own dialog) must not then close the dialog underneath as well
      if (e.key === 'Escape' && e.defaultPrevented) return
      if (e.key === 'Escape') this.$emit('hide')
      // keep Tab inside the dialog: it is modal, so the page behind is inert
      if (e.key === 'Tab' && this.$refs.content) {
        var f = Array.prototype.filter.call(
          this.$refs.content.querySelectorAll('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])'),
          function(el) { return !el.disabled && el.getClientRects().length })
        if (!f.length) return
        var first = f[0], last = f[f.length - 1], at = document.activeElement
        if (e.shiftKey && (at === first || at === this.$refs.content)) { e.preventDefault(); last.focus() }
        else if (!e.shiftKey && at === last) { e.preventDefault(); first.focus() }
      }
    },
  },
})

function dateRepr(d) {
  var sec = (new Date().getTime() - d.getTime()) / 1000
  var neg = sec < 0
  var out = ''

  sec = Math.abs(sec)
  if (sec < 2700)  // less than 45 minutes
    out = Math.round(sec / 60) + 'm'
  else if (sec < 86400)  // less than 24 hours
    out = Math.round(sec / 3600) + 'h'
  else if (sec < 604800)  // less than a week
    out = Math.round(sec / 86400) + 'd'
  else
    // short, so it never squeezes the feed name; the year only when it isn't this one
    out = d.toLocaleDateString(undefined, d.getFullYear() === new Date().getFullYear()
      ? {month: "short", day: "numeric"}
      : {year: "numeric", month: "short", day: "numeric"})

  if (neg) return '-' + out
  return out
}

vueApp.component('relative-time', {
  props: ['val'],
  data: function() {
    var d = new Date(this.val)
    return {
      'date': d,
      'formatted': dateRepr(d),
      'interval': null,
    }
  },
  template: '<time :datetime="val">{{ formatted }}</time>',
  watch: {
    // React to `val` changing on a reused instance. The triage card keeps one
    // <relative-time> mounted and swaps currentCard.date through it; without
    // this the first card's date would stick to every later card.
    'val': function(newVal) {
      this.date = new Date(newVal)
      this.formatted = dateRepr(this.date)
    },
  },
  mounted: function() {
    this.interval = setInterval(function() {
      this.formatted = dateRepr(this.date)
    }.bind(this), 600000)  // every 10 minutes
  },
  unmounted: function() {
    clearInterval(this.interval)
  },
})

// An article or site link from a feed, or '' when it isn't safe to open:
// only http, https and mailto (or a link with no scheme) pass. The server
// clears unsafe links when it stores them; this guards every href and
// window.open as well. The URL parser strips the tabs and control
// characters a browser would ("java\tscript:") before reading the scheme.
function safeLink(link) {
  if (!link) return ''
  var url
  try { url = new URL(link, location.href) } catch (e) { return '' }
  return /^(https?|mailto):$/.test(url.protocol) ? link : ''
}

// A fetch error in plain words for Feed health. The common transport
// failures arrive as Go errors that name the request; short ones (an HTTP
// status such as "404 Not Found") already read well and pass through.
function plainFetchError(err) {
  var e = String(err || '')
  var lower = e.toLowerCase()
  if (lower.indexOf('no such host') >= 0) return 'Site not found: its address doesn’t resolve'
  if (lower.indexOf('timeout') >= 0 || lower.indexOf('deadline exceeded') >= 0) return 'Timed out waiting for the site'
  if (lower.indexOf('connection refused') >= 0) return 'The site refused the connection'
  if (lower.indexOf('certificate') >= 0 || lower.indexOf('x509') >= 0 || lower.indexOf('tls') >= 0) return 'The site’s security certificate didn’t check out'
  if (lower.indexOf('connection reset') >= 0 || lower.indexOf('eof') >= 0) return 'The site dropped the connection'
  // drop the Go request prefix: Get "https://…": <cause>
  var m = e.match(/^[A-Z]+ "[^"]*": (.*)$/)
  return m ? m[1] : e
}

// Outpost's frame (service spec, "Linking back to the portal"): the portal to
// link home to, who is signed in, and where sign-out posts. The gateway
// serves it on yarr's own host; anything unusable reads as no frame, so the
// page shows no way home rather than guess one.
function readFrame(f) {
  if (!f || typeof f !== 'object' || !f.portal || typeof f.portal !== 'object') return null
  var home
  try { home = new URL(f.portal.url) } catch (e) { return null }
  if (home.protocol !== 'https:' && home.protocol !== 'http:') return null
  var frame = {
    portalURL: home.href,
    portalName: String(f.portal.name || '').trim() || 'Apps',
    user: '',
    signOut: '',
  }
  if (f.user && f.user.username) frame.user = String(f.user.name || '').trim() || String(f.user.username)
  // sign-out is a same-origin form post; any other target is ignored
  if (f.sign_out && f.sign_out.url) {
    try {
      var out = new URL(f.sign_out.url, location.href)
      if (out.origin === location.origin) frame.signOut = out.pathname + out.search
    } catch (e) {}
  }
  return frame
}

function rootComponent() { return {
  created: function() {
    // Consume the PWA shortcut param: clean it from the URL so a reload doesn't
    // re-apply it, and route triage through filterSelected (its watcher enters
    // card mode). unread/starred/all were already set as the initial filter.
    var view = (new URLSearchParams(location.search)).get('view')
    if (view) {
      if (window.history && history.replaceState) {
        history.replaceState(null, '', location.pathname + location.hash)
      }
      if (view === 'triage') this.filterSelected = 'triage'
    }
    this.refreshStats()
      .then(this.refreshFeeds.bind(this))
      .then(this.refreshItems.bind(this, false))
      .catch(this.itemsFailed.bind(this))

    api.feeds.list_errors().then(function(errors) {
      vm.feed_errors = errors
    })
    this.loadFilters()
    this.updateMetaTheme(resolveTheme(this.theme.name))
    // Only the gateway serves the frame; without it there is no portal.
    if (this.gateway) {
      var self = this
      fetch('/.outpost/frame.json', {credentials: 'same-origin', cache: 'no-store', headers: {'Accept': 'application/json'}})
        .then(function(res) { return res.ok ? res.json() : null })
        .then(function(f) { self.frame = readFrame(f) })
        .catch(function() { self.frame = null })
    }
    // Cmd/Ctrl+K opens the command palette from anywhere (key.js ignores
    // modifier chords, so this needs its own listener).
    document.addEventListener('keydown', function(e) {
      if ((e.metaKey || e.ctrlKey) && (e.key === 'k' || e.key === 'K')) {
        e.preventDefault()
        vm.togglePalette()
      }
    })
    // when following the OS, react to OS theme changes live
    if (window.matchMedia) {
      window.matchMedia('(prefers-color-scheme: dark)').addEventListener('change', function() {
        if (vm.theme.name !== 'auto' && vm.theme.name !== 'outpost') return
        vm.updateMetaTheme(applyTheme(vm.theme.name))
      })
    }
  },
  data: function() {
    var s = app.settings
    // PWA app-icon shortcuts land on ?view=<name> (manifest shortcuts). Apply
    // unread/starred/all as the initial filter so there's no persist or extra
    // fetch; triage is applied in created() so its watcher enters card mode.
    var view = (new URLSearchParams(location.search)).get('view')
    var initialFilter = (view === 'unread' || view === 'starred') ? view
                      : (view === 'all') ? ''
                      // a stale or unknown saved filter (e.g. 'all') would
                      // leave no chip selected; triage is never saved (#127)
                      : (['', 'unread', 'starred'].indexOf(s.filter) >= 0 ? s.filter : '')
    return {
      'filterSelected': initialFilter,
      'folders': [],
      'feeds': [],
      'filters': [],
      // Settings > Feed health: per-feed records from /api/feeds/health,
      // null until loaded; the look-back window in days
      'feedHealth': null,
      'feedHealthDays': 60,
      'feedHealthFailed': false,
      'feedHealthLoading': false,
      // Skipped feeds whose Auto-read is waiting out its undo window
      'feedHealthAutoReadPending': [],
      'filterDraft': {action: 'read', keyword: '', feedId: null, applyNow: false},
      'feedSelected': s.feed,
      'feedListWidth': s.feed_list_width || 300,
      'feedNewChoice': [],
      'feedNewChoiceSelected': '',
      'items': [],
      'itemsHasMore': true,
      // the stack's size when it loaded, if the counts say (see itemFrame)
      'itemsTotal': null,
      'itemSelected': null,
      // the article last closed: j/k resume from its row, l reopens it
      'itemCursor': null,
      'itemSelectedDetails': null,
      'itemSelectedReadability': '',
      'itemSearch': '',
      'paletteOpen': false,
      // the column j/k act on ('feeds' | 'items' | 'article'); h/l move it.
      // The marker only shows once h/l have been used, so j/k keep their
      // next/prev-article meaning until someone opts into column moves.
      'keyColumn': 'items',
      'keyColumnShown': false,
      'paletteQuery': '',
      'paletteIndex': 0,
      // {feed | folder, x, y} while a row's actions menu (right-click or ⋯)
      // is open, else null
      'contextMenu': null,
      // the sidebar folder row under the pointer: Enter / Space toggle it (key.js)
      'hoveredFolder': null,
      // {title, value, confirmLabel, onConfirm} while the themed input prompt
      // (rename/change-link/new-folder) is open, else null
      'promptModal': null,
      // {label, onUndo, onCommit, timer} while a reversible feed action (delete,
      // move) is within its undo window, else null
      'feedUndo': null,
      'ttsPlaying': false,
      'ttsPaused': false,
      'itemSortNewestFirst': s.sort_newest_first,
      'itemListWidth': s.item_list_width || 400,

      'filteredFeedStats': {},
      'filteredFolderStats': {},
      'filteredTotalStats': null,

      'settings': '',
      // the last article list request failed: the list says so and offers a retry
      'itemsError': false,
      'loading': {
        'feeds': 0,
        'newfeed': false,
        // true until the first list arrives, so the empty copy can't flash first
        'items': true,
        'readability': false,
        'instapaper': false,
      },
      'fonts': ['', 'serif', 'monospace'],
      'feedStats': {},
      'theme': {
        // 'auto' follows the OS; legacy night -> dark, sepia -> light
        'name': normalizeThemePref(s.theme_name),
        'font': s.theme_font,
        // the reading font under the Outpost theme, kept apart so the
        // theme's own face is the default there ('' is sans, which the theme
        // sets) and yarr's own themes keep theme_font
        'fontOutpost': s.theme_font_outpost || '',
        'size': clampThemeSize(s.theme_size),
        'accent': s.theme_accent || 'blue',
        'density': s.theme_density || 'comfortable',
        'motion': s.theme_motion || 'system',
      },
      'themeColors': {
        'light': '#F6F7F5',
        'dark': '#141618',
      },
      'refreshRate': s.refresh_rate,
      'authenticated': app.authenticated,
      'gateway': !!app.gateway,
      // Outpost's frame.json, read (readFrame): null outside Outpost
      'frame': null,
      // whether Outpost's theme reached this page (stylesheets load before
      // this script runs, so it is settled by now)
      'outpostServed': outpostServed(),
      'version': app.version || '',
      'feed_errors': {},

      // Instapaper secrets never reach the page, only whether each is set
      'instapaperUsername': s.instapaper_username || '',
      'instapaperPasswordSet': !!s.instapaper_password_set,
      'instapaperTokenSet': !!s.instapaper_token_set,
      'instapaperTokenEnv': !!s.instapaper_token_env,
      'cardItems': [],
      'cardIndex': 0,
      'cardStats': { read: 0, instapaper: 0, kept: 0, starred: 0 },
      'cardLoading': false,
      'cardUndo': null,
      'cardExpanded': false,
      // a card image that failed to load, so the card falls back to its line
      'cardImageFailed': '',
      'instapaperSaved': false,
      'feedNewError': '',
      'isMac': /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent),
      'toast': null,
      // article writes waiting in the outbox (outbox.js): count drives the
      // "N changes not saved" chip, failing the can't-reach banner
      'outboxState': {count: 0, failing: false, syncing: false},
      'linkCopied': false,
      'itemOffline': false,
      'itemUnavailable': false,
      'cardFolder': '',
      'previousFilter': '',
      'refreshRateOptions': [
        { title: "Off", value: 0 },
        { title: "10 min", value: 10 },
        { title: "30 min", value: 30 },
        { title: "1 hour", value: 60 },
        { title: "2 hours", value: 120 },
        { title: "4 hours", value: 240 },
        { title: "12 hours", value: 720 },
        { title: "24 hours", value: 1440 },
      ],
    }
  },
  computed: {
    ttsSupported: function() {
      return ttsEngine.supported
    },
    // Outpost is offered only behind its gateway, which serves the theme; a
    // saved 'outpost' stays listed elsewhere so the choice isn't hidden.
    // Where "Sign out of Outpost" posts: the frame's sign_out, none when the
    // frame says nobody is signed in, and the gateway's usual path when the
    // frame couldn't be read.
    outpostSignOut: function() {
      if (this.frame) return this.frame.signOut
      return this.gateway ? '/.outpost/logout' : ''
    },
    themeChoices: function() {
      var choices = ['auto', 'light', 'dark']
      if (this.gateway || this.theme.name === 'outpost') choices.push('outpost')
      return choices
    },
    // Responsive layout classes for the #app container. These drive the mobile
    // single-column view (app.css @media max-width): feed list -> article list
    // -> reader. Applied imperatively via a watcher because #app is the Vue
    // *mount container* and Vue 3 ignores :class bindings on the mount host.
    appLayoutClasses: function() {
      return {
        'feed-selected': this.feedSelected !== null,
        'item-selected': this.itemSelected !== null,
        'card-mode': this.cardMode,
        'keycol-feeds': this.keyColumnShown && !this.cardMode && this.keyColumn === 'feeds',
        'keycol-items': this.keyColumnShown && !this.cardMode && this.keyColumn === 'items',
        'keycol-article': this.keyColumnShown && !this.cardMode && this.keyColumn === 'article',
      }
    },
    foldersWithFeeds: function() {
      var feedsByFolders = this.feeds.reduce(function(folders, feed) {
        if (!folders[feed.folder_id])
          folders[feed.folder_id] = [feed]
        else
          folders[feed.folder_id].push(feed)
        return folders
      }, {})
      var folders = this.folders.slice().map(function(folder) {
        folder.feeds = feedsByFolders[folder.id]
        return folder
      })
      folders.push({id: null, feeds: feedsByFolders[null]})
      return folders
    },
    feedsById: function() {
      return this.feeds.reduce(function(acc, f) { acc[f.id] = f; return acc }, {})
    },
    foldersById: function() {
      return this.folders.reduce(function(acc, f) { acc[f.id] = f; return acc }, {})
    },
    current: function() {
      var parts = (this.feedSelected || '').split(':', 2)
      var type = parts[0]
      var guid = parts[1]

      var folder = {}, feed = {}

      if (type == 'feed')
        feed = this.feedsById[guid] || {}
      if (type == 'folder')
        folder = this.foldersById[guid] || {}

      return {type: type, feed: feed, folder: folder}
    },
    // Command-palette candidates: enabled actions, then feeds, then folders,
    // fuzzy-ranked against the query (or default order when empty), plus an
    // article-search escape hatch. Capped so a huge feed list stays instant.
    paletteResults: function() {
      var q = this.paletteQuery.trim()
      var all = this.paletteCommands().filter(function(c) { return c.enabled !== false })
      this.feeds.forEach(function(f) {
        all.push({group: 'Feeds', label: f.title || f.feed_link, run: function() {
          vm.feedSelected = 'feed:' + f.id; vm.itemSelected = null
        }})
      })
      this.folders.forEach(function(fo) {
        all.push({group: 'Folders', label: fo.title, run: function() {
          vm.feedSelected = 'folder:' + fo.id; vm.itemSelected = null
        }})
      })
      var results
      if (!q) {
        results = all
      } else {
        results = all
          .map(function(c) { return {c: c, s: fuzzyMatch(q, c.label)} })
          .filter(function(x) { return x.s >= 0 })
          .sort(function(a, b) { return b.s - a.s })
          .map(function(x) { return x.c })
        results.push({group: 'Search', label: 'Search articles for “' + q + '”', run: function() {
          vm.itemSearch = q
          var box = document.getElementById('searchbar'); if (box) box.focus()
        }})
      }
      return results.slice(0, 50)
    },
    itemSelectedContent: function() {
      if (!this.itemSelected) return ''

      var details = this.itemSelectedDetails
      // itemSelected leads the fetch of its details; render nothing until they land
      var html = this.itemSelectedReadability || (details && details.content) || ''
      return details ? dropLeadingTitle(html, details.title) : html
    },
    contentImages: function() {
      if (!this.itemSelectedDetails) return []
      return (this.itemSelectedDetails.media_links || []).filter(l => l.type === 'image')
    },
    contentAudios: function() {
      if (!this.itemSelectedDetails) return []
      return (this.itemSelectedDetails.media_links || []).filter(l => l.type === 'audio')
    },
    contentVideos: function() {
      if (!this.itemSelectedDetails) return []
      return (this.itemSelectedDetails.media_links || []).filter(l => l.type === 'video')
    },
    refreshRateTitle: function () {
      const entry = this.refreshRateOptions.find(o => o.value === this.refreshRate)
      return entry ? entry.title : 'Off'
    },
    cardMode: function() {
      return this.filterSelected === 'triage'
    },
    currentCard: function() {
      if (this.cardIndex < this.cardItems.length) {
        return this.cardItems[this.cardIndex]
      }
      return null
    },
    cardDone: function() {
      // a finished run, not an empty one: zero cards has its own state
      return this.cardMode && this.cardItems.length > 0 && this.cardIndex >= this.cardItems.length && !this.cardLoading
    },
    // Where the open slip sits in the stack: its position and the stack's
    // length. Unread and starred stacks know their size from the counts when
    // they load; otherwise it is the stack loaded so far ("15+" while more can
    // load).
    itemFrame: function() {
      if (this.itemSelected == null) return null
      var id = this.itemSelected
      var i = this.items.findIndex(function(it) { return it.id == id })
      if (i < 0) return null
      var total = this.items.length
      if (this.itemsHasMore) total = this.itemsTotal > total ? this.itemsTotal : total + '+'
      return {n: i + 1, total: total}
    },
    // The stack's heading line: its name and the filter's count.
    stackHeading: function() {
      if (this.feedSelected === null || !this.feeds.length) return null
      var cur = this.current, title, n
      if (cur.type == 'feed') {
        title = cur.feed.title; n = this.filteredFeedStats[cur.feed.id]
      } else if (cur.type == 'folder') {
        title = cur.folder.title; n = this.filteredFolderStats[cur.folder.id]
      } else {
        title = {unread: 'All Unread', starred: 'All Starred'}[this.filterSelected] || 'All Feeds'
        n = this.filteredTotalStats
      }
      if (!title) return null
      n = n || 0
      return {
        title: title,
        n: n,
        count: n ? n + ' ' + (this.filterSelected == 'starred' ? 'starred' : 'unread') : '',
      }
    },
    // Unread count in the current feed, folder, or all feeds, whatever the
    // filter: R and the ✓ mark that scope read in any filter.
    scopeUnread: function() {
      var cur = this.current
      if (cur.type == 'feed') return this.unreadCountForFeeds([cur.feed])
      if (cur.type == 'folder') return this.unreadCountForFeeds(this.folderFeeds(cur.folder))
      return this.unreadCountForFeeds(this.feeds)
    },
    markReadLabel: function() {
      var cur = this.current
      if (cur.type == 'feed' && cur.feed.title) return 'Mark “' + cur.feed.title + '” read'
      if (cur.type == 'folder' && cur.folder.title) return 'Mark “' + cur.folder.title + '” read'
      return 'Mark all feeds read'
    },
    // What an empty stack says, and the one way on from it. Null while the
    // stack has items, is loading, is a search (the result count says it), or
    // there are no feeds at all (the first-run hint covers that).
    stackEmpty: function() {
      if (this.items.length || this.loading.items || this.itemsError || this.itemSearch || !this.feeds.length) return null
      var self = this
      if (this.feedSelected === null) {
        return {
          title: 'Pick a feed or folder to read.',
          reader: 'Pick a feed or folder',
          action: {label: 'Show everything', run: function() { self.feedSelected = '' }},
        }
      }
      // a feed or folder by name; the All views are "your feeds"
      var cur = this.current
      var where = cur.type == 'feed' ? cur.feed.title : cur.type == 'folder' ? cur.folder.title : 'your feeds'
      where = where || 'this view'
      if (this.filterSelected == 'unread') {
        return {
          title: 'Nothing unread in ' + where + '.',
          detail: 'New articles land here when your feeds next refresh.',
          reader: 'All caught up',
          action: {label: 'Show all articles', run: function() { self.filterSelected = '' }},
        }
      }
      if (this.filterSelected == 'starred') {
        return {
          title: 'Nothing starred in ' + where + '.',
          detail: 'Star an article (s) to keep it here and offline.',
          reader: 'Nothing starred yet',
          action: {label: 'Show unread', run: function() { self.filterSelected = 'unread' }},
        }
      }
      return {title: 'No articles in ' + where + ' yet.', reader: 'No articles yet'}
    },
    // what the sidebar counts count, for their accessible names
    countNoun: function() {
      return this.filterSelected == 'starred' ? 'starred' : 'unread'
    },
    // what a screen reader hears as each triage card arrives
    cardAnnouncement: function() {
      if (this.cardDone) return 'All caught up'
      if (!this.currentCard) return ''
      return 'Card ' + (this.cardIndex + 1) + ' of ' + this.cardItems.length + ': ' + (this.currentCard.title || 'untitled')
    },
    // a save has somewhere to go: a token (environment or Settings), or the
    // legacy username and password
    instapaperConfigured: function() {
      return this.instapaperTokenEnv || this.instapaperTokenSet ||
        (!!this.instapaperUsername && this.instapaperPasswordSet)
    },
    // In triage a plain toast docks in the action line, where the swipe undo
    // sits, instead of floating over Star, Listen and the legend. It takes
    // the slot while it shows; an undo waiting there steps aside, paused.
    // Over a dialog or the palette it floats as usual, above them.
    toastDocked: function() {
      return !!(this.toast && this.cardMode && this.currentCard &&
        !this.settings && !this.promptModal && !this.paletteOpen)
    },
    // the persistent live region's text: whichever toast is showing
    liveStatus: function() {
      if (this.feedUndo) return this.feedUndo.label + '. Press u to undo.'
      if (this.toastDocked) return this.toast.text
      if (this.cardUndo) return this.cardUndoLabel
      return this.toast ? this.toast.text : ''
    },
    // the column marker, for screen readers (empty until h/l are used)
    keyColumnAnnouncement: function() {
      if (!this.keyColumnShown || this.cardMode) return ''
      return ({feeds: 'Feeds column', items: 'Articles column', article: 'Article column'})[this.keyColumn]
    },
    // Settings > Feed health, grouped: Broken (a fetch error), Quiet
    // (nothing new in 90 days), Skipped (10+ articles read, none opened,
    // starred or saved). Each feed in the first group it fits; healthy feeds
    // aren't listed. Skipped waits for two weeks of recorded opens, and
    // leaves out feeds already auto-read by a rule.
    feedHealthReport: function() {
      var list = this.feedHealth
      if (!list) return null
      var byId = this.feedsById
      var now = Date.now()
      var DAY = 86400000
      var since = ((window.app && app.settings && app.settings.feed_health_since) || 0) * 1000
      var skippedReady = !since || now - since >= 14 * DAY
      var ruled = {}
      this.filters.forEach(function(f) { if (!f.keyword && f.feed_id) ruled[f.feed_id] = true })
      var pendingIds = this.feedHealthAutoReadPending
      var ago = function(t) {
        var days = Math.floor((now - t) / DAY)
        if (days < 60) return days + ' days ago'
        if (days < 365) return Math.floor(days / 30) + ' months ago'
        return 'over a year ago'
      }
      var broken = [], quiet = [], skipped = []
      list.forEach(function(h) {
        var feed = byId[h.feed_id]
        if (!feed) return
        if (h.error) return broken.push({feed: feed, reason: plainFetchError(h.error), detail: h.error})
        var last = h.last_arrived ? Date.parse(h.last_arrived) : null
        if (!last) return quiet.push({feed: feed, reason: 'Never had an article', sort: 0})
        if (now - last >= 90 * DAY) return quiet.push({feed: feed, reason: 'Last new article ' + ago(last), sort: last})
        var read = h.arrived - h.unread
        var pendingRule = pendingIds.indexOf(h.feed_id) >= 0
        if (skippedReady && !ruled[h.feed_id] && !pendingRule && read >= 10 && h.engaged === 0) {
          skipped.push({feed: feed, reason: read + ' read, none opened', sort: -read})
        }
      })
      var bySort = function(a, b) { return a.sort - b.sort }
      var title = function(a, b) { return a.feed.title.localeCompare(b.feed.title) }
      var groups = [
        {key: 'broken', title: 'Broken', rows: broken.sort(title)},
        {key: 'quiet', title: 'Quiet', rows: quiet.sort(bySort)},
        {key: 'skipped', title: 'Skipped', rows: skipped.sort(bySort)},
      ].filter(function(g) { return g.rows.length })
      return {groups: groups, skippedReady: skippedReady, readyOn: since ? new Date(since + 14 * DAY) : null}
    },
    // The feed or folder whose actions menu is open.
    contextMenuTarget: function() {
      var m = this.contextMenu
      return m ? (m.feed || m.folder) : null
    },
    // Its unread count, ignoring the active filter, so Mark read says what it
    // will do or that there's nothing to. Cached: a folder sums every feed's
    // stats, and the menu re-renders on each stats poll while it is open.
    contextMenuUnread: function() {
      var m = this.contextMenu
      if (!m) return 0
      return this.unreadCountForFeeds(m.feed ? [m.feed] : this.folderFeeds(m.folder))
    },
    // The Outpost theme is on: chosen, and its tokens are served.
    outpostActive: function() {
      return this.theme.name === 'outpost' && this.outpostServed
    },
    // the reader's chosen font: under the Outpost theme its own setting,
    // which defaults to the theme's face
    readingFont: function() {
      return this.outpostActive ? this.theme.fontOutpost : this.theme.font
    },
    // the reader's chosen font, shared by the open slip and the triage card
    readingFontClass: function() {
      return {'font-serif': this.readingFont == 'serif', 'font-monospace': this.readingFont == 'monospace'}
    },
    cardExcerpt: function() {
      if (!this.currentCard || !this.currentCard.content) return ''
      // Parse inertly (no image loads), drop code and scripts, and keep the
      // breaks between blocks so headings and paragraphs don't run together.
      var doc = new DOMParser().parseFromString(this.currentCard.content, 'text/html')
      doc.querySelectorAll('pre, script, style, noscript').forEach(function(el) { el.remove() })
      // the feed's own source wrapping is just a space; only <br> and the
      // ends of blocks break a line
      var walker = doc.createTreeWalker(doc.body, NodeFilter.SHOW_TEXT)
      for (var node; (node = walker.nextNode());) node.nodeValue = node.nodeValue.replace(/\s+/g, ' ')
      doc.querySelectorAll('br').forEach(function(el) { el.replaceWith('\n') })
      doc.querySelectorAll('p, h1, h2, h3, h4, h5, h6, li, blockquote, div, figcaption, tr').forEach(function(el) {
        el.append('\n\n')
      })
      var text = (doc.body.textContent || '').replace(/[ \t]*\n[ \t]*/g, '\n').replace(/\n{3,}/g, '\n\n').trim()
      // Many feeds open their content with the feed name and the title the
      // card already shows above it; drop those leading repeats.
      var norm = function(s) { return (s || '').replace(/\s+/g, ' ').trim().toLowerCase() }
      var repeats = [norm(this.currentCard.title), norm((this.feedsById[this.currentCard.feed_id] || {}).title)]
      var lines = text.split('\n')
      while (lines.length > 1 && (lines[0].trim() === '' || repeats.indexOf(norm(lines[0])) !== -1 && norm(lines[0]) !== '')) lines.shift()
      text = lines.join('\n').trim()
      // the wide desk card has room to decide on more than a phone's worth
      var max = window.matchMedia('(min-width: 768px)').matches ? 1200 : 600
      return text.length > max ? text.substring(0, max) + '…' : text
    },
    // An image-only post (a comic, a photo) has no excerpt: the card shows its
    // first image instead. Parsed inertly from the same content the card
    // already renders when read in place; only http(s) URLs, and no tracking
    // pixels (the sanitizer drops width/height, so the template also drops
    // an image that loads at 2px or less).
    cardImage: function() {
      if (!this.currentCard || !this.currentCard.content) return null
      var doc = new DOMParser().parseFromString(this.currentCard.content, 'text/html')
      var imgs = doc.querySelectorAll('img[src]')
      for (var i = 0; i < imgs.length; i++) {
        var img = imgs[i]
        var w = parseInt(img.getAttribute('width'), 10), h = parseInt(img.getAttribute('height'), 10)
        if (w <= 2 || h <= 2) continue
        var url
        try {
          url = new URL(img.getAttribute('src'), this.currentCard.link || location.href)
        } catch (e) {
          continue
        }
        if (url.protocol !== 'http:' && url.protocol !== 'https:') continue
        if (url.href === this.cardImageFailed) return null
        return {src: url.href, alt: img.getAttribute('alt') || '', title: img.getAttribute('title') || ''}
      }
      return null
    },
    // A caption under an image-only card's image: its hover text first (the
    // title attribute, written for sighted readers; xkcd keeps its joke
    // there), else its alt. Skipped when it only repeats the card's title, or
    // is CMS filler: a file name, a bare "image", a camera's IMG_2034.
    cardCaption: function() {
      var img = this.cardImage
      if (!img) return ''
      var norm = function(t) { return t.replace(/\s+/g, ' ').trim().toLowerCase() }
      var title = norm(this.currentCard.title || '')
      var said = function(t) {
        var n = norm(t || '')
        if (n.length < 3 || n === title) return false
        if (/\.(jpe?g|png|gif|webp|avif|svg|bmp|heic|tiff?)$/.test(n)) return false
        if (!/\s/.test(n) && /[\d_]/.test(n)) return false
        return ['image', 'photo', 'picture', 'img', 'untitled', 'graphic', 'figure', 'thumbnail', 'screenshot', 'comic'].indexOf(n) === -1
      }
      if (said(img.title)) return img.title.trim()
      if (said(img.alt)) return img.alt.trim()
      return ''
    },
    // What Listen reads for the current card: its title, then its text, or
    // the image's caption on an image-only card. Empty means nothing to read.
    cardSpeech: function() {
      var card = this.currentCard
      if (!card) return ''
      var body = this.plainText(card.content) || this.cardCaption
      return [card.title, body].filter(function(t) { return t && t.trim() }).join('. ')
    },
    cardDomain: function() {
      if (!this.currentCard || !this.currentCard.link) return ''
      try {
        var host = new URL(this.currentCard.link).hostname
        // an address or a LAN name says nothing about where the article is from
        if (/^[\d.]+$|:|^localhost$|\.(local|lan|home|internal)$/i.test(host)) return ''
        host = host.replace(/^www\./, '')
        // a feed named after its site already says where it is from
        var feed = this.feedsById[this.currentCard.feed_id]
        if (feed && feed.title && feed.title.toLowerCase() == host.toLowerCase()) return ''
        return host
      } catch (e) {
        return ''
      }
    },
    // the folder being triaged, for the zero state's sentence
    cardScopeName: function() {
      var f = this.cardFolder && this.folders.find(function(x) { return String(x.id) === String(vm.cardFolder) })
      return f ? f.title : 'your feeds'
    },
    cardUndoLabel: function() {
      if (!this.cardUndo) return ''
      if (this.cardUndo.action === 'instapaper') return 'Saved to Instapaper'
      if (this.cardUndo.action === 'read') return 'Marked read'
      if (this.cardUndo.action === 'starred') return 'Starred'
      return 'Kept unread'
    },
  },
  watch: {
    // the undo hidden under a docked toast keeps its full window for after
    'toastDocked': function(docked) {
      if (docked) this.pauseCardUndo()
      else this.resumeCardUndo()
    },
    'appLayoutClasses': {
      immediate: true,
      handler: function(classes) {
        var el = document.getElementById('app')
        if (!el) return
        Object.keys(classes).forEach(function(name) { el.classList.toggle(name, classes[name]) })
      },
    },
    'theme': {
      deep: true,
      handler: function(theme) {
        this.updateMetaTheme(applyTheme(theme.name))
        document.body.dataset.accent = theme.accent
        document.body.dataset.density = theme.density
        document.body.dataset.motion = theme.motion
        api.settings.update({
          theme_name: theme.name,
          theme_font: theme.font,
          theme_font_outpost: theme.fontOutpost,
          theme_size: theme.size,
          theme_accent: theme.accent,
          theme_density: theme.density,
          theme_motion: theme.motion,
        })
      },
    },
    'feedStats': {
      deep: true,
      handler: debounce(function() {
        var title = TITLE
        var unreadCount = Object.values(this.feedStats).reduce(function(acc, stat) {
          return acc + stat.unread
        }, 0)
        if (unreadCount) {
          title += ' ('+unreadCount+')'
        }
        document.title = title
        if ('setAppBadge' in navigator) {
          if (unreadCount) {
            navigator.setAppBadge(unreadCount)
          } else {
            navigator.clearAppBadge()
          }
        }
        this.computeStats()
      }, 500),
    },
    // Feeds ship arbitrary HTML, so the rendered article is the one place we
    // can't put attributes in the template. A <pre> that scrolls is a
    // scrollable region and needs a keyboard path (WCAG 2.1.1) — measured, a
    // Go snippet ran 1506px inside a 648px column with no way to reach the
    // rest without a mouse.
    'itemSelectedContent': function() {
      this.$nextTick(function() {
        var root = this.$refs.content
        if (!root) return
        Array.prototype.forEach.call(root.querySelectorAll('pre'), function(pre) {
          if (pre.scrollWidth <= pre.clientWidth) return   // nothing to scroll to
          pre.setAttribute('tabindex', '0')
          pre.setAttribute('role', 'region')
          pre.setAttribute('aria-label', 'Code block, scrolls horizontally')
          // Overlay scrollbars show nothing at rest, so a block can hide 80% of
          // itself in silence. The fade says "more to the right" and clears
          // once you're there.
          pre.classList.add('pre-overflow')
          pre.addEventListener('scroll', function() {
            var atEnd = pre.scrollLeft + pre.clientWidth >= pre.scrollWidth - 1
            pre.classList.toggle('pre-at-end', atEnd)
          })
        })
      }.bind(this))
    },
    // a new card always starts collapsed (swipe, undo, folder change, re-entry)
    'currentCard': function(card, prev) {
      if (!card || !prev || card.id !== prev.id) this.cardExpanded = false
      // entering triage: once the first card shows, give it focus, so Enter
      // reads it instead of pressing whatever had focus (the ⋯ menu after
      // Settings, a sidebar row)
      if (card && this._focusCardOnEnter) {
        this._focusCardOnEnter = false
        this.$nextTick(function() {
          var el = document.getElementById('triage-card')
          var view = document.getElementById('card-view')
          if (el && view && !view.contains(document.activeElement)) el.focus({preventScroll: true})
        })
      }
    },
    'filterSelected': function(newVal, oldVal) {
      if (oldVal === undefined) return  // do nothing, initial setup
      this.stopListen()  // halt read-aloud when leaving/entering triage or switching views
      if (oldVal === 'triage') {
        // the counts reload once the pending write is sent, not before: a
        // status read that beats the write would put the old count back
        var flushed = this.flushCardAction()
        this.cardItems = []
        this.cardIndex = 0
        Promise.resolve(flushed).then(this.refreshStats.bind(this), this.refreshStats.bind(this))
      }
      if (newVal === 'triage') {
        this.previousFilter = oldVal || ''
        this.enterCardMode()
        return
      }
      this.itemSelected = null
      this.itemCursor = null
      this.items = []
      this.itemsHasMore = true
      // the list doesn't wait on the setting: a failed save mustn't blank it
      this.refreshItems(false)
      this.saveSetting({filter: newVal})
      this.computeStats()
    },
    'feedSelected': function(newVal, oldVal) {
      if (oldVal === undefined) return  // do nothing, initial setup
      this.itemSelected = null
      this.itemCursor = null
      this.items = []
      this.itemsHasMore = true
      this.refreshItems(false)
      this.saveSetting({feed: newVal})
      if (this.$refs.itemlist) this.$refs.itemlist.scrollTop = 0
    },
    'feedHealthDays': function() {
      this.loadFeedHealth()
    },
    'itemSelected': function(newVal, oldVal) {
      this.stopListen()  // halt any read-aloud when the article changes or closes
      // j/k open every article they pass, so selecting one isn't reading it:
      // feed health counts it opened once it has stayed up a while in a
      // visible tab, or when the reader acts on it (o, i)
      clearTimeout(this._openedTimer)
      if (newVal !== null) {
        this._openedTimer = setTimeout(function() {
          if (vm.itemSelected === newVal && !document.hidden) vm.noteOpened(newVal)
        }, OPENED_AFTER_MS)
      }
      this.itemSelectedReadability = ''
      // the copy-link check belongs to the article you copied, not the next one
      clearTimeout(this._linkCopiedTimer)
      this.linkCopied = false
      this.itemOffline = false
      this.itemUnavailable = false
      if (newVal !== null) this.itemCursor = null
      if (newVal === null) {
        this.itemSelectedDetails = null
        // no reader to scroll: j/k fall back to the article list
        if (this.keyColumn === 'article') this.keyColumn = 'items'
        return
      }
      // keep the open article in sight in the list (prev/next)
      this.$nextTick(function() {
        var input = document.querySelector('#item-list-scroll input[value="' + newVal + '"]')
        var label = input && input.closest('label')
        if (label && label.scrollIntoView) label.scrollIntoView({block: 'nearest'})
      })
      if (this.$refs.content) this.$refs.content.scrollTop = 0

      api.items.get(newVal).then(function(item) {
        this.itemSelectedDetails = item
        this.restoreScroll(newVal)
        // keep the offline copy of deliberately-kept articles fresh
        if (item.status == 'starred' || item.instapaper_saved) {
          if (window.offlineStore) window.offlineStore.put(item)
        }
        if (this.itemSelectedDetails.status == 'unread') {
          // a pending Mark all read's undo must not flip this one back: the
          // server has it as read from here on
          if (this._readDuringUndo) this._readDuringUndo[item.id] = true
          // through the outbox: offline, the read is queued and shown now;
          // only a refusal from the server leaves it unread
          outbox.send({kind: 'status', id: item.id, status: 'read', from: 'unread', title: item.title}).then(function() {
            // guard the index: stats may not be loaded yet, or the feed may be
            // gone (deleted in another tab, stale offline item). Unguarded, the
            // throw aborted the three lines below — the server recorded the read
            // while the UI kept showing it unread.
            // `item`, not itemSelectedDetails: a queued write resolves late,
            // and the selection may have moved on by then
            var stat = this.feedStats[item.feed_id]
            // floored: a pending Mark all read may already have zeroed it
            if (stat) stat.unread = Math.max(0, stat.unread - 1)
            var itemInList = this.items.find(function(i) { return i.id == item.id })
            if (itemInList) itemInList.status = 'read'
            var open = this.itemSelectedDetails
            if (open && open.id == item.id) open.status = 'read'
          }.bind(this)).catch(function() {})
        }
      }.bind(this)).catch(function() {
        // network unavailable — fall back to the offline cache
        var self = this
        var lookup = window.offlineStore ? window.offlineStore.get(newVal) : Promise.resolve(null)
        lookup.then(function(cached) {
          if (self.itemSelected !== newVal) return  // selection moved on
          if (cached) {
            self.itemSelectedDetails = cached
            self.itemOffline = true
            self.restoreScroll(newVal)
          } else {
            self.itemSelectedDetails = null
            self.itemUnavailable = true
          }
        })
      }.bind(this))
    },
    'itemSearch': debounce(function(newVal) {
      this.refreshItems()
    }, 500),
    'paletteQuery': function() {
      this.paletteIndex = 0
    },
    'itemSortNewestFirst': function(newVal, oldVal) {
      if (oldVal === undefined) return  // do nothing, initial setup
      this.refreshItems(false)
      this.saveSetting({sort_newest_first: newVal})
    },
    'feedListWidth': debounce(function(newVal, oldVal) {
      if (oldVal === undefined) return  // do nothing, initial setup
      api.settings.update({feed_list_width: newVal})
    }, 1000),
    'itemListWidth': debounce(function(newVal, oldVal) {
      if (oldVal === undefined) return  // do nothing, initial setup
      api.settings.update({item_list_width: newVal})
    }, 1000),
    'refreshRate': function(newVal, oldVal) {
      if (oldVal === undefined) return  // do nothing, initial setup
      api.settings.update({refresh_rate: newVal})
    },
  },
  methods: {
    setReadingFont: function(font) {
      if (this.outpostActive) this.theme.fontOutpost = font
      else this.theme.font = font
    },
    updateMetaTheme: function(theme) {
      // under the Outpost theme the chrome matches its ground
      var outpost = document.body.hasAttribute('data-outpost') &&
        getComputedStyle(document.documentElement).getPropertyValue('--op-bg').trim()
      document.querySelector("meta[name='theme-color']").content = outpost || this.themeColors[theme] || this.themeColors.light
    },
    // Estimated reading time for an item (see readingMinutes). Template helper.
    readingTime: function(item) {
      return readingMinutes(item)
    },
    // Remember the reading pane's scroll offset for the open article (debounced
    // so a scroll gesture stores once, not on every frame).
    saveScroll: debounce(function() {
      var el = this.$refs.content
      if (el && this.itemSelected != null) readingScroll.set(this.itemSelected, el.scrollTop)
    }, 250),
    // Restore a stored offset after the article's DOM has rendered.
    restoreScroll: function(id) {
      this.$nextTick(function() {
        var el = this.$refs.content
        if (el) el.scrollTop = readingScroll.get(id)
      }.bind(this))
    },
    // Listen to article (on-device TTS). Strip HTML to plain text via a temp
    // element (decodes entities, drops tags) — same approach as cardExcerpt.
    plainText: function(html) {
      var tmp = document.createElement('div')
      tmp.insertAdjacentHTML('afterbegin', html || '')
      return (tmp.textContent || tmp.innerText || '').trim()
    },
    speakArticle: function() {
      var det = this.itemSelectedDetails
      if (!det) return
      var body = this.plainText(this.itemSelectedContent)
      var text = ((det.title || '') + '. ' + body).trim()
      var self = this
      ttsEngine.speak(text, {onend: function() { self.ttsPlaying = false; self.ttsPaused = false }})
      this.ttsPlaying = true
      this.ttsPaused = false
    },
    speakCard: function() {
      if (!this.currentCard) return
      var text = this.cardSpeech
      var self = this
      // a card with nothing to read: the hands-free loop moves past it
      if (!text) {
        if (this.ttsPlaying) this.cardListenNext()
        return
      }
      // On natural completion, advance to the next card and keep reading until
      // the deck is exhausted — the hands-free triage loop.
      ttsEngine.speak(text, {onend: function() {
        if (!self.cardMode) { self.ttsPlaying = false; self.ttsPaused = false; return }
        self.cardListenNext()
      }})
      this.ttsPlaying = true
      this.ttsPaused = false
    },
    // Advance triage to the next card and continue reading, or stop at the end.
    cardListenNext: function() {
      if (this.cardIndex + 1 >= this.cardItems.length) {
        this.stopListen()  // deck exhausted (all cards are preloaded)
        return
      }
      this.cardIndex += 1
      var self = this
      this.$nextTick(function() { self.speakCard() })
    },
    pauseListen: function() {
      ttsEngine.pause()
      this.ttsPaused = true
    },
    resumeListen: function() {
      ttsEngine.resume()
      this.ttsPaused = false
    },
    stopListen: function() {
      ttsEngine.stop()
      this.ttsPlaying = false
      this.ttsPaused = false
    },
    // Context-aware toggle used by the toolbar button, 'p' key, and palette:
    // idle -> start (card or article), playing -> pause, paused -> resume.
    toggleListen: function() {
      if (!ttsEngine.supported) return
      if (this.ttsPlaying) {
        this.ttsPaused ? this.resumeListen() : this.pauseListen()
      } else if (this.cardMode) {
        // say why the key did nothing, rather than nothing at all
        if (this.cardSpeech) this.speakCard()
        else if (this.currentCard && !this.cardDone) this.showToast('Nothing to read aloud on this card', 2500)
      } else if (this.itemSelected != null) {
        this.speakArticle()
      }
    },
    // Command-palette actions. Reuse key.js's shortcutFunctions so the palette
    // and keyboard map can't drift; each entry carries a label, shortcut hint,
    // and an `enabled` predicate for context-dependent actions.
    paletteCommands: function() {
      var S = window.shortcutFunctions || {}
      var hasItem = this.itemSelected != null
      var det = this.itemSelectedDetails
      // Feed management (rare maintenance) is scoped to the selected feed here
      // and via a feed row's actions menu — deliberately not persistent chrome.
      var feedSel = this.current.type == 'feed'
      var cf = this.current.feed
      var undoLabel = this.feedUndo ? this.feedUndo.label : this.cardUndoLabel
      // Grouped by what they act on, and ordered by where you are: with an
      // article (or a triage card) open its verbs come first, so ⌘K then
      // "star" or a glance lands on them, not under feed maintenance.
      var undo = [
        {group: 'Undo', label: 'Undo: ' + undoLabel,        hint: 'u', enabled: !!(this.feedUndo || this.cardUndo), run: function() {
          vm.cardUndo ? vm.undoCardAction() : vm.runFeedUndo()
        }},
      ]
      // Article verbs name the action a run performs, matching the toolbar
      // button's title, so typing "star" or "unread" lands on them.
      var article = [
        {group: 'Article', label: det && det.status == 'starred' ? 'Unstar article' : 'Star article', hint: 's', enabled: hasItem, run: S.toggleItemStarred},
        {group: 'Article', label: det && det.status == 'unread' ? 'Mark article read' : 'Mark article unread', hint: 'r', enabled: hasItem, run: S.toggleItemRead},
        {group: 'Article', label: 'Save to Instapaper',     hint: 'I', enabled: hasItem && det && !!det.link && !det.instapaper_saved, run: S.saveToInstapaper},
        {group: 'Article', label: 'Reader view',            hint: 'i', enabled: hasItem && det && !!det.link, run: S.toggleReadability},
        {group: 'Article', label: this.ttsPlaying ? (this.ttsPaused ? 'Listen: resume' : 'Listen: pause') : 'Listen to article', hint: 'p', enabled: this.ttsSupported && (this.ttsPlaying || (this.cardMode ? !!this.cardSpeech : hasItem)), run: S.toggleListen},
        {group: 'Article', label: 'Open original link',     hint: 'o', enabled: hasItem && det && !!det.link, run: S.openItemLink},
        {group: 'Article', label: 'Copy link',              hint: 'c', enabled: hasItem && det && !!det.link, run: S.copyItemLink},
        {group: 'Article', label: 'Next article',           hint: 'j', enabled: hasItem && !this.cardMode && this.items.length > 0 && this.itemSelected != this.items[this.items.length - 1].id, run: function() { vm.navigateToItem(+1) }},
        {group: 'Article', label: 'Previous article',       hint: 'k', enabled: hasItem && !this.cardMode && this.items.length > 0 && this.itemSelected != this.items[0].id, run: function() { vm.navigateToItem(-1) }},
        {group: 'Article', label: 'Close article',          hint: 'q', enabled: hasItem && !this.cardMode, run: function() { vm.closeArticle() }},
      ]
      var view = [
        {group: 'View', label: 'Show unread',               hint: '1', run: S.showUnread},
        {group: 'View', label: 'Show starred',              hint: '2', run: S.showStarred},
        {group: 'View', label: 'Show all',                  hint: '3', run: S.showAll},
        {group: 'View', label: 'Triage unread',             hint: '4', enabled: !this.cardMode, run: S.startTriage},
      ]
      // The bulk verb gets a group of its own, after the filters it acts
      // within, so it never reads as one more way to look at the list.
      var bulk = [
        {group: 'Mark read', label: this.markReadLabel,     hint: 'R', enabled: this.scopeUnread > 0 && !this.cardMode, run: S.markAllRead},
      ]
      var feeds = [
        {group: 'Feeds', label: 'New feed',                 run: function() { vm.showSettings('create') }},
        {group: 'Feeds', label: 'Refresh feeds',            run: function() { vm.fetchAllFeeds() }},
      ]
      var feed = [
        {group: 'This feed', label: 'Rename feed',            enabled: feedSel, run: function() { vm.renameFeed(vm.current.feed) }},
        {group: 'This feed', label: 'Change feed link',       enabled: feedSel && !!cf.feed_link, run: function() { vm.updateFeedLink(vm.current.feed) }},
        {group: 'This feed', label: 'Move feed to new folder', enabled: feedSel, run: function() { vm.moveFeedToNewFolder(vm.current.feed) }},
        {group: 'This feed', label: 'Move feed out of folder', enabled: feedSel && cf.folder_id != null, run: function() { vm.moveFeedWithUndo(vm.current.feed, null) }},
        {group: 'This feed', label: 'Unsubscribe from feed',  enabled: feedSel, run: function() { vm.deleteFeed(vm.current.feed) }},
      ]
      var app = [
        {group: 'App', label: 'Theme: Light',               enabled: this.theme.name !== 'light', run: function() { vm.theme.name = 'light' }},
        {group: 'App', label: 'Theme: Dark',                enabled: this.theme.name !== 'dark', run: function() { vm.theme.name = 'dark' }},
        {group: 'App', label: 'Theme: Auto (system)',       enabled: this.theme.name !== 'auto', run: function() { vm.theme.name = 'auto' }},
        {group: 'App', label: 'Theme: Outpost (match portal)', enabled: this.gateway && this.outpostServed && this.theme.name !== 'outpost', run: function() { vm.theme.name = 'outpost' }},
        {group: 'App', label: 'Settings',                   run: function() { vm.showSettings('settings') }},
        {group: 'App', label: 'Feed health',                run: function() { vm.showFeedHealth() }},
        {group: 'App', label: 'Keyboard shortcuts',         hint: '?', run: S.showShortcuts},
      ]
      // One "Move feed to <folder>" per other folder, only with a feed selected.
      if (feedSel) {
        this.folders.forEach(function(f) {
          if (f.id == cf.folder_id) return
          feed.push({group: 'This feed', label: 'Move feed to ' + f.title, run: function() { vm.moveFeedWithUndo(vm.current.feed, f) }})
        })
      }
      return hasItem || this.cardMode
        ? undo.concat(article, view, bulk, feed, feeds, app)
        : undo.concat(view, bulk, feed, feeds, app, article)
    },
    // Row actions menu for a feed or folder — opened by right-click OR the
    // row's ⋯ button.
    // Positioned fixed (clamped to the viewport) so the overflow:auto feed list
    // can't clip it; closes on any click, scroll, resize, or Escape.
    // `event` is a mouse or keyboard event; keyboard activation has no
    // cursor, so we fall back to the trigger element's box. Opening it leaves the
    // selection alone (on a phone, selecting navigates into the feed); the row
    // whose menu is open is marked instead.
    openFeedContextMenu: function(feed, event) {
      this.openContextMenu({feed: feed}, event)
    },
    // Folder rows share the same menu; `contextMenu.folder` is set instead
    // of `.feed`, and the template switches its items on which is present.
    openFolderContextMenu: function(folder, event) {
      this.openContextMenu({folder: folder}, event)
    },
    openContextMenu: function(target, event) {
      // remember the trigger so focus can return to it when the menu closes;
      // opened from a row by keyboard, focus goes back to the row instead
      this._ctxTrigger = (event && event.currentTarget) || null
      this._ctxReturn = (event && event.returnFocus) || this._ctxTrigger
      var x = event && event.clientX, y = event && event.clientY
      if ((!x && !y) && this._ctxTrigger && this._ctxTrigger.getBoundingClientRect) {
        var tr = this._ctxTrigger.getBoundingClientRect()
        x = tr.right; y = tr.bottom
      }
      this.contextMenu = {feed: target.feed, folder: target.folder, x: x || 0, y: y || 0}
      this.$nextTick(function() {
        var menu = this.$refs.contextMenu
        if (!menu) return
        var mw = menu.offsetWidth, mh = menu.offsetHeight
        var mx = this.contextMenu.x, my = this.contextMenu.y
        if (mx + mw > window.innerWidth) mx = Math.max(4, window.innerWidth - mw - 4)
        if (my + mh > window.innerHeight) my = Math.max(4, window.innerHeight - mh - 4)
        menu.style.left = mx + 'px'
        menu.style.top = my + 'px'
        menu.style.visibility = ''
        // Focus the first item so keyboard users land inside the menu, matching
        // the role="menu" contract that contextMenuKey then fulfils.
        var first = menu.querySelector('.dropdown-item:not(:disabled):not([aria-disabled="true"])')
        if (first) first.focus(); else menu.focus()
      }.bind(this))
      document.addEventListener('click', this.closeContextMenu)
      document.addEventListener('keydown', this.contextMenuKey)
      window.addEventListener('scroll', this.closeContextMenu, true)
      window.addEventListener('resize', this.closeContextMenu)
    },
    closeContextMenu: function() {
      if (!this.contextMenu) return
      var focusInMenu = this._ctxMenuHasFocus()
      this.contextMenu = null
      document.removeEventListener('click', this.closeContextMenu)
      document.removeEventListener('keydown', this.contextMenuKey)
      window.removeEventListener('scroll', this.closeContextMenu, true)
      window.removeEventListener('resize', this.closeContextMenu)
      // Return focus to the trigger only if focus was still inside the menu
      // (Escape / arrow nav). When an item was activated, its handler owns focus
      // next (e.g. a prompt modal), so we don't steal it back.
      if (focusInMenu && this._ctxReturn && this._ctxReturn.focus) this._ctxReturn.focus()
      this._ctxTrigger = this._ctxReturn = null
    },
    _ctxMenuHasFocus: function() {
      var menu = this.$refs.contextMenu
      return !!(menu && menu.contains(document.activeElement))
    },
    // Fulfil the role="menu" keyboard contract: arrows / Home / End move focus
    // between items (wrapping), Tab is trapped inside, Escape closes. Mark all
    // read is aria-disabled, not :disabled, when there's nothing unread: its
    // state changes live while stats poll, and a focused button that turns
    // :disabled drops focus to <body>. aria-disabled items stay in the arrow
    // order, as the ARIA menu pattern allows.
    contextMenuKey: function(e) {
      if (e.key === 'Escape') { e.preventDefault(); this.closeContextMenu(); return }
      var menu = this.$refs.contextMenu
      if (!menu) return
      var items = Array.prototype.slice.call(menu.querySelectorAll('.dropdown-item:not(:disabled)'))
      if (!items.length) return
      var i = items.indexOf(document.activeElement)
      var next = null
      if (e.key === 'ArrowDown') next = items[(i + 1 + items.length) % items.length]
      else if (e.key === 'ArrowUp') next = items[(i - 1 + items.length) % items.length]
      else if (e.key === 'Home') next = items[0]
      else if (e.key === 'End') next = items[items.length - 1]
      else if (e.key === 'Tab') next = items[(i + (e.shiftKey ? -1 : 1) + items.length) % items.length]
      if (next) { e.preventDefault(); next.focus() }
    },
    // Grab the menu's feed or folder, close, then run the action — so an
    // action that opens a prompt/confirm replacement isn't racing the menu
    // teardown, and the ref survives the close that nulls contextMenu.
    runContextAction: function(fn) {
      var m = this.contextMenu
      var target = m && (m.feed || m.folder)
      this.closeContextMenu()
      if (target) fn.call(this, target)
      if (target) this.refocusRow((m.feed ? 'feed:' : 'folder:') + target.id)
    },
    // A move re-renders the row and a delete removes it, taking focus with
    // it: land on the row's new spot, else the selected row. Only when focus
    // was actually dropped, so a prompt or the palette keeps it.
    refocusRow: function(key) {
      this.$nextTick(function() {
        if (document.activeElement && document.activeElement !== document.body) return
        var row = document.querySelector('#col-feed-list input[value="' + key + '"]')
          || document.querySelector('#col-feed-list input[name="feed"]:checked')
          || document.querySelector('#col-feed-list input[name="feed"]')
        if (row) row.focus()
      })
    },
    togglePalette: function() {
      this.paletteOpen ? this.closePalette() : this.openPalette()
    },
    openPalette: function() {
      this._palettePrevFocus = document.activeElement
      this.paletteQuery = ''
      this.paletteIndex = 0
      this.paletteOpen = true
      this.$nextTick(function() {
        if (this.$refs.paletteInput) this.$refs.paletteInput.focus()
      }.bind(this))
    },
    closePalette: function() {
      this.paletteOpen = false
      if (this._palettePrevFocus && this._palettePrevFocus.focus) this._palettePrevFocus.focus()
    },
    paletteMove: function(delta) {
      var n = this.paletteResults.length
      if (!n) return
      this.paletteIndex = (this.paletteIndex + delta + n) % n
      this.$nextTick(function() {
        var el = document.querySelector('.command-palette-row.selected')
        if (el && el.scrollIntoView) el.scrollIntoView({block: 'nearest'})
      })
    },
    paletteExecute: function(i) {
      var r = this.paletteResults[i]
      if (!r) return
      // close first, then run — so an action that opens a modal (settings) or
      // moves focus (search) isn't fighting the palette's focus restore.
      this.paletteOpen = false
      this.paletteQuery = ''
      this.$nextTick(function() { if (r && r.run) r.run() })
    },
    // Smart Filters (Settings > Filters): rules that pre-triage items on refresh.
    loadFeedHealth: function() {
      this.feedHealthFailed = false
      this.feedHealthLoading = true
      var days = this.feedHealthDays
      return api.feeds.health(days).then(function(list) {
        if (vm.feedHealthDays === days) vm.feedHealth = list || []
      }).catch(function() {
        if (vm.feedHealthDays === days) vm.feedHealthFailed = true
      }).finally(function() {
        if (vm.feedHealthDays === days) vm.feedHealthLoading = false
      })
    },
    // Settings, opened at Feed health (the palette's way in).
    showFeedHealth: function() {
      // land once the report has rendered (before, the section is too short
      // to scroll to), and after the modal focuses its own content
      Promise.resolve(this.showSettings('settings')).then(function() {
        setTimeout(function() {
          var title = document.getElementById('set-feed-health')
          if (!title) return
          title.scrollIntoView({block: 'start'})
          title.focus({preventScroll: true})
        }, 0)
      })
    },
    // Unsubscribe from a listed feed and stay in Settings: focus moves to
    // the next listed feed (or the section title) so a cleanup can go on.
    feedHealthUnsubscribe: function(feed, event) {
      var refocus = this.healthRefocus(event)
      this.deleteFeed(feed)
      refocus()
    },
    // Before a Feed health action removes its row: remember the next listed
    // feed (or the one before), and return a function that focuses it once
    // the list has re-rendered, falling back to the section title.
    healthRefocus: function(event) {
      var row = event && event.target && event.target.closest && event.target.closest('.health-row')
      var list = Array.prototype.slice.call(document.querySelectorAll('#col-settings-feed-health .health-feed'))
      var at = list.indexOf(row && row.querySelector('.health-feed'))
      var next = at >= 0 ? (list[at + 1] || list[at - 1]) : null
      var nextId = next && next.dataset.feedId
      return function() {
        vm.$nextTick(function() {
          var target = nextId && document.querySelector('.health-feed[data-feed-id="' + nextId + '"]')
          target = target || document.getElementById('set-feed-health')
          if (target) target.focus()
        })
      }
    },
    // Keep the feed, but out of triage: a rule with no keyword for the feed
    // auto-reads everything it brings, now and from here on. Its articles
    // still arrive in All and in search; the rule is listed under Filters.
    // The rule waits out the same undo window as Unsubscribe: the row
    // leaves at once, and only when the window closes is the rule made and
    // the backlog marked read, so u or Undo leaves everything as it was.
    feedHealthAutoRead: function(feed, event) {
      var refocus = this.healthRefocus(event)
      var pending = this.feedHealthAutoReadPending
      pending.push(feed.id)
      var drop = function() {
        var at = pending.indexOf(feed.id)
        if (at >= 0) pending.splice(at, 1)
      }
      refocus()
      this.showFeedUndo('Auto-reading “' + feed.title + '”', drop, function() {
        api.filters.create({action: 'read', keyword: '', feed_id: feed.id, apply_now: true}).then(function(filter) {
          // a refused or failed create still answers with JSON: no rule, no success
          if (!filter || !filter.id) throw new Error('filter not created')
          vm.filters.push(filter)
          vm.refreshStats().then(vm.refreshItems.bind(vm, false))
        }).catch(function() {
          vm.showToast('Couldn’t add the rule for “' + feed.title + '”', 5000)
        }).finally(drop)
      }, 10000)
    },
    // See a listed feed for yourself: close Settings onto it.
    feedHealthOpen: function(feed) {
      this.settings = ''
      this.feedSelected = 'feed:' + feed.id
      this.refocusRow('feed:' + feed.id)
    },
    // Check again after a failure; focus lands on the section, or back on
    // Retry if it failed again (the button unmounts while it checks).
    retryFeedHealth: function() {
      this.loadFeedHealth().then(function() {
        vm.$nextTick(function() {
          var el = document.querySelector('#col-settings-feed-health .health-failed button') || document.getElementById('set-feed-health')
          if (el) el.focus()
        })
      })
    },
    // A fetch error in plain words, for templates (the raw one goes in title).
    plainError: function(err) {
      return plainFetchError(err)
    },
    safeLink: function(link) {
      return safeLink(link)
    },
    loadFilters: function() {
      return api.filters.list().then(function(list) { vm.filters = list || [] })
    },
    filterActionLabel: function(action) {
      return {read: 'Auto-read', star: 'Auto-star', mute: 'Mute'}[action] || action
    },
    // A rule with no keyword covers everything from its feed.
    filterDescription: function(f) {
      var where = f.feed_id ? 'in ' + ((this.feedsById[f.feed_id] || {}).title || 'a feed') : 'all feeds'
      return this.filterActionLabel(f.action) + ' · ' + (f.keyword ? 'titles containing “' + f.keyword + '”' : 'everything') + ' · ' + where
    },
    createFilter: function() {
      var draft = this.filterDraft
      var keyword = (draft.keyword || '').trim()
      if (!keyword) return
      var payload = {action: draft.action, keyword: keyword, feed_id: draft.feedId, apply_now: draft.applyNow}
      api.filters.create(payload).then(function(filter) {
        if (filter && filter.id) vm.filters.push(filter)
        vm.filterDraft = {action: 'read', keyword: '', feedId: null, applyNow: false}
        // "apply now" changed existing items server-side — resync the views.
        if (payload.apply_now) {
          vm.refreshStats().then(vm.refreshFeeds.bind(vm)).then(vm.refreshItems.bind(vm, false))
        }
      })
    },
    deleteFilter: function(f) {
      api.filters.delete(f.id).then(function() {
        vm.filters = vm.filters.filter(function(x) { return x.id !== f.id })
      })
    },
    refreshStats: function(loopMode) {
      return api.status().then(function(data) {
        // Not while an action waits out its undo window: the server doesn't
        // have it yet, so a reload would flip marked rows back to unread.
        if (loopMode && !vm.itemSelected && !vm.feedUndo) vm.refreshItems()

        vm.loading.feeds = data.running
        if (data.running) {
          setTimeout(vm.refreshStats.bind(vm, true), 500)
        }
        // A mark-read waiting out its undo window isn't on the server yet;
        // keep it subtracted so a poll doesn't put the counts back. Articles
        // that arrived since still count.
        var pending = vm._pendingRead || {}
        vm.feedStats = data.stats.reduce(function(acc, stat) {
          if (pending[stat.feed_id]) stat.unread = Math.max(0, stat.unread - pending[stat.feed_id])
          acc[stat.feed_id] = stat
          return acc
        }, {})

        api.feeds.list_errors().then(function(errors) {
          vm.feed_errors = errors
        })
      })
    },
    getItemsQuery: function() {
      var query = {}
      if (this.feedSelected) {
        var parts = this.feedSelected.split(':', 2)
        var type = parts[0]
        var guid = parts[1]
        if (type == 'feed') {
          query.feed_id = guid
        } else if (type == 'folder') {
          query.folder_id = guid
        }
      }
      if (this.filterSelected) {
        query.status = this.filterSelected
      }
      if (this.itemSearch) {
        query.search = this.itemSearch
      }
      if (!this.itemSortNewestFirst) {
        query.oldest_first = true
      }
      return query
    },
    refreshFeeds: function() {
      // Reloads overlap (startup, an applied filter, a feed edit): the newest
      // one wins, so an older response landing late can't put back a folder or
      // feed list that a later reload already replaced. Same guard as
      // refreshItems' _itemsSeq. A superseded call settles with the newest
      // load, so callers chaining on it still see the fresh lists.
      var seq = this._feedsSeq = (this._feedsSeq || 0) + 1
      var load = Promise
        .all([api.folders.list(), api.feeds.list()])
        .then(function(values) {
          if (seq !== vm._feedsSeq) return vm._feedsLoad
          vm.applyFeedLists(values[0], values[1])
        }, function(err) {
          if (seq !== vm._feedsSeq) return vm._feedsLoad
          throw err
        })
      this._feedsLoad = load
      return load
    },
    // A delete hides a feed or folder at once, but the server keeps it until
    // the undo toast closes. Any reload in that window (one already in flight,
    // or an earlier delete's commit) returns it, so pending deletes are
    // applied again to whatever lands. A folder's feeds go to Uncategorized,
    // as the server will do on the real delete.
    applyFeedLists: function(folders, feeds) {
      var pending = this._pendingDeletes || {feeds: {}, folders: {}}
      this.folders = folders.filter(function(f) { return !pending.folders[f.id] })
      this.feeds = feeds.filter(function(f) { return !pending.feeds[f.id] })
      this.feeds.forEach(function(f) { if (pending.folders[f.folder_id]) f.folder_id = null })
    },
    // Mark a feed or folder as deleted locally until its server delete lands
    // (or is undone): `kind` is 'feeds' or 'folders'. Returns the unmark.
    markPendingDelete: function(kind, id) {
      var pending = this._pendingDeletes = this._pendingDeletes || {feeds: {}, folders: {}}
      pending[kind][id] = true
      return function() { delete pending[kind][id] }
    },
    // Remember a view choice on the server. The list never waits on it, and a
    // failed save only means the choice isn't restored next visit, so it is
    // logged, not toasted on every switch.
    saveSetting: function(data) {
      return api.settings.update(data).catch(function(err) {
        console.warn('yarr: settings not saved', data, err)
      })
    },
    refreshItems: function(loadMore = false) {
      // a newer request (a feed or filter switch) supersedes this one
      var seq = this._itemsSeq = (this._itemsSeq || 0) + 1
      this.itemsError = false
      if (this.feedSelected === null) {
        vm.items = []
        vm.itemsHasMore = false
        vm.loading.items = false
        return
      }

      var query = this.getItemsQuery()
      if (loadMore) {
        query.after = vm.items[vm.items.length-1].id
      }

      this.loading.items = true
      return api.items.list(query).then(function(data) {
        if (seq !== vm._itemsSeq) return
        if (!data || !Array.isArray(data.list)) throw new Error('bad items response')
        if (loadMore) {
          vm.items = vm.items.concat(data.list)
        } else {
          vm.items = data.list
          // read and starred items stay in their stack until it reloads, so
          // the count when it loads is its length (the counts are computed by
          // the time the list lands)
          var head = vm.stackHeading
          vm.itemsTotal = (query.status == 'unread' || query.status == 'starred') && !query.search && head ? head.n : null
        }
        vm.itemsHasMore = data.has_more
        vm.loading.items = false

        // load more if there's some space left at the bottom of the item list.
        vm.$nextTick(function() {
          if (vm.itemsHasMore && !vm.loading.items && vm.itemListCloseToBottom()) {
            vm.refreshItems(true)
          }
        })
      }).catch(function(err) {
        if (seq === vm._itemsSeq) vm.itemsFailed(err)
      })
    },
    // The list couldn't load: say so honestly (not "no articles") and stop
    // the more-articles spinner until the retry.
    itemsFailed: function(err) {
      console.warn('yarr: articles not loaded', err)
      this.loading.items = false
      this.itemsError = true
    },
    retryItems: function() {
      // the first load can fail before the feeds arrive; fetch the lot again
      if (!this.feeds.length) {
        this.itemsError = false
        this.loading.items = true
        return this.refreshStats()
          .then(this.refreshFeeds.bind(this))
          .then(this.refreshItems.bind(this, false))
          .catch(this.itemsFailed.bind(this))
      }
      // with articles showing, it was the next page that failed
      return this.refreshItems(this.items.length > 0)
    },
    itemListCloseToBottom: function() {
      // approx. vertical space at the bottom of the list (loading el & paddings) when 1rem = 16px
      var bottomSpace = 70
      var scale = (parseFloat(getComputedStyle(document.documentElement).fontSize) || 16) / 16

      var el = this.$refs.itemlist

      if (el.scrollHeight === 0) return false  // element is invisible (responsive design)

      var closeToBottom = (el.scrollHeight - el.scrollTop - el.offsetHeight) < bottomSpace * scale
      return closeToBottom
    },
    loadMoreItems: function(event, el) {
      if (!this.itemsHasMore) return
      if (this.loading.items) return
      // after a failure only the Retry button asks again, not every scroll
      if (this.itemsError || !this.items.length) return
      if (this.itemListCloseToBottom()) return this.refreshItems(true)
      if (this.itemSelected && this.itemSelected === this.items[this.items.length - 1].id) return this.refreshItems(true)
    },
    // ms: failures name an article and a recovery, so they stay up longer
    // than the routine 2.5s confirmations.
    showToast: function(text, ms) {
      var self = this
      this.toast = {text: text}
      clearTimeout(this._toastTimer)
      this._toastTimer = setTimeout(function() { self.toast = null }, ms || 2500)
    },
    // R and the toolbar ✓: the same undoable path as the feed and folder menus,
    // scoped to the current selection. The server scopes bulk mark-read by feed
    // or folder only, so that is all the query carries.
    markItemsRead: function() {
      // a search narrows the list but not the server's scope, so don't let
      // "all" quietly mean far more than the results on screen
      if (this.itemSearch) return this.showToast('Clear the search to mark all read')
      var cur = this.current
      if (cur.type == 'feed' && cur.feed.id) return this.markFeedRead(cur.feed)
      if (cur.type == 'folder' && cur.folder.id) return this.markFolderRead(cur.folder)
      this.markFeedsRead(this.feeds, {}, 'all feeds')
    },
    // Unread count across a set of feeds, ignoring the active filter, so the
    // actions menu and the list heading can tell what Mark read would do.
    unreadCountForFeeds: function(feeds) {
      var stats = this.feedStats
      return feeds.reduce(function(acc, feed) {
        return acc + ((stats[feed.id] && stats[feed.id].unread) || 0)
      }, 0)
    },
    folderFeeds: function(folder) {
      return this.feeds.filter(function(f) { return f.folder_id == folder.id })
    },
    markFeedRead: function(feed) {
      this.markFeedsRead([feed], {feed_id: feed.id}, '“' + feed.title + '”')
    },
    markFolderRead: function(folder) {
      this.markFeedsRead(this.folderFeeds(folder), {folder_id: folder.id}, '“' + folder.title + '”')
    },
    // Optimistically mark everything in `feeds` read locally, with the server
    // write deferred until the undo toast closes (same shape as deleteFeed).
    // Starred items are left alone, matching the server's MarkItemsRead.
    markFeedsRead: function(feeds, query, name) {
      var askedAt = Date.now()
      var ids = {}
      var prevStats = {}
      var stats = this.feedStats
      var pending = this._pendingRead = this._pendingRead || {}
      feeds.forEach(function(feed) {
        ids[feed.id] = true
        if (stats[feed.id]) {
          prevStats[feed.id] = stats[feed.id].unread
          pending[feed.id] = (pending[feed.id] || 0) + stats[feed.id].unread
          stats[feed.id].unread = 0
        }
      })
      // Drop this action's share of the overlay once it's written or undone.
      var settled = false
      var settle = function() {
        if (settled) return
        settled = true
        Object.keys(prevStats).forEach(function(id) {
          pending[id] -= prevStats[id]
          if (pending[id] <= 0) delete pending[id]
        })
      }
      var touched = this.items.filter(function(item) {
        return ids[item.feed_id] && item.status == 'unread'
      })
      touched.forEach(function(item) { item.status = 'read' })
      // Articles opened during the window are written as read on their own.
      var readDuring = this._readDuringUndo = {}
      // Only put back what this action changed and nothing has changed since.
      var revert = function() {
        if (vm._readDuringUndo === readDuring) vm._readDuringUndo = null
        touched.forEach(function(item) {
          if (item.status == 'read' && !readDuring[item.id]) item.status = 'unread'
        })
      }
      // Say how much this hit, so a slip of Shift (R for r) is noticed while
      // undo is still on screen: "Marked 90 read in all feeds".
      var count = Object.keys(prevStats).reduce(function(n, id) { return n + prevStats[id] }, 0)
      var label = count
        ? 'Marked ' + count + ' read in ' + name
        : 'Marked ' + name + ' read'
      this.showFeedUndo(label, function() {
        settle()
        revert()
        Object.keys(prevStats).forEach(function(id) {
          if (vm.feedStats[id]) vm.feedStats[id].unread = prevStats[id]
        })
        // prevStats may be stale if a stats poll landed mid-window; resync.
        vm.refreshStats()
      }, function() {
        // Say how long ago this was asked, so articles fetched during the undo
        // window stay unread: the user never saw them. _readDuringUndo is kept
        // until the write resolves: a failure reverts, and must still skip
        // articles opened while it was in flight.
        var q = Object.assign({}, query, {elapsed_ms: Date.now() - askedAt})
        api.items.mark_read(q).then(function(res) {
          if (!res.ok) throw new Error('mark read: ' + res.status)
          settle()
          if (vm._readDuringUndo === readDuring) vm._readDuringUndo = null
          vm.refreshStats()
          // Items that loaded after the click (or before the list had loaded)
          // would stay bold. Marked in place so loaded pages and scroll stay.
          vm.items.forEach(function(item) {
            if (ids[item.feed_id] && item.status == 'unread') item.status = 'read'
          })
          // The unread view would otherwise keep the rows it just cleared.
          // Left alone while an article is open so j/k keep their place.
          if (vm.filterSelected == 'unread' && vm.itemSelected == null) vm.refreshItems(false)
        }).catch(function() {
          // Nothing was written: put the server's state back and say so.
          settle()
          revert()
          vm.refreshStats()
          vm.showToast('Couldn’t mark ' + name + ' read', 5000)
        })
      }, 10000)  // as long as a delete's: it can clear hundreds at once
    },
    toggleFolderExpanded: function(folder) {
      folder.is_expanded = !folder.is_expanded
      api.folders.update(folder.id, {is_expanded: folder.is_expanded})
    },
    // The byline's caption date: "Oct 27, 09:42", with the year only when it
    // isn't this one. formatDate keeps the long form for tooltips.
    shortDate: function(datestr) {
      var d = new Date(datestr)
      var opts = {month: "short", day: "numeric", hour: "2-digit", minute: "2-digit"}
      if (d.getFullYear() !== new Date().getFullYear()) opts.year = "numeric"
      return d.toLocaleString(undefined, opts)
    },
    formatDate: function(datestr) {
      var options = {
        year: "numeric", month: "long", day: "numeric",
        hour: '2-digit', minute: '2-digit',
      }
      return new Date(datestr).toLocaleDateString(undefined, options)
    },
    // Themed replacement for prompt(): open an in-app input modal. `opts` is
    // {title, value, confirmLabel, onConfirm}. onConfirm receives the trimmed,
    // non-empty value; an empty value cancels (matching prompt()'s null).
    askPrompt: function(opts) {
      this.promptModal = {
        title: opts.title,
        value: opts.value || '',
        confirmLabel: opts.confirmLabel || 'Save',
        onConfirm: opts.onConfirm,
      }
      // The modal component focuses .modal-content on its own $nextTick; defer a
      // macrotask so this input focus runs last and actually wins.
      var self = this
      setTimeout(function() {
        var input = self.$refs.promptInput
        if (input) { input.focus(); input.select() }
      }, 0)
    },
    confirmPrompt: function() {
      var m = this.promptModal
      if (!m) return
      var val = (m.value || '').trim()
      this.promptModal = null
      if (val) m.onConfirm(val)
    },
    // Show a reversible-action toast. `onCommit` fires when the window closes
    // (6s, or `ms` — deletes get longer) or is superseded; `onUndo` fires if the
    // user hits Undo or presses u instead. Starting a new undo commits any
    // pending one first, so a deferred server write is never dropped when
    // actions are chained. Hovering or focusing the toast holds the window open.
    showFeedUndo: function(label, onUndo, onCommit, ms) {
      if (this.feedUndo) this.runFeedUndoCommit()
      this.feedUndo = {label: label, onUndo: onUndo, onCommit: onCommit, ms: ms || 6000, timer: null}
      this.resumeFeedUndo()
    },
    pauseFeedUndo: function() {
      if (this.feedUndo) clearTimeout(this.feedUndo.timer)
    },
    resumeFeedUndo: function() {
      var u = this.feedUndo, self = this
      if (!u) return
      clearTimeout(u.timer)
      u.timer = setTimeout(function() { if (self.feedUndo === u) self.runFeedUndoCommit() }, u.ms)
    },
    runFeedUndoCommit: function() {
      var u = this.feedUndo
      if (!u) return
      clearTimeout(u.timer)
      this.feedUndo = null
      if (u.onCommit) u.onCommit()
    },
    runFeedUndo: function() {
      var u = this.feedUndo
      if (!u) return
      clearTimeout(u.timer)
      this.feedUndo = null
      if (u.onUndo) u.onUndo()
    },
    moveFeed: function(feed, folder) {
      var folder_id = folder ? folder.id : null
      api.feeds.update(feed.id, {folder_id: folder_id}).then(function() {
        feed.folder_id = folder_id
        vm.refreshStats()
        vm.refocusRow('feed:' + feed.id)
      })
    },
    // moveFeed + an undo toast that moves the feed back to its previous folder.
    moveFeedWithUndo: function(feed, folder) {
      var prevId = feed.folder_id
      var prevFolder = prevId ? this.folders.find(function(f) { return f.id == prevId }) : null
      this.moveFeed(feed, folder)
      var dest = folder ? folder.title : 'Uncategorized'
      this.showFeedUndo('Moved “' + feed.title + '” to ' + dest, function() {
        vm.moveFeed(feed, prevFolder || null)
      }, null)
    },
    moveFeedToNewFolder: function(feed) {
      this.askPrompt({title: 'Move to new folder', confirmLabel: 'Create & move', onConfirm: function(title) {
        api.folders.create({'title': title}).then(function(folder) {
          if (!folder || !folder.id) throw new Error('create folder')
          return api.feeds.update(feed.id, {folder_id: folder.id}).then(function(res) {
            if (!res.ok) throw new Error('move feed: ' + res.status)
            vm.refreshFeeds().then(function() {
              vm.refreshStats()
            })
          })
        }).catch(function() {
          vm.refreshFeeds()
          vm.showToast('Couldn’t move “' + feed.title + '” to a new folder', 5000)
        })
      }})
    },
    createNewFeedFolder: function() {
      this.askPrompt({title: 'New folder', confirmLabel: 'Create', onConfirm: function(title) {
        api.folders.create({'title': title}).then(function(result) {
          if (!result || !result.id) throw new Error('create folder')
          vm.refreshFeeds().then(function() {
            vm.$nextTick(function() {
              if (vm.$refs.newFeedFolder) {
                vm.$refs.newFeedFolder.value = result.id
              }
            })
          })
        }).catch(function() {
          vm.showToast('Couldn’t create folder “' + title + '”', 5000)
        })
      }})
    },
    renameFolder: function(folder) {
      this.askPrompt({title: 'Rename folder', value: folder.title, confirmLabel: 'Rename', onConfirm: function(newTitle) {
        api.folders.update(folder.id, {title: newTitle}).then(function(res) {
          if (!res.ok) throw new Error('rename folder: ' + res.status)
          folder.title = newTitle
          vm.folders.sort(function(a, b) {
            return a.title.localeCompare(b.title)
          })
        }).catch(function() {
          vm.showToast('Couldn’t rename “' + folder.title + '”', 5000)
        })
      }})
    },
    // Same shape as deleteFeed: hide it now, delete when the undo toast closes.
    // The server moves a deleted folder's feeds to Uncategorized (on delete set
    // null), so mirror that locally and put them back on undo.
    deleteFolder: function(folder) {
      var moved = this.folderFeeds(folder)
      var unmark = this.markPendingDelete('folders', folder.id)
      this.folders = this.folders.filter(function(f) { return f.id !== folder.id })
      moved.forEach(function(feed) { feed.folder_id = null })
      if (this.feedSelected === 'folder:' + folder.id) this.feedSelected = null
      this.showFeedUndo('Deleted folder “' + folder.title + '”', function() {
        unmark()
        moved.forEach(function(feed) { feed.folder_id = folder.id })
        vm.folders = vm.folders.concat([folder]).sort(function(a, b) {
          return a.title.localeCompare(b.title)
        })
        // a reload since the delete replaced the feed objects restored above
        vm.refreshFeeds()
      }, function() {
        api.folders.delete(folder.id).finally(function() {
          unmark()
          vm.refreshStats()
          vm.refreshFeeds()
        })
      }, 10000)
    },
    updateFeedLink: function(feed) {
      this.askPrompt({title: 'Change feed link', value: feed.feed_link, confirmLabel: 'Change', onConfirm: function(newLink) {
        api.feeds.update(feed.id, {feed_link: newLink}).then(function(res) {
          if (!res.ok) throw new Error('change link: ' + res.status)
          feed.feed_link = newLink
        }).catch(function() {
          vm.showToast('Couldn’t change the link for “' + feed.title + '”', 5000)
        })
      }})
    },
    renameFeed: function(feed) {
      this.askPrompt({title: 'Rename feed', value: feed.title, confirmLabel: 'Rename', onConfirm: function(newTitle) {
        api.feeds.update(feed.id, {title: newTitle}).then(function(res) {
          if (!res.ok) throw new Error('rename feed: ' + res.status)
          feed.title = newTitle
        }).catch(function() {
          vm.showToast('Couldn’t rename “' + feed.title + '”', 5000)
        })
      }})
    },
    // Delete optimistically and defer the server write behind an undo toast, so a
    // mis-delete is one click to reverse (the feed is only really gone once the
    // undo window closes). Mirrors the swipe-card deferred-write pattern.
    deleteFeed: function(feed) {
      var unmark = this.markPendingDelete('feeds', feed.id)
      this.feeds = this.feeds.filter(function(f) { return f.id !== feed.id })
      if (this.feedSelected === 'feed:' + feed.id) this.feedSelected = null
      this.refreshStats()
      this.showFeedUndo('Unsubscribed from “' + feed.title + '”', function() {
        // Nothing was deleted server-side; refetch to restore the row.
        unmark()
        vm.refreshFeeds().then(function() { vm.refreshStats() })
      }, function() {
        // unmark once the server has answered either way: a failed delete
        // leaves the feed there, and the reload shows it again
        api.feeds.delete(feed.id).finally(function() {
          unmark()
          vm.refreshStats()
          vm.refreshFeeds()
        })
      }, 10000)
    },
    createFeed: function(event) {
      this.feedNewError = ''
      var form = event.target
      var data = {
        url: form.querySelector('input[name=url]').value,
        folder_id: parseInt(form.querySelector('select[name=folder_id]').value) || null,
      }
      if (this.feedNewChoiceSelected) {
        data.url = this.feedNewChoiceSelected
      }
      this.loading.newfeed = true
      api.feeds.create(data).then(function(result) {
        if (result.status === 'success') {
          vm.refreshFeeds()
          vm.refreshStats()
          vm.settings = ''
          vm.feedSelected = 'feed:' + result.feed.id
        } else if (result.status === 'multiple') {
          vm.feedNewChoice = result.choice
          vm.feedNewChoiceSelected = result.choice[0].url
        } else {
          vm.feedNewError = "No feed found at that address. Check the URL, or try the site's home page."
        }
        vm.loading.newfeed = false
      })
    },
    toggleItemStatus: function(item, targetstatus, fallbackstatus) {
      var oldstatus = item.status
      var newstatus = item.status !== targetstatus ? targetstatus : fallbackstatus

      var updateStats = function(status, incr) {
        var stat = this.feedStats[item.feed_id]
        if (!stat) return   // same guard as above: no stats, nothing to adjust
        if ((status == 'unread') || (status == 'starred')) {
          stat[status] += incr
        }
      }.bind(this)

      // Optimistic: s / r land the moment they're pressed, even on a slow LAN.
      // A failed write puts the old state back and says so, rather than
      // leaving the UI claiming a change the server never recorded.
      var apply = function(from, to) {
        updateStats(from, -1)
        updateStats(to, +1)
        var itemInList = this.items.find(function(i) { return i.id == item.id })
        if (itemInList) itemInList.status = to
        item.status = to
      }.bind(this)
      apply(oldstatus, newstatus)
      // Unreachable, the outbox queues the write and the change stands; only
      // a refusal from the server puts the old state back.
      outbox.send({kind: 'status', id: item.id, status: newstatus, from: oldstatus, title: item.title}).then(function() {
        // cache the open article for offline reading when it's starred
        if (newstatus == 'starred' && window.offlineStore &&
            this.itemSelectedDetails && this.itemSelectedDetails.id == item.id) {
          window.offlineStore.put(this.itemSelectedDetails)
        }
      }.bind(this)).catch(function() {
        if (item.status !== newstatus) return  // changed again since; leave it
        apply(newstatus, oldstatus)
        this.showToast(this.statusFailureText(newstatus, item, oldstatus), 5000)
      }.bind(this))
    },
    // Every loaded copy of an article: the list, the triage deck, the reader.
    eachItemCopy: function(id, fn) {
      this.items.forEach(function(i) { if (i.id == id) fn(i) })
      this.cardItems.forEach(function(i) { if (i.id == id) fn(i) })
      if (this.itemSelectedDetails && this.itemSelectedDetails.id == id) fn(this.itemSelectedDetails)
    },
    // A queued write went through: make every copy agree (after a reload the
    // lists came from the server before the queue was sent).
    outboxSynced: function(entry) {
      this.eachItemCopy(entry.id, function(i) {
        if (entry.kind === 'instapaper') {
          i.instapaper_saved = true
          i.status = 'read'
        } else {
          i.status = entry.status
        }
      })
    },
    // The server refused a queued write: put the old state back and say which.
    outboxRejected: function(entry, err) {
      var from = entry.from || 'unread'
      this.eachItemCopy(entry.id, function(i) {
        if (entry.kind === 'instapaper') i.instapaper_saved = false
        i.status = from
      })
      this.refreshStats()
      if (entry.kind === 'instapaper') {
        this.showToast('Couldn’t save “' + (entry.title || 'untitled') + '” to Instapaper. ' +
          (err.message || ''), 5000)
      } else {
        this.showToast(this.statusFailureText(entry.status, entry, from), 5000)
      }
    },
    retryOutbox: function() {
      outbox.retry()
    },
    statusFailureText: function(status, item, from) {
      var name = '“' + (item.title || 'untitled') + '”'
      if (status == 'starred') return 'Couldn’t star ' + name
      if (from == 'starred') return 'Couldn’t unstar ' + name
      if (status == 'unread') return 'Couldn’t mark ' + name + ' unread'
      return 'Couldn’t mark ' + name + ' read'
    },
    toggleItemStarred: function(item) {
      this.toggleItemStatus(item, 'starred', 'read')
    },
    // Star and read share one status, so r on a starred article would turn it
    // unread and silently drop the star. Leave it starred and say how to unstar.
    toggleItemRead: function(item) {
      if (item.status == 'starred') {
        this.showToast('Starred. Unstar with s first.')
        return
      }
      this.toggleItemStatus(item, 'unread', 'read')
    },
    importOPML: function(event) {
      var input = event.target
      var form = document.querySelector('#opml-import-form')
      this.$refs.menuDropdown.hide()
      api.upload_opml(form).then(function() {
        input.value = ''
        vm.refreshFeeds()
        vm.refreshStats()
      })
    },
    logout: function() {
      api.logout().then(function() {
        document.location.reload()
      })
    },
    toggleReadability: function() {
      if (this.itemSelected != null) this.noteOpened(this.itemSelected)
      if (this.itemSelectedReadability) {
        this.itemSelectedReadability = null
        return
      }
      var item = this.itemSelectedDetails
      if (!item) return
      if (!item.link) return this.showToast('This article has no link to read from')
      this.loading.readability = true
      // Without a rejection path the spinner ran forever: on the dominant
      // LAN deployment the server often can't reach the page at all, and a
      // feature that claims to still be working is worse than one that fails.
      api.crawl(item.link).then(function(data) {
        vm.loading.readability = false
        if (data && data.content) {
          vm.itemSelectedReadability = data.content
        } else {
          vm.showToast('Could not extract this page')
        }
      }).catch(function() {
        vm.loading.readability = false
        vm.showToast('Could not extract this page')
      })
    },
    // Copy the article's original URL. Confirmation is doubled deliberately:
    // the icon flips to a check in place (visible at the desk) and the toast
    // announces it (visible on a phone, where a thumb covers the button, and
    // audible to screen readers via the toast's aria-live region).
    copyItemLink: function(item) {
      var target = item || this.itemSelectedDetails
      var link = target && target.link
      if (!link) return
      var self = this
      copyText(link).then(function(ok) {
        if (!ok) return self.showToast("Couldn't copy link")
        self.linkCopied = true
        clearTimeout(self._linkCopiedTimer)
        self._linkCopiedTimer = setTimeout(function() { self.linkCopied = false }, 1600)
        self.showToast('Link copied')
      })
    },
    saveToInstapaper: function(item) {
      if (!item || !item.link || item.instapaper_saved) return
      this.loading.instapaper = true
      var wasUnread = item.status == 'unread'
      // resolves with the response once saved, or null when the outbox queued
      // it (server unreachable): either way the save stands here, and the
      // outbox chip carries the not-yet-saved count instead of a toast
      outbox.send({kind: 'instapaper', id: item.id, from: item.status, title: item.title}).then(function(res) {
        vm.loading.instapaper = false
        if (res) vm.showToast('Saved to Instapaper')
        var open = vm.itemSelectedDetails
        if (open && open.id == item.id) {
          open.instapaper_saved = true
          open.status = 'read'
          if (window.offlineStore) window.offlineStore.put(open)
        }
        var itemInList = vm.items.find(function(i) { return i.id == item.id })
        if (itemInList) {
          itemInList.status = 'read'
          itemInList.instapaper_saved = true
        }
        var stat = vm.feedStats[item.feed_id]
        if (stat && wasUnread && stat.unread > 0) stat.unread -= 1
      }).catch(function(err) {
        vm.loading.instapaper = false
        // toast, not alert(): a blocking unstyled browser dialog is the one
        // thing in this pane that isn't quiet, and it can't be themed.
        vm.showToast(err.message || 'Failed to save to Instapaper')
      })
    },
    // key is instapaper_token, instapaper_username or instapaper_password; an
    // empty value clears it. A secret field is emptied once saved: the page
    // only ever knows that it is set.
    updateInstapaperSetting: function(key, value, input) {
      value = (value || '').trim()
      var update = {}
      update[key] = value
      api.settings.update(update).then(function(resp) {
        if (!resp.ok) throw new Error('settings: ' + resp.status)
        if (key === 'instapaper_username') vm.instapaperUsername = value
        if (key === 'instapaper_password') vm.instapaperPasswordSet = !!value
        if (key === 'instapaper_token') vm.instapaperTokenSet = !!value
        if (input && key !== 'instapaper_username') input.value = ''
        vm.instapaperSaved = true
        clearTimeout(vm._instapaperSavedTimer)
        vm._instapaperSavedTimer = setTimeout(function() { vm.instapaperSaved = false }, 2500)
      }).catch(function() {
        vm.showToast('Couldn’t save the Instapaper setting — check your connection')
      })
    },
    enterCardMode: function() {
      this.cardItems = []
      this.cardIndex = 0
      this.cardStats = { read: 0, instapaper: 0, kept: 0, starred: 0 }
      // start in the folder being read, so triage continues where you are
      var cur = this.current
      var folderId = cur.type == 'folder' ? cur.folder.id : (cur.type == 'feed' ? cur.feed.folder_id : null)
      this.cardFolder = folderId ? String(folderId) : ''
      this.cardLoading = true
      this._focusCardOnEnter = true
      this.loadCardItems(null)
    },
    changeCardFolder: function(folderId) {
      this.flushCardAction()
      this.cardFolder = folderId
      this.cardItems = []
      this.cardIndex = 0
      this.cardStats = { read: 0, instapaper: 0, kept: 0, starred: 0 }
      this.cardLoading = true
      this.loadCardItems(null)
    },
    loadCardItems: function(afterId) {
      var query = { status: 'unread' }
      if (this.cardFolder) query.folder_id = this.cardFolder
      if (afterId) query.after = afterId
      api.items.list(query).then(function(data) {
        vm.cardItems = vm.cardItems.concat(data.list)
        if (data.has_more && data.list.length > 0) {
          vm.loadCardItems(data.list[data.list.length - 1].id)
        } else {
          vm.cardLoading = false
        }
      }).catch(function() {
        vm.cardLoading = false
        if (vm.cardItems.length === 0) {
          vm.exitCardMode()
          vm.showToast("Couldn't load unread items. Check the connection and try again.", 4000)
        }
      })
    },
    exitCardMode: function() {
      this.filterSelected = this.previousFilter
    },
    cardSwipeLeft: function() {
      if (!this.instapaperConfigured) return this.cardSkip()
      var item = this.currentCard
      if (!item) return
      this.flushCardAction()
      this.applyCardRead(item)
      item.instapaper_saved = true
      this.cardStats.instapaper += 1
      this.scheduleCardUndo(item, 'instapaper', this.cardIndex)
      this.cardIndex += 1
    },
    // "Not now": pass the card by and leave it unread. It is the left swipe
    // without Instapaper; with Instapaper the left swipe saves, so this is
    // the n key and the "Not now" button.
    cardSkip: function() {
      var item = this.currentCard
      if (!item) return
      this.flushCardAction()
      this.cardStats.kept += 1
      this.scheduleCardUndo(item, 'kept', this.cardIndex)
      this.cardIndex += 1
    },
    cardSwipeRight: function() {
      var item = this.currentCard
      if (!item) return
      this.flushCardAction()
      var index = this.cardIndex
      this.applyCardRead(item)
      this.cardStats.read += 1
      this.scheduleCardUndo(item, 'read', index)
      this.cardIndex += 1
    },
    // Star is the third triage verb (button or `s`). Like a swipe it applies
    // locally now and writes when the undo window closes; starring also takes
    // the item out of unread, matching the reader's star.
    cardStar: function() {
      var item = this.currentCard
      if (!item) return
      this.flushCardAction()
      var index = this.cardIndex
      this.applyCardRead(item)
      item.status = 'starred'
      this.cardStats.starred += 1
      this.scheduleCardUndo(item, 'starred', index)
      this.cardIndex += 1
    },
    // Optimistically mark a card read locally; the server write is deferred
    // until the undo window closes (see flushCardAction).
    applyCardRead: function(item) {
      item.status = 'read'
      if (this.feedStats[item.feed_id] && this.feedStats[item.feed_id].unread > 0) {
        this.feedStats[item.feed_id].unread -= 1
      }
    },
    revertCardRead: function(item) {
      item.status = 'unread'
      if (this.feedStats[item.feed_id]) {
        this.feedStats[item.feed_id].unread += 1
      }
    },
    // The triage undo holds like the feed undo: 6s, paused while the toast is
    // hovered or focused (pauseCardUndo / resumeCardUndo).
    scheduleCardUndo: function(item, action, index) {
      this.cardUndo = { item: item, action: action, index: index, timer: null }
      this.resumeCardUndo()
    },
    pauseCardUndo: function() {
      if (this.cardUndo) clearTimeout(this.cardUndo.timer)
    },
    resumeCardUndo: function() {
      var u = this.cardUndo
      if (!u) return
      clearTimeout(u.timer)
      u.timer = setTimeout(function() { if (vm.cardUndo === u) vm.flushCardAction() }, 6000)
    },
    // Reverse the most recent swipe before its server write fires. Because the
    // write is deferred, nothing has to be undone on the server.
    undoCardAction: function() {
      var pending = this.cardUndo
      if (!pending) return
      clearTimeout(pending.timer)
      if (pending.action === 'instapaper' || pending.action === 'read' || pending.action === 'starred') {
        this.revertCardRead(pending.item)
      }
      if (pending.action === 'instapaper') {
        pending.item.instapaper_saved = false
        this.cardStats.instapaper -= 1
      } else if (pending.action === 'read') {
        this.cardStats.read -= 1
      } else if (pending.action === 'starred') {
        this.cardStats.starred -= 1
      } else {
        this.cardStats.kept -= 1
      }
      this.cardIndex = pending.index
      this.cardUndo = null
    },
    // Commit the pending swipe: fire the deferred server write and clear undo.
    // Returns the write, so a caller can wait for it before reloading counts.
    flushCardAction: function() {
      var pending = this.cardUndo
      if (!pending) return
      clearTimeout(pending.timer)
      this.cardUndo = null
      var item = pending.item
      if (pending.action === 'read' || pending.action === 'starred') {
        // The card is gone by now. Unreachable, the write waits in the outbox
        // and retries; refused, it has to say which article and put it back
        // in unread: nothing silently lost, including stars.
        return outbox.send({kind: 'status', id: item.id, status: pending.action, from: 'unread', title: item.title}).catch(function() {
          vm.revertCardRead(item)
          vm.showToast(vm.statusFailureText(pending.action, item) + '. It’s back in unread.', 5000)
        })
      } else if (pending.action === 'instapaper') {
        // Capture the stats object so a late failure adjusts the session that
        // owned this swipe, never a fresh one started by enter/changeCardFolder.
        var stats = this.cardStats
        return outbox.send({kind: 'instapaper', id: item.id, from: 'unread', title: item.title}).catch(function() {
          vm.reconcileFailedInstapaper(item, stats)
        })
      }
    },
    // The Instapaper save we counted optimistically failed; correct the count
    // and restore the item to unread.
    reconcileFailedInstapaper: function(item, stats) {
      item.instapaper_saved = false
      this.revertCardRead(item)
      if (stats && stats.instapaper > 0) stats.instapaper -= 1
      this.showToast('Couldn’t save “' + (item.title || 'untitled') + '” to Instapaper. It’s back in unread.', 5000)
    },
    // Tap / Enter reads the article in the card itself (its content came with
    // the list, so this works offline and costs no round-trip). Once open,
    // links inside it go to a new tab and the card stays put.
    cardTap: function(event) {
      if (!this.currentCard) return
      if (!this.cardExpanded) {
        // nothing to read in place: say so rather than silently doing nothing
        if (!this.currentCard.content) return this.cardOpenOriginal()
        this.cardExpanded = true
        this.noteOpened(this.currentCard.id)
        return
      }
      var link = event && event.target && event.target.closest && event.target.closest('a[href]')
      if (link) {
        event.preventDefault()
        window.open(link.href, '_blank', 'noopener,noreferrer')
      }
    },
    cardOpenOriginal: function() {
      if (this.currentCard && safeLink(this.currentCard.link)) {
        this.noteOpened(this.currentCard.id)
        window.open(safeLink(this.currentCard.link), '_blank', 'noopener,noreferrer')
      }
    },
    // Tell the server an article was deliberately opened (feed health weighs
    // what you open against what arrives). Once per article per session, and
    // best effort: a lost signal offline costs nothing worth queueing.
    noteOpened: function(id) {
      if (id == null) return
      var noted = this._notedOpened = this._notedOpened || {}
      if (noted[id]) return
      noted[id] = true
      api.items.update(id, {opened: true}).catch(function() { delete noted[id] })
    },
    showSettings: function(settings) {
      this.settings = settings
      this.feedNewError = ''
      // switching panels reuses the open dialog: start each one at its top
      this.$nextTick(function() {
        var body = document.querySelector('.custom-modal .modal-body')
        if (body) body.scrollTop = 0
      })

      if (settings === 'create') {
        vm.feedNewChoice = []
        vm.feedNewChoiceSelected = ''
      }
      if (settings === 'settings') return this.loadFeedHealth()
    },
    resizeFeedList: function(width) {
      this.feedListWidth = Math.min(Math.max(200, width), 700)
    },
    resizeItemList: function(width) {
      this.itemListWidth = Math.min(Math.max(200, width), 700)
    },
    resetFeedChoice: function() {
      this.feedNewChoice = []
      this.feedNewChoiceSelected = ''
    },
    incrFont: function(x) {
      this.theme.size = clampThemeSize(this.theme.size + (0.1 * x))
    },
    fetchAllFeeds: function() {
      if (this.loading.feeds) return
      api.feeds.refresh().then(function() {
        vm.refreshStats()
      })
    },
    computeStats: function() {
      var filter = this.filterSelected
      var statKey = filter || 'unread'

      var statsFeeds = {}, statsFolders = {}, statsTotal = 0

      for (var i = 0; i < this.feeds.length; i++) {
        var feed = this.feeds[i]
        if (!this.feedStats[feed.id]) continue

        var n = vm.feedStats[feed.id][statKey] || 0

        if (!statsFolders[feed.folder_id]) statsFolders[feed.folder_id] = 0

        statsFeeds[feed.id] = n
        statsFolders[feed.folder_id] += n
        statsTotal += n
      }

      this.filteredFeedStats = statsFeeds
      this.filteredFolderStats = statsFolders
      this.filteredTotalStats = statsTotal || null
    },
    // Close the open article but keep its row as the cursor, so j/k resume
    // from it instead of the top of the list. Focus lands on that row.
    closeArticle: function() {
      if (this.itemSelected == null) return
      var id = this.itemSelected
      this.itemSelected = null
      this.itemCursor = id
      this.$nextTick(function() {
        var input = document.querySelector('#item-list-scroll input[value="' + id + '"]')
        if (!input) return
        input.focus({preventScroll: true})
        var label = input.closest('label')
        if (label && label.scrollIntoView) label.scrollIntoView({block: 'nearest'})
      })
    },
    // the cursor's index in the list, or -1 when there is none or it's gone
    itemCursorIndex: function() {
      var id = this.itemCursor
      return id == null ? -1 : this.items.findIndex(function(x) { return x.id === id })
    },
    // navigation helper, navigate relative to the open item, else the cursor
    navigateToItem: function(relativePosition) {
      let vm = this
      var from = vm.itemSelected != null ? vm.itemSelected : vm.itemCursor
      if (from == null) {
        // if no item is selected, select first
        if (vm.items.length !== 0) vm.itemSelected = vm.items[0].id
        return
      }

      var itemPosition = vm.items.findIndex(function(x) { return x.id === from })
      if (itemPosition === -1) {
        if (vm.items.length !== 0) vm.itemSelected = vm.items[0].id
        return
      }

      var newPosition = itemPosition + relativePosition
      if (newPosition < 0 || newPosition >= vm.items.length) return

      vm.itemSelected = vm.items[newPosition].id

      vm.$nextTick(function() {
        var scroll = document.querySelector('#item-list-scroll')

        var handle = scroll.querySelector('input[type=radio]:checked')
        var target = handle && handle.parentElement

        if (target && scroll) scrollto(target, scroll)

        vm.loadMoreItems()
      })
    },
    // navigation helper, navigate relative to selected feed
    navigateToFeed: function(relativePosition) {
      let vm = this
      const navigationList = this.foldersWithFeeds
        .filter(folder => !folder.id || !vm.mustHideFolder(folder))
        .map((folder) => {
          if (this.mustHideFolder(folder)) return []
          const folds = folder.id ? [`folder:${folder.id}`] : []
          const feeds = (folder.is_expanded || !folder.id)
            ? (folder.feeds || []).filter(f => !vm.mustHideFeed(f)).map(f => `feed:${f.id}`)
            : []
          return folds.concat(feeds)
        })
        .flat()
      navigationList.unshift('')

      var currentFeedPosition = navigationList.indexOf(vm.feedSelected)

      if (currentFeedPosition == -1) {
        vm.feedSelected = ''
        return
      }

      var newPosition = currentFeedPosition+relativePosition
      if (newPosition < 0 || newPosition >= navigationList.length) return

      vm.feedSelected = navigationList[newPosition]

      vm.$nextTick(function() {
        var scroll = document.querySelector('#feed-list-scroll')

        var handle = scroll.querySelector('input[type=radio]:checked')
        var target = handle && handle.parentElement

        if (target && scroll) scrollto(target, scroll)
      })
    },
    changeRefreshRate: function(offset) {
      const curIdx = this.refreshRateOptions.findIndex(o => o.value === this.refreshRate)
      if (curIdx <= 0 && offset < 0) return
      if (curIdx >= (this.refreshRateOptions.length - 1) && offset > 0) return
      this.refreshRate = this.refreshRateOptions[curIdx + offset].value
    },
    mustHideFolder: function (folder) {
      return this.filterSelected
        && !(this.current.folder.id == folder.id || this.current.feed.folder_id == folder.id)
        && !this.filteredFolderStats[folder.id]
        && (!this.itemSelectedDetails || (this.feedsById[this.itemSelectedDetails.feed_id] || {}).folder_id != folder.id)
    },
    mustHideFeed: function (feed) {
      return this.filterSelected
        && !(this.current.feed.id == feed.id)
        && !this.filteredFeedStats[feed.id]
        && (!this.itemSelectedDetails || this.itemSelectedDetails.feed_id != feed.id)
    },
  }
} }

// directives + components are registered above; mount now that they exist.
var vm = vueApp.mount('#app')

// Undoable actions write when their toast closes. Leaving the page (close,
// reload, backgrounding a phone tab) must commit them rather than drop them;
// the API sends writes with keepalive so they outlive the page.
window.addEventListener('pagehide', function() {
  vm.runFeedUndoCommit()
  vm.flushCardAction()
})

// Writes that couldn't reach the server wait in the outbox and retry; the
// chip and the banner follow its state. Restore picks up what a previous
// page load left queued.
outbox.on({
  synced: function(entry) { vm.outboxSynced(entry) },
  rejected: function(entry, err) { vm.outboxRejected(entry, err) },
  drained: function() { vm.refreshStats() },
})
outbox.subscribe(function(state) { vm.outboxState = state })
outbox.restore()

// iOS Safari only applies :active while a touch is down if the page listens
// for touchstart; the press tint for touch (app.css, hover: none) needs it.
document.addEventListener('touchstart', function() {}, { passive: true })

if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('./sw.js').catch(function(err) {
    console.warn('SW registration failed:', err);
  });
}

// Offline indicator
(function() {
  var banner = document.createElement('div')
  banner.className = 'offline-banner'
  banner.setAttribute('role', 'status')
  // in the flow above the columns, which step down while it shows (app.css)
  document.body.insertBefore(banner, document.getElementById('app'))

  // Online, the banner is collapsed and empty, so screen readers find
  // nothing; going offline fills the live region, which announces it.
  // navigator.onLine stays true when the LAN route to the server is dead, so
  // writes that keep failing count as offline too.
  var unreachable = false
  function update() {
    var offline = !navigator.onLine
    var text = offline ? 'You\u2019re offline' : unreachable ? 'Can\u2019t reach yarr' : ''
    banner.classList.toggle('visible', !!text)
    banner.textContent = text
  }
  window.addEventListener('online', update)
  window.addEventListener('offline', update)
  outbox.subscribe(function(state) {
    unreachable = state.failing && state.count > 0
    update()
  })
  update()
})();

// Pull-to-refresh on feed list (mobile/tablet)
(function() {
  var scroll = document.getElementById('feed-list-scroll')
  if (!scroll) return

  var indicator = document.createElement('div')
  indicator.className = 'pull-to-refresh'
  var spinner = document.createElement('div')
  spinner.className = 'pull-to-refresh-spinner'
  indicator.appendChild(spinner)
  scroll.parentNode.insertBefore(indicator, scroll)

  var startY = 0
  var pulling = false
  var threshold = 60

  scroll.addEventListener('touchstart', function(e) {
    if (scroll.scrollTop === 0 && e.touches.length === 1) {
      startY = e.touches[0].clientY
      pulling = true
    }
  }, {passive: true})

  scroll.addEventListener('touchmove', function(e) {
    if (!pulling) return
    var dy = e.touches[0].clientY - startY
    if (dy < 0) { pulling = false; return }
    var progress = Math.min(dy / threshold, 1)
    indicator.style.height = (progress * 40) + 'px'
    indicator.style.opacity = progress
    if (progress >= 1) {
      indicator.classList.add('ready')
    } else {
      indicator.classList.remove('ready')
    }
  }, {passive: true})

  scroll.addEventListener('touchend', function() {
    if (!pulling) return
    pulling = false
    var wasReady = indicator.classList.contains('ready')
    indicator.classList.remove('ready')
    indicator.style.height = '0'
    indicator.style.opacity = '0'
    if (wasReady && !vm.loading.feeds) {
      api.feeds.refresh().then(function() {
        vm.refreshStats()
      })
    }
  })
})();
