package tg2rss

import (
	"context"
	"time"
)

type Item struct {
	ID, Title, Link, HTML string
	Text                  string
	Images                []string
	Time                  time.Time
}

type Feed struct {
	Title string
	Link  string
	Logo  string
	Items []Item
}

// Source: 新增 Discord 等平台只需實作此介面並在 main.go 註冊。
type Source interface {
	Name() string
	Fetch(ctx context.Context, id string) (Feed, error)
}
