package server

// Google Reader compatible API (as implemented by FreshRSS/Miniflux), served
// under /greader/. Clients append "/accounts/ClientLogin" and
// "/reader/api/0/..." to the base URL configured by the user.
//
// yarr tracks a single status per item (unread, read or starred), whereas the
// Google Reader protocol treats "read" and "starred" as independent flags.
// Starred items are therefore reported as both read and starred, and
// read/unread edits never downgrade a starred item.

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nkanaev/yarr/src/server/middleware"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

const (
	grStateRead        = "user/-/state/com.google/read"
	grStateUnread      = "user/-/state/com.google/kept-unread"
	grStateStarred     = "user/-/state/com.google/starred"
	grStateReadingList = "user/-/state/com.google/reading-list"
	grLabelPrefix      = "user/-/label/"
	grItemPrefix       = "tag:google.com,2005:reader/item/"

	// edit-tag and stream/items/contents send one `i` parameter per item
	maxGReaderBodySize = 1 << 20
	grDefaultCount     = 20
	grMaxIDs           = 10000
	grMaxContents      = 1000
	grPostTokenTTL     = time.Hour
)

func writeGRText(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprint(w, body)
}

func grAuthToken(a AuthProvider, username string) string {
	return username + "/" + a.Sign("greader:"+username)
}

// grUser extracts and verifies the "Authorization: GoogleLogin auth=..." token.
func (s *Server) grUser(r *http.Request) (string, bool) {
	if s.Auth == nil {
		return "", false
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "GoogleLogin auth=")
	if !ok {
		return "", false
	}
	name, sig, ok := strings.Cut(token, "/")
	if !ok || !middleware.StringsEqual(sig, s.Auth.Sign("greader:"+name)) {
		return "", false
	}
	return name, true
}

func (s *Server) grNewPostToken() string {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	return ts + "-" + s.Auth.Sign("greader-post:"+ts)
}

func (s *Server) grValidPostToken(token string) bool {
	ts, sig, ok := strings.Cut(token, "-")
	if !ok || !middleware.StringsEqual(sig, s.Auth.Sign("greader-post:"+ts)) {
		return false
	}
	issued, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	age := time.Since(time.Unix(issued, 0))
	return age >= -time.Minute && age <= grPostTokenTTL
}

