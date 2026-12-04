package tg2rss

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config configures a Server. The zero value is usable.
type Config struct {
	Addr      string // listen address; default 127.0.0.1:8000
	RulesFile string // optional path to rules.json (missing file is fine)
	DNS       string // optional "host:port" resolver override; empty = system
	// PublicURL, if set (e.g. https://news.example.com/ext/tg2rss), is used
	// for every absolute link tg2rss emits instead of deriving it from the
	// request, so feeds fetched over loopback still carry reachable image links.
	PublicURL string
	// CacheSize caps the number of cached feeds (one entry per source/id,
	// e.g. "tg/durov"); the oldest entry is evicted first. <= 0 means
	// DefaultCacheSize.
	CacheSize int
}

// DefaultCacheSize is the feed-cache limit when Config.CacheSize is unset.
const DefaultCacheSize = 256

// OffAddr as Config.Addr means "no listener of its own": the Server only
// serves through Mount()/Handler() inside a host process.
const OffAddr = "off"

// MountPrefix is where Mount() asks the host to serve this Server.
const MountPrefix = "/ext/tg2rss/"

// ConfigFromEnv reads TG2RSS_ADDR, TG2RSS_RULES, TG2RSS_DNS,
// TG2RSS_PUBLIC_URL and TG2RSS_CACHE_SIZE (invalid or non-positive = default).
func ConfigFromEnv() Config {
	size, _ := strconv.Atoi(os.Getenv("TG2RSS_CACHE_SIZE"))
	return Config{
		CacheSize: size,
		Addr:      os.Getenv("TG2RSS_ADDR"),
		RulesFile: os.Getenv("TG2RSS_RULES"),
		DNS:       os.Getenv("TG2RSS_DNS"),
		PublicURL: strings.TrimRight(os.Getenv("TG2RSS_PUBLIC_URL"), "/"),
	}
}

var imgAllow = []string{"telesco.pe", "cdn-telegram.org", "telegram-cdn.org", "telegram.org", "cnyes.com"}

type cacheEnt struct {
	feed Feed
	at   time.Time
}

// Server is a self-contained tg2rss instance with no package-level state, so
// several can coexist and it can be embedded in another process.
type Server struct {
	addr    string
	public  string
	client  *http.Client
	sources map[string]Source
	rules   Rules
	seen    seenSet
	maxSize int
	handler http.Handler
	hOnce   sync.Once

	mu    sync.Mutex
	cache map[string]cacheEnt
}

// New builds a Server. Adding a source means implementing Source and
// registering it in the sources map below.
func New(cfg Config) (*Server, error) {
	rules, err := loadRules(cfg.RulesFile)
	if err != nil {
		return nil, err
	}
	addr := cfg.Addr
	if addr == "" {
		addr = "127.0.0.1:8000" // 內網給舊裝置用：TG2RSS_ADDR=0.0.0.0:8000
	}
	c := newHTTPClient(cfg.DNS)
	if cfg.CacheSize <= 0 {
		cfg.CacheSize = DefaultCacheSize
	}
	return &Server{
		maxSize: cfg.CacheSize,
		addr:    addr,
		public:  strings.TrimRight(cfg.PublicURL, "/"),
		client:  c,
		rules:   rules,
		cache:   map[string]cacheEnt{},
		sources: map[string]Source{
			"tg":    Telegram{Client: c},
			"cnyes": Cnyes{Client: c},
		},
	}, nil
}

// Name implements the host-side service interface (e.g. yarr's ext.Service).
func (s *Server) Name() string { return "tg2rss" }

// Mount lets a host process (yarr) serve this Server on its own listener.
// The returned handler expects paths with the prefix already stripped.
func (s *Server) Mount() (string, http.Handler) { return MountPrefix, s.Handler() }

// PublicPaths lists the mount-relative paths a host may serve without its own
// login: the /lite/ pages (they carry the channel logo as <link rel=icon>, which
// feed readers such as NetNewsWire fetch without credentials) and the /img
// proxy (host-allowlisted). /rss/ stays behind the host's login.
func (s *Server) PublicPaths() []string { return []string{"/lite/", "/img"} }

// Len reports how many feeds are cached (for tests and diagnostics).
func (s *Server) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cache)
}

// Handler returns the HTTP handler (/rss/, /lite/, /img).
// The handler is built once, so callers (e.g. yarr checking mount paths on
// every outgoing request) can call this cheaply.
func (s *Server) Handler() http.Handler {
	s.hOnce.Do(func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/img", s.imgH)
		mux.HandleFunc("/rss/", route("/rss/", s.rssH))
		mux.HandleFunc("/lite/", route("/lite/", s.liteH))
		s.handler = mux
	})
	return s.handler
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	if s.addr == OffAddr {
		<-ctx.Done()
		return nil
	}
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	log.Println("tg2rss: listening on", ln.Addr())
	srv := &http.Server{Handler: s.Handler()}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}

// put stores e, first evicting the oldest entries so len(cache) <= maxSize.
// Caller holds s.mu. The scan is O(n) with n <= maxSize, only on insert.
func (s *Server) put(k string, e cacheEnt) {
	for _, exists := s.cache[k]; !exists && len(s.cache) >= s.maxSize; {
		oldest, first := "", true
		var at time.Time
		for key, c := range s.cache {
			if first || c.at.Before(at) {
				oldest, at, first = key, c.at, false
			}
		}
		delete(s.cache, oldest)
	}
	s.cache[k] = e
}

