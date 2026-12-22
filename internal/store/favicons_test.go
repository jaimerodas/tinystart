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

func TestUserFaviconBelongsToOneUser(t *testing.T) {
	db := newTestDB(t)
	mine := newUser(t, db, "one@example.com")
	theirs := newUser(t, db, "two@example.com")

	for _, image := range []string{"first", "second"} {
		if err := db.SaveUserFavicon(t.Context(), mine.ID, "nas.example:8123", []byte(image)); err != nil {
			t.Fatalf("SaveUserFavicon: %v", err)
		}
	}

	image, err := db.UserFavicon(t.Context(), mine.ID, "nas.example:8123")
	if err != nil || string(image) != "second" {
		t.Errorf("image = %q, %v; want the second one", image, err)
	}
	_, err = db.UserFavicon(t.Context(), theirs.ID, "nas.example:8123")
	assertNotFound(t, err)

	uploaded, err := db.UserFaviconTimes(t.Context(), mine.ID)
	if err != nil || len(uploaded) != 1 || uploaded["nas.example:8123"].IsZero() {
		t.Errorf("uploaded = %v, %v", uploaded, err)
	}
}

func TestDeleteUserFavicon(t *testing.T) {
	db := newTestDB(t)
	user := newUser(t, db, "one@example.com")
	if err := db.SaveUserFavicon(t.Context(), user.ID, "nas.example", []byte("an icon")); err != nil {
		t.Fatalf("SaveUserFavicon: %v", err)
	}

	// Twice, because the second one has nothing to delete and that is fine.
	for range 2 {
		if err := db.DeleteUserFavicon(t.Context(), user.ID, "nas.example"); err != nil {
			t.Fatalf("DeleteUserFavicon: %v", err)
		}
	}
	_, err := db.UserFavicon(t.Context(), user.ID, "nas.example")
	assertNotFound(t, err)
}
