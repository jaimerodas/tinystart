package store

import (
	"context"
	"time"
)

// Favicon is the icon of one site. It is keyed by host and not by tile: tiles
// on the same site share it, and an import, which deletes every tile and
// makes new ones, does not lose it.
type Favicon struct {
	// Image is empty for a site that has no icon. That is an answer worth
	// keeping, or every visit to the page asks again.
	Image     []byte
	FetchedAt time.Time
}

func (db *DB) FaviconByHost(ctx context.Context, host string) (*Favicon, error) {
	var icon Favicon
	err := db.sql.QueryRowContext(ctx,
		`SELECT image, fetched_at FROM favicons WHERE host = ?`, host).
		Scan(&icon.Image, (*railsTime)(&icon.FetchedAt))
	if err != nil {
		return nil, notFound(err)
	}
	return &icon, nil
}

// SaveFavicon stores what was found for a host, over whatever was there.
func (db *DB) SaveFavicon(ctx context.Context, host string, image []byte, fetchedAt time.Time) error {
	_, err := db.sql.ExecContext(ctx,
		`INSERT INTO favicons (host, image, fetched_at) VALUES (?, ?, ?)
		 ON CONFLICT (host) DO UPDATE SET image = excluded.image, fetched_at = excluded.fetched_at`,
		host, image, railsTime(fetchedAt))
	return err
}

// The icons a user uploaded. They are apart from the ones above because those
// are shared: with one table, one person's picture for a site is everyone's.
//
// host can carry a port here. Two services on one machine often differ in
// nothing else.

func (db *DB) UserFavicon(ctx context.Context, userID int64, host string) ([]byte, error) {
	var image []byte
	err := db.sql.QueryRowContext(ctx,
		`SELECT image FROM user_favicons WHERE user_id = ? AND host = ?`, userID, host).Scan(&image)
	return image, notFound(err)
}

// UserFaviconTimes is every host the user uploaded an icon for, and when.
func (db *DB) UserFaviconTimes(ctx context.Context, userID int64) (map[string]time.Time, error) {
	rows, err := db.sql.QueryContext(ctx,
		`SELECT host, updated_at FROM user_favicons WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	uploaded := map[string]time.Time{}
	for rows.Next() {
		var host string
		var at time.Time
		if err := rows.Scan(&host, (*railsTime)(&at)); err != nil {
			return nil, err
		}
		uploaded[host] = at
	}
	return uploaded, rows.Err()
}

func (db *DB) SaveUserFavicon(ctx context.Context, userID int64, host string, image []byte) error {
	_, err := db.sql.ExecContext(ctx,
		`INSERT INTO user_favicons (user_id, host, image, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (user_id, host) DO UPDATE SET image = excluded.image, updated_at = excluded.updated_at`,
		userID, host, image, railsTime(utcNow()))
	return err
}

// DeleteUserFavicon goes back to the site's own icon. Deleting nothing is not
// an error.
func (db *DB) DeleteUserFavicon(ctx context.Context, userID int64, host string) error {
	_, err := db.sql.ExecContext(ctx,
		`DELETE FROM user_favicons WHERE user_id = ? AND host = ?`, userID, host)
	return err
}