func (s *Server) get(ctx context.Context, src, id string) (Feed, error) {
	k := src + "/" + id
	s.mu.Lock()
	c, hit := s.cache[k]
	s.mu.Unlock()
	if hit && time.Since(c.at) < 2*time.Minute {
		return c.feed, nil
	}
	so, ok := s.sources[src]
	if !ok {
		return Feed{}, fmt.Errorf("unknown source")
	}
	f, err := so.Fetch(ctx, id)
	if err != nil {
		if hit {
			return c.feed, nil
		}
		return Feed{}, err
	}
	f.Items = s.applyRules(id, f.Items)
	s.mu.Lock()
	s.put(k, cacheEnt{f, time.Now()})
	s.mu.Unlock()
	return f, nil
}

// pathPrefix is the path under which the host exposes us ("" standalone).
// Hosts set X-Forwarded-Prefix; PublicURL overrides everything.
func (s *Server) pathPrefix(r *http.Request) string {
	if s.public != "" {
		if u, err := url.Parse(s.public); err == nil {
			return strings.TrimRight(u.Path, "/")
		}
	}
	return strings.TrimRight(r.Header.Get("X-Forwarded-Prefix"), "/")
}

// base is the absolute URL prefix for links we emit.
func (s *Server) base(r *http.Request) string {
	if s.public != "" {
		return s.public
	}
	sch := "http"
	if r.Header.Get("X-Forwarded-Proto") == "https" {
		sch = "https"
	}
	return sch + "://" + r.Host + s.pathPrefix(r)
}

type rssItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	GUID    string `xml:"guid"`
	PubDate string `xml:"pubDate"`
	Desc    string `xml:"description"`
}
type rssImage struct {
	URL   string `xml:"url"`
	Title string `xml:"title"`
	Link  string `xml:"link"`
}
type rssDoc struct {
	XMLName xml.Name  `xml:"rss"`
	Version string    `xml:"version,attr"`
	Title   string    `xml:"channel>title"`
	Link    string    `xml:"channel>link"`
	Desc    string    `xml:"channel>description"`
	Image   *rssImage `xml:"channel>image,omitempty"`
	Items   []rssItem `xml:"channel>item"`
}

func body(it Item, b string) string {
	s := it.HTML
	for _, im := range it.Images {
		s += `<p><img src="` + html.EscapeString(proxyURL(b, im)) + `"></p>`
	}
	return s
}

func (s *Server) rssH(w http.ResponseWriter, r *http.Request, src, id string) {
	f, err := s.get(r.Context(), src, id)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	b := s.base(r)
	siteLink := f.Link
	if src == "tg" && f.Logo != "" {
		siteLink = b + "/lite/" + src + "/" + id
	}
	var img *rssImage
	if f.Logo != "" {
		img = &rssImage{
			URL:   proxyURL(b, f.Logo),
			Title: f.Title,
			Link:  f.Link,
		}
	}
	d := rssDoc{Version: "2.0", Title: f.Title, Link: siteLink, Desc: f.Title, Image: img}
	for _, it := range f.Items {
		d.Items = append(d.Items, rssItem{it.Title, it.Link, it.ID, it.Time.Format(time.RFC1123Z), body(it, b)})
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	io.WriteString(w, xml.Header)
	xml.NewEncoder(w).Encode(d)
}

func (s *Server) liteH(w http.ResponseWriter, r *http.Request, src, id string) {
	f, err := s.get(r.Context(), src, id)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>` +
		html.EscapeString(f.Title) + `</title>`)
	if f.Logo != "" {
		sb.WriteString(`<link rel="icon" href="` + html.EscapeString(proxyURL(s.pathPrefix(r), f.Logo)) + `">`)
	}
	sb.WriteString(`</head><body bgcolor="#ffffff"><h3><a href="` + html.EscapeString(f.Link) + `">` + html.EscapeString(f.Title) + `</a></h3>`)
	for _, it := range f.Items {
		sb.WriteString(`<hr><small>` + it.Time.Local().Format("2006-01-02 15:04") + `</small><br>` +
			strings.ReplaceAll(html.EscapeString(it.Text), "\n", "<br>"))
		for _, im := range it.Images {
			sb.WriteString(`<br><a href="` + html.EscapeString(proxyURL(s.pathPrefix(r), im)) + `">[圖片]</a>`)
		}
	}
	sb.WriteString(`</body></html>`)
	io.WriteString(w, sb.String())
}

func (s *Server) imgH(w http.ResponseWriter, r *http.Request) {
	u, err := url.Parse(r.URL.Query().Get("url"))
	if err != nil || u.Scheme != "https" {
		http.Error(w, "bad url", 400)
		return
	}
	ok := false
	for _, d := range imgAllow {
		if u.Hostname() == d || strings.HasSuffix(u.Hostname(), "."+d) {
			ok = true
		}
	}
	if !ok {
		http.Error(w, "forbidden", 403)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 9) tg2rss/1.0")
	resp, err := s.client.Do(req)
	if err != nil {
		http.Error(w, "upstream", 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "upstream", 502)
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "public, max-age=604800")
	io.Copy(w, io.LimitReader(resp.Body, 10<<20))
}

func route(prefix string, h func(http.ResponseWriter, *http.Request, string, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/"), "/")
		if len(p) == 1 {
			p = []string{"tg", p[0]}
		}
		if len(p) != 2 || p[1] == "" {
			http.NotFound(w, r)
			return
		}
		h(w, r, p[0], p[1])
	}
}
