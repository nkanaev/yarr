package tg2rss

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const cnyesLogo = "https://news.cnyes.com/favicon.png"

type Cnyes struct{ Client *http.Client }

func (Cnyes) Name() string {
	return "cnyes"
}

var (
	reSubhead = regexp.MustCompile(`(?is)<p[^>]*>\s*<span[^>]*>\s*<em>\s*<strong>(.*?)</strong>\s*</em>\s*</span>\s*</p>`)
	reFigure  = regexp.MustCompile(`(?is)<figure[^>]*>.*?<img[^>]*\bsrc="([^"]+)"[^>]*>.*?(?:<figcaption[^>]*>(.*?)</figcaption>)?.*?</figure>`)
	reTags    = regexp.MustCompile(`<[^>]+>`)
	reSpaces  = regexp.MustCompile(`\n{3,}`)
)

func cleanCnyesHTML(raw string) (string, string) {
	// 1. 先還原 API 雙重轉義的 HTML 實體 (&lt;p&gt; -> <p>)
	s := html.UnescapeString(raw)

	// 2. 將鉅亨網非標準小標題轉為標準 <h4>
	s = reSubhead.ReplaceAllString(s, "<h4>$1</h4>")

	// 3. 將 <figure> 簡化為乾淨的 <img> 與斜體圖說
	s = reFigure.ReplaceAllStringFunc(s, func(m string) string {
		sub := reFigure.FindStringSubmatch(m)
		if len(sub) < 2 {
			return ""
		}
		imgSrc := sub[1]
		caption := ""
		if len(sub) >= 3 && strings.TrimSpace(sub[2]) != "" {
			caption = "<p><em>" + strings.TrimSpace(sub[2]) + "</em></p>"
		}
		return `<p><img src="` + html.EscapeString(imgSrc) + `"></p>` + caption
	})

	// 4. 產出乾淨純文字供 /lite/ 模式使用
	plain := reTags.ReplaceAllString(s, "\n")
	plain = html.UnescapeString(plain)
	plain = strings.TrimSpace(reSpaces.ReplaceAllString(plain, "\n\n"))

	return s, plain
}

func (c Cnyes) Fetch(ctx context.Context, id string) (Feed, error) {
	if id == "" {
		id = "us_stock"
	}

	u := url.URL{
		Scheme:   "https",
		Host:     "api." + "cnyes.com",
		Path:     "/media/api/v1/newslist/category/" + id,
		RawQuery: "limit=20&page=1",
	}

	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return Feed{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36")

	resp, err := c.Client.Do(req)
	if err != nil {
		return Feed{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Feed{}, fmt.Errorf("cnyes status %d", resp.StatusCode)
	}

	var data struct {
		Items struct {
			Data []struct {
				NewsID    int    `json:"newsId"`
				Title     string `json:"title"`
				Summary   string `json:"summary"`
				Content   string `json:"content"`
				PublishAt int64  `json:"publishAt"`
			} `json:"data"`
		} `json:"items"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return Feed{}, err
	}

	var items []Item
	for _, n := range data.Items.Data {
		artURL := url.URL{
			Scheme: "https",
			Host:   "news." + "cnyes.com",
			Path:   "/news/id/" + strconv.Itoa(n.NewsID),
		}
		link := artURL.String()

		summary := strings.TrimSpace(html.UnescapeString(n.Summary))
		if summary == "" {
			summary = n.Title
		}

		var htmlBody, plainText string
		if strings.TrimSpace(n.Content) != "" {
			htmlBody, plainText = cleanCnyesHTML(n.Content)
		} else {
			htmlBody = "<p>" + html.EscapeString(summary) + "</p>"
			plainText = summary
		}

		items = append(items, Item{
			ID:    link,
			Title: n.Title,
			Link:  link,
			Text:  plainText,
			HTML:  htmlBody,
			Time:  time.Unix(n.PublishAt, 0),
		})
	}

	return Feed{
		Title: "鉅亨網 - " + id,
		Link:  "https://news.cnyes.com/news/cat/" + url.PathEscape(id),
		Logo:  cnyesLogo,
		Items: items,
	}, nil
}