func (s *Server) handleGReader(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGReaderBodySize)
	if err := r.ParseForm(); err != nil {
		writeGRText(w, http.StatusBadRequest, "Bad Request")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/greader/")

	if path == "accounts/ClientLogin" {
		s.grClientLogin(w, r)
		return
	}

	rest, ok := strings.CutPrefix(path, "reader/api/0/")
	if !ok {
		writeGRText(w, http.StatusNotFound, "Not Found")
		return
	}
	username, ok := s.grUser(r)
	if !ok {
		w.Header().Set("Google-Bad-Token", "true")
		writeGRText(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	// read endpoints
	switch {
	case rest == "token":
		writeGRText(w, http.StatusOK, s.grNewPostToken())
		return
	case rest == "user-info":
		s.grUserInfo(w, username)
		return
	case rest == "tag/list":
		s.grTagList(w, r)
		return
	case rest == "subscription/list":
		s.grSubscriptionList(w, r)
		return
	case rest == "subscription/export":
		s.handleOPMLExport(w, r)
		return
	case rest == "unread-count":
		s.grUnreadCount(w, r)
		return
	case rest == "stream/items/ids":
		s.grItemIDs(w, r)
		return
	case strings.HasPrefix(rest, "stream/contents"):
		stream := strings.TrimPrefix(strings.TrimPrefix(rest, "stream/contents"), "/")
		if stream == "" {
			stream = grStateReadingList
		}
		s.grStreamContents(w, r, stream)
		return
	}

	// write endpoints
	if r.Method != http.MethodPost {
		writeGRText(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}
	if !s.grValidPostToken(r.PostFormValue("T")) {
		w.Header().Set("Google-Bad-Token", "true")
		writeGRText(w, http.StatusBadRequest, "Bad Request: invalid token")
		return
	}
	switch rest {
	case "stream/items/contents":
		s.grItemContents(w, r)
	case "edit-tag":
		s.grEditTag(w, r)
	case "mark-all-as-read":
		s.grMarkAllAsRead(w, r)
	case "subscription/edit":
		s.grSubscriptionEdit(w, r)
	case "subscription/quickadd":
		s.grQuickAdd(w, r)
	case "rename-tag":
		s.grRenameTag(w, r)
	case "disable-tag":
		s.grDisableTag(w, r)
	default:
		writeGRText(w, http.StatusNotFound, "Not Found")
	}
}

func (s *Server) grClientLogin(w http.ResponseWriter, r *http.Request) {
	if s.Auth == nil || !s.Auth.CheckCredentials(r.PostFormValue("Email"), r.PostFormValue("Passwd")) {
		writeGRText(w, http.StatusForbidden, "Error=BadAuthentication\n")
		return
	}
	token := grAuthToken(s.Auth, r.PostFormValue("Email"))
	writeGRText(w, http.StatusOK, fmt.Sprintf("SID=%s\nLSID=null\nAuth=%s\n", token, token))
}

func (s *Server) grUserInfo(w http.ResponseWriter, username string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"userId":        "1",
		"userName":      username,
		"userProfileId": "1",
		"userEmail":     username,
	})
}

// ---- identifiers ----

// grNormalizeStream rewrites "user/<id>/..." to "user/-/...".
func grNormalizeStream(id string) string {
	if rest, ok := strings.CutPrefix(id, "user/"); ok {
		if _, tail, ok := strings.Cut(rest, "/"); ok {
			return "user/-/" + tail
		}
	}
	return id
}

func grItemID(id int64) string {
	return fmt.Sprintf("%s%016x", grItemPrefix, id)
}

// grParseItemID accepts the long hex form, the 16-digit hex form and the short decimal form.
func grParseItemID(s string) (int64, bool) {
	if hex, ok := strings.CutPrefix(s, grItemPrefix); ok {
		id, err := strconv.ParseInt(hex, 16, 64)
		return id, err == nil
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil
}

func grParseItemIDs(values []string, limit int) []int64 {
	ids := make([]int64, 0, len(values))
	for _, v := range values {
		if id, ok := grParseItemID(v); ok {
			ids = append(ids, id)
			if len(ids) >= limit {
				break
			}
		}
	}
	return ids
}

func grFeedStream(id int64) string { return "feed/" + strconv.FormatInt(id, 10) }

func grLabelTitle(stream string) (string, bool) {
	title, ok := strings.CutPrefix(grNormalizeStream(stream), grLabelPrefix)
	return title, ok && title != ""
}

// grFindFeed resolves "feed/<id>" or "feed/<url>".
func grFindFeed(db storage.Storage, stream string) *model.Feed {
	ref := strings.TrimPrefix(stream, "feed/")
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		return db.GetFeed(id)
	}
	for _, feed := range db.ListFeeds() {
		if feed.FeedLink == ref {
			return &feed
		}
	}
	return nil
}

func grFindFolder(db storage.Storage, title string) *model.Folder {
	for _, folder := range db.ListFolders() {
		if folder.Title == title {
			return &folder
		}
	}
	return nil
}

func grFindOrCreateFolder(db storage.Storage, title string) *model.Folder {
	if folder := grFindFolder(db, title); folder != nil {
		return folder
	}
	return db.CreateFolder(title)
}

// ---- listings ----

type grCategory struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type grSubscription struct {
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	Categories    []grCategory `json:"categories"`
	SortID        string       `json:"sortid"`
	FirstItemMsec string       `json:"firstitemmsec"`
	URL           string       `json:"url"`
	HTMLURL       string       `json:"htmlUrl"`
	IconURL       string       `json:"iconUrl"`
}

func (s *Server) grSubscriptionList(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	folders := grFolderTitles(db)
	feeds := db.ListFeeds()
	subs := make([]grSubscription, 0, len(feeds))
	for _, feed := range feeds {
		cats := []grCategory{}
		if feed.FolderId != nil {
			if title, ok := folders[*feed.FolderId]; ok {
				cats = append(cats, grCategory{ID: grLabelPrefix + title, Label: title})
			}
		}
		subs = append(subs, grSubscription{
			ID:            grFeedStream(feed.Id),
			Title:         feed.Title,
			Categories:    cats,
			SortID:        strconv.FormatInt(feed.Id, 10),
			FirstItemMsec: "0",
			URL:           feed.FeedLink,
			HTMLURL:       feed.Link,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
}

func grFolderTitles(db storage.Storage) map[int64]string {
	titles := make(map[int64]string)
	for _, folder := range db.ListFolders() {
		titles[folder.Id] = folder.Title
	}
	return titles
}

func (s *Server) grTagList(w http.ResponseWriter, r *http.Request) {
	tags := []map[string]string{
		{"id": grStateStarred},
		{"id": grStateReadingList},
	}
	for _, folder := range s.db(r).ListFolders() {
		tags = append(tags, map[string]string{"id": grLabelPrefix + folder.Title, "type": "folder"})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) grUnreadCount(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	feeds := make(map[int64]model.Feed)
	for _, feed := range db.ListFeeds() {
		feeds[feed.Id] = feed
	}
	folders := grFolderTitles(db)

	type count struct {
		ID     string `json:"id"`
		Count  int64  `json:"count"`
		Newest string `json:"newestItemTimestampUsec"`
	}
	counts := []count{}
	folderTotals := make(map[string]int64)
	var total int64
	for _, stat := range db.FeedStats() {
		feed, ok := feeds[stat.FeedId]
		if !ok {
			continue
		}
		total += stat.UnreadCount
		counts = append(counts, count{ID: grFeedStream(stat.FeedId), Count: stat.UnreadCount, Newest: "0"})
		if feed.FolderId != nil {
			if title, ok := folders[*feed.FolderId]; ok {
				folderTotals[title] += stat.UnreadCount
			}
		}
	}
	for title, n := range folderTotals {
		counts = append(counts, count{ID: grLabelPrefix + title, Count: n, Newest: "0"})
	}
	counts = append(counts, count{ID: grStateReadingList, Count: total, Newest: "0"})
	writeJSON(w, http.StatusOK, map[string]any{"max": total, "unreadcounts": counts})
}

// ---- streams ----

// grFilter translates a stream id plus xt/it modifiers to a storage filter.
// ok is false when the stream cannot match anything (e.g. unknown label).
func grFilter(db storage.Storage, stream string, exclude, include []string) (model.ItemFilter, bool) {
	var filter model.ItemFilter
	stream = grNormalizeStream(stream)

	switch {
	case stream == grStateReadingList:
	case stream == grStateStarred:
		status := model.STARRED
		filter.Status = &status
	case stream == grStateRead:
		status := model.READ
		filter.Status = &status
	case strings.HasPrefix(stream, "feed/"):
		feed := grFindFeed(db, stream)
		if feed == nil {
			return filter, false
		}
		filter.FeedID = &feed.Id
	case strings.HasPrefix(stream, grLabelPrefix):
		title, _ := grLabelTitle(stream)
		folder := grFindFolder(db, title)
		if folder == nil {
			return filter, false
		}
		filter.FolderID = &folder.Id
	default:
		return filter, false
	}

	if filter.Status == nil {
		for _, tag := range include {
			if grNormalizeStream(tag) == grStateStarred {
				status := model.STARRED
				filter.Status = &status
			}
		}
	}
	if filter.Status == nil {
		for _, tag := range exclude {
			if grNormalizeStream(tag) == grStateRead {
				// starred items are reported as read, so UNREAD excludes them
				status := model.UNREAD
				filter.Status = &status
			}
		}
	}
	return filter, true
}

func grClampCount(v string, def, max int) int {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return min(n, max)
}

// grListItems returns a page of items and the continuation token (if any).
func (s *Server) grListItems(r *http.Request, stream string, maxCount int, withContent bool) ([]model.Item, string) {
	q := r.Form
	n := grClampCount(q.Get("n"), grDefaultCount, maxCount)
	newestFirst := q.Get("r") != "o"

	filter, ok := grFilter(s.db(r), stream, q["xt"], q["it"])
	if !ok {
		return nil, ""
	}
	if c := q.Get("c"); c != "" {
		if id, err := strconv.ParseInt(c, 10, 64); err == nil {
			filter.After = &id
		}
	}
	oldest, _ := strconv.ParseInt(q.Get("ot"), 10, 64)
	newest, _ := strconv.ParseInt(q.Get("nt"), 10, 64)

	items := s.db(r).ListItems(filter, n, newestFirst, withContent)
	fetched := len(items)

	// ot/nt: the stream is date-ordered, so crossing the bound ends the stream
	kept := items[:0]
	exhausted := false
	for _, item := range items {
		ts := item.Date.Unix()
		if newestFirst && oldest > 0 && ts < oldest {
			exhausted = true
			break
		}
		if !newestFirst && newest > 0 && ts > newest {
			exhausted = true
			break
		}
		if (oldest > 0 && ts < oldest) || (newest > 0 && ts > newest) {
			continue
		}
		kept = append(kept, item)
	}

	continuation := ""
	if fetched == n && !exhausted && fetched > 0 {
		continuation = strconv.FormatInt(items[fetched-1].Id, 10)
	}
	return kept, continuation
}

func (s *Server) grItemIDs(w http.ResponseWriter, r *http.Request) {
	stream := r.Form.Get("s")
	if stream == "" {
		stream = grStateReadingList
	}
	items, continuation := s.grListItems(r, stream, grMaxIDs, false)

	type ref struct {
		ID              string   `json:"id"`
		DirectStreamIDs []string `json:"directStreamIds"`
		TimestampUsec   string   `json:"timestampUsec"`
	}
	refs := make([]ref, len(items))
	for i, item := range items {
		refs[i] = ref{
			ID:              strconv.FormatInt(item.Id, 10),
			DirectStreamIDs: []string{grFeedStream(item.FeedId)},
			TimestampUsec:   strconv.FormatInt(item.Date.UnixMicro(), 10),
		}
	}
	resp := map[string]any{"itemRefs": refs}
	if continuation != "" {
		resp["continuation"] = continuation
	}
	writeJSON(w, http.StatusOK, resp)
}

type grLink struct {
	Href string `json:"href"`
	Type string `json:"type,omitempty"`
}

type grItem struct {
	ID            string   `json:"id"`
	CrawlTimeMsec string   `json:"crawlTimeMsec"`
	TimestampUsec string   `json:"timestampUsec"`
	Published     int64    `json:"published"`
	Updated       int64    `json:"updated"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Categories    []string `json:"categories"`
	Alternate     []grLink `json:"alternate"`
	Canonical     []grLink `json:"canonical"` // Fluent Reader reads the link from here
	Enclosure     []grLink `json:"enclosure,omitempty"`
	Summary       struct {
		Direction string `json:"direction"`
		Content   string `json:"content"`
	} `json:"summary"`
	Origin struct {
		StreamID string `json:"streamId"`
		Title    string `json:"title"`
		HTMLURL  string `json:"htmlUrl"`
	} `json:"origin"`
}

func (s *Server) grBuildItems(r *http.Request, items []model.Item) []grItem {
	db := s.db(r)
	feeds := make(map[int64]model.Feed)
	for _, feed := range db.ListFeeds() {
		feeds[feed.Id] = feed
	}
	folders := grFolderTitles(db)

	out := make([]grItem, len(items))
	for i, item := range items {
		gi := &out[i]
		gi.ID = grItemID(item.Id)
		gi.CrawlTimeMsec = strconv.FormatInt(item.Date.UnixMilli(), 10)
		gi.TimestampUsec = strconv.FormatInt(item.Date.UnixMicro(), 10)
		gi.Published = item.Date.Unix()
		gi.Updated = item.Date.Unix()
		gi.Title = item.Title
		gi.Summary.Direction = "ltr"
		gi.Summary.Content = item.Content
		gi.Alternate = []grLink{{Href: item.Link, Type: "text/html"}}
		gi.Canonical = []grLink{{Href: item.Link}}
		for _, media := range item.MediaLinks {
			gi.Enclosure = append(gi.Enclosure, grLink{Href: media.URL, Type: media.Type})
		}

		gi.Categories = []string{grStateReadingList}
		if item.Status != model.UNREAD {
			gi.Categories = append(gi.Categories, grStateRead)
		}
		if item.Status == model.STARRED {
			gi.Categories = append(gi.Categories, grStateStarred)
		}
		gi.Origin.StreamID = grFeedStream(item.FeedId)
		if feed, ok := feeds[item.FeedId]; ok {
			gi.Origin.Title = feed.Title
			gi.Origin.HTMLURL = feed.Link
			if feed.FolderId != nil {
				if title, ok := folders[*feed.FolderId]; ok {
					gi.Categories = append(gi.Categories, grLabelPrefix+title)
				}
			}
		}
	}
	return out
}

func (s *Server) writeGRStream(w http.ResponseWriter, id string, items []grItem, continuation string) {
	now := time.Now()
	resp := map[string]any{
		"direction":   "ltr",
		"id":          id,
		"title":       "Reading List",
		"description": "",
		"self":        []grLink{},
		"updated":     now.Unix(),
		"updatedUsec": strconv.FormatInt(now.UnixMicro(), 10),
		"items":       items,
	}
	if continuation != "" {
		resp["continuation"] = continuation
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) grStreamContents(w http.ResponseWriter, r *http.Request, stream string) {
	stream, err := url.PathUnescape(stream)
	if err != nil {
		writeGRText(w, http.StatusBadRequest, "Bad Request")
		return
	}
	items, continuation := s.grListItems(r, stream, grMaxContents, true)
	s.writeGRStream(w, stream, s.grBuildItems(r, items), continuation)
}

func (s *Server) grItemContents(w http.ResponseWriter, r *http.Request) {
	ids := grParseItemIDs(r.Form["i"], grMaxContents)
	items := []model.Item{}
	if len(ids) > 0 {
		items = s.db(r).ListItems(model.ItemFilter{IDs: &ids}, len(ids), true, true)
	}
	s.writeGRStream(w, grStateReadingList, s.grBuildItems(r, items), "")
}

// ---- mutations ----

func (s *Server) grEditTag(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	has := func(values []string, tag string) bool {
		for _, v := range values {
			if grNormalizeStream(v) == tag {
				return true
			}
		}
		return false
	}
	add, remove := r.Form["a"], r.Form["r"]

	for _, id := range grParseItemIDs(r.Form["i"], grMaxContents) {
		item := db.GetItem(id)
		if item == nil {
			continue
		}
		starred := item.Status == model.STARRED
		read := item.Status != model.UNREAD

		if has(add, grStateRead) {
			read = true
		}
		if has(remove, grStateRead) || has(add, grStateUnread) {
			read = false
		}
		if has(add, grStateStarred) {
			starred = true
		}
		if has(remove, grStateStarred) {
			starred = false
		}

		status := model.UNREAD
		switch {
		case starred:
			status = model.STARRED
		case read:
			status = model.READ
		}
		if status != item.Status {
			db.UpdateItem(id, model.UpdateItemParams{Status: &status})
		}
	}
	writeGRText(w, http.StatusOK, "OK")
}

// grTimestamp normalizes a seconds/ms/µs/ns epoch to a time.
func grTimestamp(raw string) *time.Time {
	ts, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ts <= 0 {
		return nil
	}
	var t time.Time
	switch {
	case ts >= 1e17:
		t = time.Unix(0, ts)
	case ts >= 1e14:
		t = time.UnixMicro(ts)
	case ts >= 1e11:
		t = time.UnixMilli(ts)
	default:
		t = time.Unix(ts, 0)
	}
	t = t.UTC()
	return &t
}

func (s *Server) grMarkAllAsRead(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	stream := grNormalizeStream(r.PostFormValue("s"))
	filter := model.MarkFilter{Before: grTimestamp(r.PostFormValue("ts"))}

	switch {
	case stream == grStateReadingList:
	case strings.HasPrefix(stream, "feed/"):
		feed := grFindFeed(db, stream)
		if feed == nil {
			writeGRText(w, http.StatusNotFound, "Not Found")
			return
		}
		filter.FeedID = &feed.Id
	case strings.HasPrefix(stream, grLabelPrefix):
		title, _ := grLabelTitle(stream)
		folder := grFindFolder(db, title)
		if folder == nil {
			writeGRText(w, http.StatusNotFound, "Not Found")
			return
		}
		filter.FolderID = &folder.Id
	default:
		// other states (e.g. starred) have nothing to mark as read
		writeGRText(w, http.StatusOK, "OK")
		return
	}
	db.MarkItemsRead(filter)
	writeGRText(w, http.StatusOK, "OK")
}

// grSubscribe adds a feed by URL and returns it.
func (s *Server) grSubscribe(r *http.Request, feedURL, title string) (*model.Feed, error) {
	if s.Ingestor == nil {
		return nil, fmt.Errorf("feed ingestor unavailable")
	}
	db := s.db(r)
	link := FeedLink{URL: feedURL, Title: title}
	result, err := s.Ingestor.AddFeed(r.Context(), db, link)
	if err == nil && len(result.Choices) > 0 {
		link = result.Choices[0]
		result, err = s.Ingestor.AddFeed(r.Context(), db, link)
	}
	if err != nil {
		return nil, err
	}
	if result.Feed == nil {
		return nil, fmt.Errorf("no feed found at %s", feedURL)
	}
	return result.Feed, nil
}

func (s *Server) grSubscriptionEdit(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	stream := r.PostFormValue("s")
	title := r.PostFormValue("t")

	var feed *model.Feed
	switch r.PostFormValue("ac") {
	case "subscribe":
		var err error
		feed, err = s.grSubscribe(r, strings.TrimPrefix(stream, "feed/"), title)
		if err != nil {
			log.Printf("greader: subscribe %s: %s", stream, err)
			writeGRText(w, http.StatusBadRequest, "Error: could not subscribe")
			return
		}
	case "unsubscribe":
		feed = grFindFeed(db, stream)
		if feed == nil {
			writeGRText(w, http.StatusNotFound, "Not Found")
			return
		}
		db.DeleteFeed(feed.Id)
		writeGRText(w, http.StatusOK, "OK")
		return
	case "edit":
		feed = grFindFeed(db, stream)
		if feed == nil {
			writeGRText(w, http.StatusNotFound, "Not Found")
			return
		}
	default:
		writeGRText(w, http.StatusBadRequest, "Bad Request")
		return
	}

	params := model.UpdateFeedParams{}
	changed := false
	if title != "" && title != feed.Title {
		params.Title = &title
		changed = true
	}
	for _, label := range r.PostForm["a"] {
		if name, ok := grLabelTitle(label); ok {
			if folder := grFindOrCreateFolder(db, name); folder != nil {
				params.FolderID = model.SetNullable(&folder.Id)
				changed = true
			}
			break // yarr supports a single folder per feed
		}
	}
	if !params.FolderID.Set {
		for _, label := range r.PostForm["r"] {
			name, ok := grLabelTitle(label)
			folder := grFindFolder(db, name)
			if ok && folder != nil && feed.FolderId != nil && *feed.FolderId == folder.Id {
				params.FolderID = model.SetNullable[int64](nil)
				changed = true
			}
		}
	}
	if changed {
		if _, err := db.UpdateFeed(feed.Id, params); err != nil {
			log.Printf("greader: update feed %d: %s", feed.Id, err)
			writeGRText(w, http.StatusInternalServerError, "Error")
			return
		}
	}
	writeGRText(w, http.StatusOK, "OK")
}

func (s *Server) grQuickAdd(w http.ResponseWriter, r *http.Request) {
	feedURL := r.PostFormValue("quickadd")
	feed, err := s.grSubscribe(r, feedURL, "")
	if err != nil {
		log.Printf("greader: quickadd %s: %s", feedURL, err)
		writeJSON(w, http.StatusOK, map[string]any{
			"numResults": 0,
			"query":      feedURL,
			"error":      "could not subscribe",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"numResults": 1,
		"query":      feedURL,
		"streamId":   grFeedStream(feed.Id),
		"streamName": feed.Title,
	})
}

func (s *Server) grRenameTag(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	oldTitle, ok1 := grLabelTitle(r.PostFormValue("s"))
	newTitle, ok2 := grLabelTitle(r.PostFormValue("dest"))
	if !ok1 || !ok2 {
		writeGRText(w, http.StatusBadRequest, "Bad Request")
		return
	}
	folder := grFindFolder(db, oldTitle)
	if folder == nil {
		writeGRText(w, http.StatusNotFound, "Not Found")
		return
	}
	if _, err := db.UpdateFolder(folder.Id, model.UpdateFolderParams{Title: &newTitle}); err != nil {
		writeGRText(w, http.StatusInternalServerError, "Error")
		return
	}
	writeGRText(w, http.StatusOK, "OK")
}

func (s *Server) grDisableTag(w http.ResponseWriter, r *http.Request) {
	db := s.db(r)
	title, ok := grLabelTitle(r.PostFormValue("s"))
	if !ok {
		// states cannot be disabled; ignore like Google Reader did
		writeGRText(w, http.StatusOK, "OK")
		return
	}
	if folder := grFindFolder(db, title); folder != nil {
		db.DeleteFolder(folder.Id)
	}
	writeGRText(w, http.StatusOK, "OK")
}
