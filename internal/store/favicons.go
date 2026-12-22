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
