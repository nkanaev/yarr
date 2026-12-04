package tg2rss

import (
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// newHTTPClient builds the client shared by all sources. dns, when non-empty
// ("host:port"), overrides the system resolver (Android has no resolv.conf).
func newHTTPClient(dns string) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	if dns != "" {
		dialer.Resolver = &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, n, a string) (net.Conn, error) {
				d := net.Dialer{Timeout: 3 * time.Second}
				return d.DialContext(ctx, "udp", dns)
			},
		}
	}
	tr.DialContext = dialer.DialContext
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}
}

var (
	reChan   = regexp.MustCompile(`^[A-Za-z0-9_]{4,64}$`)
	rePost   = regexp.MustCompile(`data-post="([^"]+)"`)
	reText   = regexp.MustCompile(`(?s)tgme_widget_message_text[^>]*>(.*?)</div>`)
	reTime   = regexp.MustCompile(`<time datetime="([^"]+)"`)
	reImg    = regexp.MustCompile(`tgme_widget_message_photo_wrap[^>]*background-image:url\('([^']+)'\)`)
	reTitle  = regexp.MustCompile(`tgme_channel_info_header_title(?:"|\s)[^>]*>\s*(?:<span[^>]*>)?([^<]+)`)
	reLogo   = regexp.MustCompile(`(?is)tgme_page_photo_image[^>]*>\s*<img[^>]+src=["']([^"']+)["']`)
	reOGImg  = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:image["'][^>]+content=["']([^"']+)["']`)
	reOGImg2 = regexp.MustCompile(`(?i)<meta[^>]+content=["']([^"']+)["'][^>]+property=["']og:image["']`)
	reTag    = regexp.MustCompile(`<[^>]+>`)
	reBR     = regexp.MustCompile(`(?i)<br\s*/?>`)
)

type Telegram struct{ Client *http.Client }

func (Telegram) Name() string { return "tg" }

func (t Telegram) Fetch(ctx context.Context, ch string) (Feed, error) {
	if !reChan.MatchString(ch) {
		return Feed{}, fmt.Errorf("invalid channel")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://t.me/s/"+ch, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 9) tg2rss/1.0")
	resp, err := t.Client.Do(req)
	if err != nil {
		return Feed{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Feed{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return parseTelegramPage(ch, string(b)), nil
}

func parseTelegramPage(ch, page string) Feed {
	parts := strings.Split(page, `tgme_widget_message_wrap`)
	header := parts[0]

	// reTitle must not match Telegram's "tgme_channel_info_header_title_wrap"
	// div, which opens just before the title element and holds only whitespace.
	title := ch
	if m := reTitle.FindStringSubmatch(header); m != nil {
		if t := html.UnescapeString(strings.TrimSpace(m[1])); t != "" {
			title = t
		}
	}
	logo := ""
	if m := reLogo.FindStringSubmatch(header); m != nil {
		logo = html.UnescapeString(strings.TrimSpace(m[1]))
	} else if m := reOGImg.FindStringSubmatch(header); m != nil {
		logo = html.UnescapeString(strings.TrimSpace(m[1]))
	} else if m := reOGImg2.FindStringSubmatch(header); m != nil {
		logo = html.UnescapeString(strings.TrimSpace(m[1]))
	}

	var items []Item
	for _, p := range parts[1:] {
		pm := rePost.FindStringSubmatch(p)
		if pm == nil {
			continue
		}
		it := Item{ID: pm[1], Link: "https://t.me/" + pm[1]}
		if m := reTime.FindStringSubmatch(p); m != nil {
			it.Time, _ = time.Parse(time.RFC3339, m[1])
		}
		if m := reText.FindStringSubmatch(p); m != nil {
			it.HTML = m[1]
			it.Text = strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(reBR.ReplaceAllString(m[1], "\n"), "")))
		}
		for _, m := range reImg.FindAllStringSubmatch(p, -1) {
			it.Images = append(it.Images, m[1])
		}
		if it.Text == "" && len(it.Images) == 0 {
			continue
		}
		r := []rune(strings.SplitN(it.Text, "\n", 2)[0])
		if len(r) > 60 {
			r = r[:60]
		}
		it.Title = string(r)
		if it.Title == "" {
			it.Title = "[圖片] " + it.ID
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.After(items[j].Time) })
	return Feed{
		Title: title,
		Link:  "https://t.me/s/" + ch,
		Logo:  logo,
		Items: items,
	}
}

func proxyURL(base, raw string) string { return base + "/img?url=" + url.QueryEscape(raw) }
