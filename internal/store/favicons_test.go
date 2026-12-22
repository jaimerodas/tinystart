package store

import (
	"testing"
	"time"
)

func TestFaviconReadsBackWhatWasSaved(t *testing.T) {
	db := newTestDB(t)
	fetchedAt := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	if err := db.SaveFavicon(t.Context(), "github.com", []byte("an icon"), fetchedAt); err != nil {
		t.Fatalf("SaveFavicon: %v", err)
	}

	icon, err := db.FaviconByHost(t.Context(), "github.com")
	if err != nil {
		t.Fatalf("FaviconByHost: %v", err)
	}
	if string(icon.Image) != "an icon" || !icon.FetchedAt.Equal(fetchedAt) {
		t.Errorf("icon = %q at %v", icon.Image, icon.FetchedAt)
	}
}

// A site that dropped its icon goes from a row with an image to one without.
func TestSaveFaviconReplacesTheRow(t *testing.T) {
	db := newTestDB(t)
	first := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	for i, image := range [][]byte{[]byte("an icon"), nil} {
		if err := db.SaveFavicon(t.Context(), "github.com", image, first.AddDate(0, i, 0)); err != nil {
			t.Fatalf("SaveFavicon: %v", err)
		}
	}

	icon, err := db.FaviconByHost(t.Context(), "github.com")
	if err != nil {
		t.Fatalf("FaviconByHost: %v", err)
	}
	if len(icon.Image) != 0 || !icon.FetchedAt.Equal(first.AddDate(0, 1, 0)) {
		t.Errorf("icon = %q at %v, want the second save", icon.Image, icon.FetchedAt)
	}
}

func TestFaviconNobodyAskedForIsNotFound(t *testing.T) {
	_, err := newTestDB(t).FaviconByHost(t.Context(), "github.com")
	assertNotFound(t, err)
}
