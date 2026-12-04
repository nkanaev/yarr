package tg2rss

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

type Rule struct {
	Channel string `json:"channel"` // "*" 代表全部
	Block   string `json:"block"`   // 命中即丟棄
	Alert   string `json:"alert"`   // 命中即推播
	bre     *regexp.Regexp
	are     *regexp.Regexp
}

// Rules is the content of rules.json: filtering rules plus the optional
// Telegram bot used for alert notifications.
type Rules struct {
	BotToken string `json:"bot_token"`
	ChatID   string `json:"chat_id"`
	Rules    []Rule `json:"rules"`
}

// loadRules reads path. A missing file yields empty rules; a malformed file
// or invalid regexp is an error (never a panic, since we may be embedded).
func loadRules(path string) (Rules, error) {
	var r Rules
	if path == "" {
		return r, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, r.compile()
}

func (c *Rules) compile() error {
	for i := range c.Rules {
		r := &c.Rules[i]
		var err error
		if r.Block != "" {
			if r.bre, err = regexp.Compile(r.Block); err != nil {
				return fmt.Errorf("rule %d block: %w", i, err)
			}
		}
		if r.Alert != "" {
			if r.are, err = regexp.Compile(r.Alert); err != nil {
				return fmt.Errorf("rule %d alert: %w", i, err)
			}
		}
	}
	return nil
}

func (s *Server) applyRules(ch string, in []Item) []Item {
	out := make([]Item, 0, len(in))
	for _, it := range in {
		drop := false
		for _, r := range s.rules.Rules {
			if r.Channel != "*" && r.Channel != ch {
				continue
			}
			if r.bre != nil && r.bre.MatchString(it.Text) {
				drop = true
				break
			}
			if r.are != nil && r.are.MatchString(it.Text) {
				s.notify(it)
			}
		}
		if !drop {
			out = append(out, it)
		}
	}
	return out
}

func (s *Server) notify(it Item) {
	if s.rules.BotToken == "" {
		return
	}
	if _, loaded := s.seen.LoadOrStore(it.ID, true); loaded {
		return
	}
	go func() {
		txt := "🔔 " + it.Title + "\n" + it.Link
		s.client.PostForm("https://api.telegram.org/bot"+s.rules.BotToken+"/sendMessage",
			url.Values{"chat_id": {s.rules.ChatID}, "text": {strings.TrimSpace(txt)}})
	}()
}
