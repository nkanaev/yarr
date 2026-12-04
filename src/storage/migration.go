package storage

import (
	"database/sql"
	"fmt"
	"log"
	"log/slog"
	"strconv"
	"time"
)

var migrations = []func(*sql.Tx) error{
	m01_initial,
	m02_feed_states_and_errors,
	m03_on_delete_actions,
	m04_item_podcasturl,
	m05_move_description_to_content,
	m06_fill_missing_dates,
	m07_add_feed_size,
	m08_normalize_datetime,
	m09_change_item_index,
	m10_add_item_medialinks,
	m11_add_instapaper_saved,
	m12_add_filters,
	m13_add_item_date_opened,
	m14_feed_health_since,
	m15_clear_unsafe_links,
}

var maxVersion = int64(len(migrations))

func migrate(db *sql.DB) error {
	var version int64
	if err := db.QueryRow("pragma user_version").Scan(&version); err != nil {
		return err
	}

	if version >= maxVersion {
		return nil
	}

	log.Printf("db version is %d. migrating to %d", version, maxVersion)

	for v := version + 1; v <= maxVersion; v++ {
		// Migrations altering schema using a sequence of steps due to SQLite limitations.
		// Must come with `pragma foreign_key_check` at the end. See:
		// "Making Other Kinds Of Table Schema Changes"
		// https://www.sqlite.org/lang_altertable.html
		trickyAlteration := (v == 3)

		log.Printf("[migration:%d] starting", v)

		if trickyAlteration {
			_, _ = db.Exec("pragma foreign_keys=off;")
		}

		err := migrateVersion(v, db)

		if trickyAlteration {
			_, _ = db.Exec("pragma foreign_keys=on;")
		}

		if err != nil {
			return err
		}

		log.Printf("[migration:%d] done", v)
	}
	return nil
}

func migrateVersion(v int64, db *sql.DB) error {
	var err error
	var tx *sql.Tx
	migratefunc := migrations[v-1]
	if tx, err = db.Begin(); err != nil {
		slog.Error(fmt.Sprintf("[migration:%d] failed to start transaction", v))
		return err
	}
	if err = migratefunc(tx); err != nil {
		slog.Error(fmt.Sprintf("[migration:%d] failed to migrate", v))
		_ = tx.Rollback()
		return err
	}
	if _, err = tx.Exec(fmt.Sprintf("pragma user_version = %d", v)); err != nil {
		slog.Error(fmt.Sprintf("[migration:%d] failed to bump version", v))
		_ = tx.Rollback()
		return err
	}
	if err = tx.Commit(); err != nil {
		slog.Error(fmt.Sprintf("[migration:%d] failed to commit changes", v))
		return err
	}
	return nil
}

func m01_initial(tx *sql.Tx) error {
	sql := `
		create table if not exists folders (
		 id             integer primary key autoincrement,
		 title          text not null,
		 is_expanded    boolean not null default false
		);

		create unique index if not exists idx_folder_title on folders(title);

		create table if not exists feeds (
		 id             integer primary key autoincrement,
		 folder_id      references folders(id),
		 title          text not null,
		 description    text,
		 link           text,
		 feed_link      text not null,
		 icon           blob
		);

		create index if not exists idx_feed_folder_id on feeds(folder_id);
		create unique index if not exists idx_feed_feed_link on feeds(feed_link);

		create table if not exists items (
		 id             integer primary key autoincrement,
		 guid           string not null,
		 feed_id        references feeds(id),
		 title          text,
		 link           text,
		 description    text,
		 content        text,
		 author         text,
		 date           datetime,
		 date_updated   datetime,
		 date_arrived   datetime,
		 status         integer,
		 image          text,
		 search_rowid   integer
		);

		create index if not exists idx_item_feed_id on items(feed_id);
		create index if not exists idx_item_status  on items(status);
		create index if not exists idx_item_search_rowid on items(search_rowid);
		create unique index if not exists idx_item_guid on items(feed_id, guid);

		create table if not exists settings (
		 key            string primary key,
		 val            blob
		);

		create virtual table if not exists search using fts4(title, description, content);

		create trigger if not exists del_item_search after delete on items begin
		  delete from search where rowid = old.search_rowid;
		end;
	`
	_, err := tx.Exec(sql)
	return err
}

func m02_feed_states_and_errors(tx *sql.Tx) error {
	sql := `
		create table if not exists http_states (
		 feed_id        references feeds(id) unique,
		 last_refreshed datetime not null,

		 -- http header fields --
		 last_modified  string not null,
		 etag           string not null
		);

		create table if not exists feed_errors (
		 feed_id        references feeds(id) unique,
		 error          string
		);
	`
	_, err := tx.Exec(sql)
	return err
}

