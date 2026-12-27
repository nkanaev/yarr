package worker

import (
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nkanaev/yarr/src/client"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

const NUM_WORKERS = 4

type Worker struct {
	db      storage.Storage
	client  *http.Client
	pending atomic.Int32
	refresh *time.Ticker
	reflock sync.Mutex
	stopper chan bool
}

func NewWorker(db storage.Storage, client *http.Client) *Worker {
	return &Worker{db: db, client: client}
}

func (w *Worker) FeedsPending() int32 {
	return w.pending.Load()
}

func (w *Worker) StartFeedCleaner() {
	go w.db.DeleteOldItems()
	ticker := time.NewTicker(time.Hour * 24)
	go func() {
		for {
			<-ticker.C
			w.db.DeleteOldItems()
		}
	}()
}

func (w *Worker) FindFeedFavicon(feed model.Feed) {
	icon, err := findFavicon(w.client, feed.Link, feed.FeedLink)
	if err != nil {
		log.Printf("Failed to find favicon for %s (%s): %s", feed.FeedLink, feed.Link, err)
	}
	if icon != nil {
		w.db.UpdateFeed(feed.Id, model.UpdateFeedParams{Icon: model.SetNullable(icon)})
	}
}

func (w *Worker) SetRefreshRate(minute int64) {
	if w.stopper != nil {
		w.refresh.Stop()
		w.refresh = nil
		w.stopper <- true
		w.stopper = nil
	}

	if minute == 0 {
		return
	}

	w.stopper = make(chan bool)
	w.refresh = time.NewTicker(time.Minute * time.Duration(minute))

	go func(fire <-chan time.Time, stop <-chan bool, m int64) {
		log.Printf("auto-refresh %dm: starting", m)
		for {
			select {
			case <-fire:
				log.Printf("auto-refresh %dm: firing", m)
				w.RefreshFeeds()
			case <-stop:
				log.Printf("auto-refresh %dm: stopping", m)
				return
			}
		}
	}(w.refresh.C, w.stopper, minute)
}

func (w *Worker) RefreshFeeds() {
	w.reflock.Lock()
	defer w.reflock.Unlock()

	if w.pending.Load() > 0 {
		log.Print("Refreshing already in progress")
		return
	}

	feeds := w.db.ListFeeds()
	if len(feeds) == 0 {
		log.Print("Nothing to refresh")
		return
	}

	log.Print("Refreshing feeds")
	w.pending.Store(int32(len(feeds)))
	go w.refresher(feeds)
}

type refreshResult struct {
	feedID int64
	items  []model.Item
	state  *client.State
	err    error
}

func (w *Worker) refresher(feeds []model.Feed) {
	srcqueue := make(chan model.Feed, len(feeds))
	dstqueue := make(chan refreshResult)

	for range NUM_WORKERS {
		go w.worker(srcqueue, dstqueue)
	}

	for _, feed := range feeds {
		srcqueue <- feed
	}
	for range feeds {
		result := <-dstqueue
		params := model.UpdateFeedStateParams{LastError: new("")}
		switch {
		case result.err != nil:
			params.LastError = new(result.err.Error())
		case len(result.items) > 0 && !w.db.CreateItems(result.items):
			params.LastError = new("failed to store articles")
		case result.state != nil:
			params.HTTPEtag = &result.state.ETag
			params.HTTPLastModified = &result.state.LastModified
			params.LastRefreshed = new(time.Now().UTC())
		}
		if _, err := w.db.UpdateFeedState(result.feedID, params); err != nil {
			log.Printf("Failed to update feed state for %d: %s", result.feedID, err)
		}
		w.pending.Add(-1)
	}
	close(srcqueue)
	close(dstqueue)

	log.Printf("Finished refreshing %d feeds", len(feeds))
}

func (w *Worker) worker(srcqueue <-chan model.Feed, dstqueue chan<- refreshResult) {
	for feed := range srcqueue {
		result := refreshResult{feedID: feed.Id}
		result.items, result.state, result.err = listItems(w.client, feed)
		if len(result.items) > 0 && feed.Icon == nil {
			w.FindFeedFavicon(feed)
		}
		dstqueue <- result
	}
}
