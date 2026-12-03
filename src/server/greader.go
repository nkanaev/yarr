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
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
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
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	token, ok := strings.CutPrefix(header, "GoogleLogin auth=")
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

// grPath strips the mount point, plus the "api/greader.php" segment that
// FreshRSS-style clients (e.g. ReadKit) insert, leaving a path such as
// "accounts/ClientLogin" or "reader/api/0/token".
func grPath(urlPath string) string {
	path := strings.TrimPrefix(urlPath, "/greader/")
	return strings.TrimPrefix(path, "api/greader.php/")
}

func grBadToken(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Google-Bad-Token", "true")
	writeGRText(w, status, msg)
}

func (s *Server) handleGReader(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGReaderBodySize)
	// Clients differ in whether they send parameters in the query string, a
	// urlencoded body or a multipart body, so handlers read r.Form, which
	// merges all three.
	err := r.ParseMultipartForm(maxGReaderBodySize)
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		writeGRText(w, http.StatusBadRequest, "Bad Request")
		return
	}

	path := grPath(r.URL.Path)
	if path == "accounts/ClientLogin" {
		s.grClientLogin(w, r)
		return
	}
	if id, ok := strings.CutPrefix(path, "icon/"); ok {
		s.grIcon(w, r, id)
		return
	}
	rest, ok := strings.CutPrefix(path, "reader/api/0/")
	if !ok {
		writeGRText(w, http.StatusNotFound, "Not Found")
		return
	}

	username, ok := s.grUser(r)
	if !ok {
		grBadToken(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	if handler := s.grReadHandler(rest, username); handler != nil {
		handler(w, r)
		return
	}
	handler := s.grWriteHandler(rest)
	switch {
	case handler == nil:
		writeGRText(w, http.StatusNotFound, "Not Found")
	case r.Method != http.MethodPost:
		writeGRText(w, http.StatusMethodNotAllowed, "Method Not Allowed")
	case !s.grValidPostToken(r.Form.Get("T")):
		grBadToken(w, http.StatusBadRequest, "Bad Request: invalid token")
	default:
		handler(w, r)
	}
}

// grReadHandler returns the handler for endpoints that never modify state
// (and therefore need no post token), or nil if rest is not one of them.
func (s *Server) grReadHandler(rest, username string) http.HandlerFunc {
	switch {
	case rest == "token":
		return func(w http.ResponseWriter, r *http.Request) {
			writeGRText(w, http.StatusOK, s.grNewPostToken())
		}
	case rest == "user-info":
		return func(w http.ResponseWriter, r *http.Request) { s.grUserInfo(w, username) }
	case rest == "tag/list":
		return s.grTagList
	case rest == "subscription/list":
		return s.grSubscriptionList
	case rest == "subscription/export":
		return s.handleOPMLExport
	case rest == "unread-count":
		return s.grUnreadCount
	case rest == "stream/items/ids":
		return s.grItemIDs
	case rest == "stream/items/contents":
		return s.grItemContents
	case strings.HasPrefix(rest, "stream/contents"):
		stream := strings.TrimPrefix(rest, "stream/contents")
		return func(w http.ResponseWriter, r *http.Request) {
			s.grStreamContents(w, r, strings.TrimPrefix(stream, "/"))
		}
	}
	return nil
}

// grWriteHandler returns the handler for state-changing endpoints, or nil.
func (s *Server) grWriteHandler(rest string) http.HandlerFunc {
	switch rest {
	case "edit-tag":
		return s.grEditTag
	case "mark-all-as-read":
		return s.grMarkAllAsRead
	case "subscription/edit":
		return s.grSubscriptionEdit
	case "subscription/quickadd":
		return s.grQuickAdd
	case "rename-tag":
		return s.grRenameTag
	case "disable-tag":
		return s.grDisableTag
	}
	return nil
}

func (s *Server) grClientLogin(w http.ResponseWriter, r *http.Request) {
	email, passwd := r.Form.Get("Email"), r.Form.Get("Passwd")
	if s.Auth == nil || !s.Auth.CheckCredentials(email, passwd) {
		writeGRText(w, http.StatusForbidden, "Error=BadAuthentication\n")
		return
	}
	token := grAuthToken(s.Auth, email)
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
			IconURL:       s.grIconURL(r, feed),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
}

// grIconURL returns an absolute, signed URL for the feed's stored icon, or ""
// if it has none. Clients download feed icons without the Authorization
// header, so the URL carries its own signature instead.
func (s *Server) grIconURL(r *http.Request, feed model.Feed) string {
	if feed.Icon == nil || len(*feed.Icon) == 0 {
		return ""
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	id := strconv.FormatInt(feed.Id, 10)
	return fmt.Sprintf("%s://%s%s/greader/icon/%s?sig=%s",
		scheme, r.Host, s.BasePath, id, s.Auth.Sign(grIconSigMsg(id)))
}

func grIconSigMsg(feedID string) string { return "greader-icon:" + feedID }

// grIcon serves a feed's stored icon to a request carrying a valid signature.
func (s *Server) grIcon(w http.ResponseWriter, r *http.Request, rawID string) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || s.Auth == nil ||
		!middleware.StringsEqual(r.Form.Get("sig"), s.Auth.Sign(grIconSigMsg(rawID))) {
		writeGRText(w, http.StatusNotFound, "Not Found")
		return
	}
	feed := s.db(r).GetFeed(id)
	if feed == nil || feed.Icon == nil || len(*feed.Icon) == 0 {
		writeGRText(w, http.StatusNotFound, "Not Found")
		return
	}
	icon := []byte(*feed.Icon)
	w.Header().Set("Content-Type", http.DetectContentType(icon))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(icon)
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
	// ot/nt bound the arrival (crawl) time in seconds, not the publication date
	filter.ArrivedSince = grEpochSeconds(q.Get("ot"))
	filter.ArrivedUntil = grEpochSeconds(q.Get("nt"))

	items := s.db(r).ListItems(filter, n, newestFirst, withContent)
	continuation := ""
	if len(items) == n {
		continuation = strconv.FormatInt(items[n-1].Id, 10)
	}
	return items, continuation
}

func grEpochSeconds(raw string) *time.Time {
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || sec <= 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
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
			TimestampUsec:   strconv.FormatInt(item.DateArrived.UnixMicro(), 10),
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
		gi.CrawlTimeMsec = strconv.FormatInt(item.DateArrived.UnixMilli(), 10)
		gi.TimestampUsec = strconv.FormatInt(item.DateArrived.UnixMicro(), 10)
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
	if stream == "" {
		stream = grStateReadingList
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
	hasTag := func(values []string, tag string) bool {
		return slices.ContainsFunc(values, func(v string) bool {
			return grNormalizeStream(v) == tag
		})
	}
	add, remove := r.Form["a"], r.Form["r"]
	markRead := hasTag(add, grStateRead)
	markUnread := hasTag(remove, grStateRead) || hasTag(add, grStateUnread)
	star := hasTag(add, grStateStarred)
	unstar := hasTag(remove, grStateStarred)

	ids := grParseItemIDs(r.Form["i"], grMaxContents)
	if len(ids) == 0 {
		writeGRText(w, http.StatusOK, "OK")
		return
	}
	for _, item := range db.ListItems(model.ItemFilter{IDs: &ids}, len(ids), true, false) {
		starred := item.Status == model.STARRED
		read := item.Status != model.UNREAD
		if markRead {
			read = true
		}
		if markUnread {
			read = false
		}
		if star {
			starred = true
		}
		if unstar {
			starred = false
		}

		// starred wins over read: yarr cannot store both (see file comment)
		status := model.UNREAD
		switch {
		case starred:
			status = model.STARRED
		case read:
			status = model.READ
		}
		if status != item.Status {
			db.UpdateItem(item.Id, model.UpdateItemParams{Status: &status})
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
	stream := grNormalizeStream(r.Form.Get("s"))
	filter := model.MarkFilter{Before: grTimestamp(r.Form.Get("ts"))}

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
	stream := r.Form.Get("s")
	title := r.Form.Get("t")

	var feed *model.Feed
	switch r.Form.Get("ac") {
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
	for _, label := range r.Form["a"] {
		if name, ok := grLabelTitle(label); ok {
			if folder := grFindOrCreateFolder(db, name); folder != nil {
				params.FolderID = model.SetNullable(&folder.Id)
				changed = true
			}
			break // yarr supports a single folder per feed
		}
	}
	if !params.FolderID.Set {
		for _, label := range r.Form["r"] {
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
	feedURL := r.Form.Get("quickadd")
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
	oldTitle, ok1 := grLabelTitle(r.Form.Get("s"))
	newTitle, ok2 := grLabelTitle(r.Form.Get("dest"))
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
	title, ok := grLabelTitle(r.Form.Get("s"))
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