func m03_on_delete_actions(tx *sql.Tx) error {
	sql := `
		-- 01. create altered tables
		create table if not exists new_feeds (
		 id             integer primary key autoincrement,
		 folder_id      references folders(id) on delete set null,
		 title          text not null,
		 description    text,
		 link           text,
		 feed_link      text not null,
		 icon           blob
		);
		create table if not exists new_items (
		 id             integer primary key autoincrement,
		 guid           string not null,
		 feed_id        references feeds(id) on delete cascade,
		 title          text,
		 link           text,
		 description    text,
		 content        text,
		 author         text,
		 date           datetime,
		 date_updated   datetime,
		 date_arrived   datetime,
		 status         integer,
		 image          text,
		 search_rowid   integer
		);
		create table if not exists new_http_states (
		 feed_id        references feeds(id) on delete cascade unique,
		 last_refreshed datetime not null,
		 last_modified  string not null,
		 etag           string not null
		);
		create table if not exists new_feed_errors (
		 feed_id        references feeds(id) on delete cascade unique,
		 error          string
		);

		-- 02. transfer data into new tables
		insert into new_feeds select * from feeds;
		insert into new_items select * from items;
		insert into new_http_states select * from http_states;
		insert into new_feed_errors select * from feed_errors;

		-- 03. drop old tables
		drop table feeds;
		drop table items;
		drop table http_states;
		drop table feed_errors;

		-- 04. rename new tables
		alter table new_feeds rename to feeds;
		alter table new_items rename to items;
		alter table new_http_states rename to http_states;
		alter table new_feed_errors rename to feed_errors;

		-- 05. reconstruct indexes & triggers
		create index if not exists idx_feed_folder_id on feeds(folder_id);
		create unique index if not exists idx_feed_feed_link on feeds(feed_link);
		create index if not exists idx_item_feed_id on items(feed_id);
		create index if not exists idx_item_status  on items(status);
		create index if not exists idx_item_search_rowid on items(search_rowid);
		create unique index if not exists idx_item_guid on items(feed_id, guid);
		create trigger if not exists del_item_search after delete on items begin
		  delete from search where rowid = old.search_rowid;
		end;

		-- 06. check consistency
		pragma foreign_key_check;
	`
	_, err := tx.Exec(sql)
	return err
}

func m04_item_podcasturl(tx *sql.Tx) error {
	sql := `
		alter table items add column podcast_url text
	`
	_, err := tx.Exec(sql)
	return err
}

func m05_move_description_to_content(tx *sql.Tx) error {
	sql := `
		update items set content=description
		where length(content) = 0 or content is null
	`
	_, err := tx.Exec(sql)
	return err
}

func m06_fill_missing_dates(tx *sql.Tx) error {
	sql := `
		update items set date = 0 where date is null;
	`
	_, err := tx.Exec(sql)
	return err
}

func m07_add_feed_size(tx *sql.Tx) error {
	sql := `
		create table if not exists feed_sizes (
		 feed_id        references feeds(id) on delete cascade unique,
		 size           integer not null default 0
		);
	`
	_, err := tx.Exec(sql)
	return err
}

func m08_normalize_datetime(tx *sql.Tx) error {
	rows, err := tx.Query(`select id, date_arrived from items;`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var dateArrived time.Time
		err = rows.Scan(&id, &dateArrived)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`update items set date_arrived = ? where id = ?;`, dateArrived.UTC(), id)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(`update items set date = strftime('%Y-%m-%d %H:%M:%f', date);`)
	return err
}

func m09_change_item_index(tx *sql.Tx) error {
	sql := `
        drop index if exists idx_item_status;
		create index if not exists idx_item__date_id_status on items(date,id,status);
	`
	_, err := tx.Exec(sql)
	return err
}

func m10_add_item_medialinks(tx *sql.Tx) error {
	sql := `
		alter table items add column media_links json;
		update items set media_links = case
			when coalesce(image, '') != '' and coalesce(podcast_url, '') != ''
			then json_array(json_object('type', 'image', 'url', image), json_object('type', 'audio', 'url', podcast_url))

			when coalesce(image, '') != ''
			then json_array(json_object('type', 'image', 'url', image))

			when coalesce(podcast_url, '') != ''
			then json_array(json_object('type', 'audio', 'url', podcast_url))

			else null
		end;
		alter table items drop column image;
		alter table items drop column podcast_url;
	`
	_, err := tx.Exec(sql)
	return err
}

func m11_add_instapaper_saved(tx *sql.Tx) error {
	_, err := tx.Exec(`alter table items add column instapaper_saved boolean not null default 0`)
	return err
}

func m12_add_filters(tx *sql.Tx) error {
	sql := `
		create table if not exists filters (
		 id         integer primary key autoincrement,
		 action     text not null,
		 keyword    text not null,
		 feed_id    references feeds(id) on delete cascade,
		 created_at datetime not null
		);
		create index if not exists idx_filter_feed_id on filters(feed_id);
	`
	_, err := tx.Exec(sql)
	return err
}

// When an article was first opened to read (in the reader, read in place on
// a triage card, or opened at its source). Feed health weighs it against what
// arrived: a feed whose articles are always marked read unopened is noise.
func m13_add_item_date_opened(tx *sql.Tx) error {
	_, err := tx.Exec(`alter table items add column date_opened datetime`)
	return err
}

// When feed health began recording opens (unix seconds). Articles from before
// it have no opens on record, so counting them would call every feed
// skipped; the report starts here. Not a user setting: UpdateSettings
// ignores keys without a default, so a client can't move it.
func m14_feed_health_since(tx *sql.Tx) error {
	_, err := tx.Exec(`insert or ignore into settings (key, val) values ('feed_health_since', ?)`,
		strconv.FormatInt(time.Now().Unix(), 10))
	return err
}

// Item and site links were stored as feeds sent them, so a feed could plant
// a javascript: link behind Open original. Clear the ones safeLink rejects.
// The LIKE prefilter keeps this cheap: nearly every link is http(s).
// Feeds whose feed_link is unsafe are left alone (it can't be blanked under
// the unique constraint, never fetches, and the UI won't link it).
func m15_clear_unsafe_links(tx *sql.Tx) error {
	for _, table := range []string{"items", "feeds"} {
		rows, err := tx.Query(`select id, link from ` + table + `
			where link != '' and link not like 'http://%' and link not like 'https://%'`)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			var link string
			if err := rows.Scan(&id, &link); err != nil {
				rows.Close()
				return err
			}
			if safeLink(link) == "" {
				ids = append(ids, id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, id := range ids {
			if _, err := tx.Exec(`update `+table+` set link = '' where id = ?`, id); err != nil {
				return err
			}
		}
	}
	return nil
}
