package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pngIcon is enough of a PNG for http.DetectContentType to call it one.
const pngIcon = "\x89PNG\r\n\x1a\n the rest of an icon"

// fakeIcons stands in for DuckDuckGo's icon service.
type fakeIcons struct {
	mu     sync.Mutex
	status int
	body   string
	asked  []string
}

// useFakeIcons points the server at a fake icon service that has an icon for
// every host until a test says otherwise.
func (ts *testServer) useFakeIcons() *fakeIcons {
	ts.t.Helper()
	icons := &fakeIcons{status: http.StatusOK, body: pngIcon}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		icons.mu.Lock()
		defer icons.mu.Unlock()
		icons.asked = append(icons.asked, r.URL.Path)
		w.WriteHeader(icons.status)
		w.Write([]byte(icons.body)) //nolint:errcheck // a test server writing to a test client
	}))
	ts.t.Cleanup(server.Close)
	ts.app.cfg.FaviconURL = server.URL
	return icons
}

func (f *fakeIcons) answer(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *fakeIcons) assertAsked(t *testing.T, want ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.asked, want) {
		t.Errorf("the icon service was asked for %q, want %q", f.asked, want)
	}
}

func (r *response) assertIcon(body string) {
	r.t.Helper()
	r.assertStatus(http.StatusOK)
	if r.body != body {
		r.t.Errorf("icon = %q, want %q", r.body, body)
	}
}

func TestFaviconRequiresAuthentication(t *testing.T) {
	ts := newTestServer(t)
	icons := ts.useFakeIcons()

	if resp := ts.get("/favicons/github.com"); resp.StatusCode == http.StatusOK {
		t.Error("a signed-out visitor got an icon")
	}
	icons.assertAsked(t)
}

func TestFaviconIsFetchedOnceAndKept(t *testing.T) {
	ts, _ := startPageServer(t)
	icons := ts.useFakeIcons()

	for range 2 {
		resp := ts.get("/favicons/GitHub.com")
		resp.assertIcon(pngIcon)
		if got := resp.Header.Get("Content-Type"); got != "image/png" {
			t.Errorf("Content-Type = %q", got)
		}
	}
	icons.assertAsked(t, "/ip3/github.com.ico")
}

func TestFaviconRemembersASiteWithoutOneForAWeek(t *testing.T) {
	ts, _ := startPageServer(t)
	icons := ts.useFakeIcons()
	icons.answer(http.StatusNotFound, pngIcon) // DuckDuckGo sends a placeholder with its 404

	ts.get("/favicons/plain.example").assertStatus(http.StatusNotFound)
	ts.get("/favicons/plain.example").assertStatus(http.StatusNotFound)
	icons.assertAsked(t, "/ip3/plain.example.ico")

	icons.answer(http.StatusOK, pngIcon)
	ts.clock.advance(8 * 24 * time.Hour)
	ts.get("/favicons/plain.example").assertIcon(pngIcon)
}

func TestFaviconTriesAgainAfterTheServiceFails(t *testing.T) {
	ts, _ := startPageServer(t)
	icons := ts.useFakeIcons()
	icons.answer(http.StatusBadGateway, "")

	resp := ts.get("/favicons/github.com")
	resp.assertStatus(http.StatusNotFound)
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q: the browser would keep the blank", got)
	}

	icons.answer(http.StatusOK, pngIcon)
	ts.get("/favicons/github.com").assertIcon(pngIcon)
}

func TestFaviconIsRefreshedAfterAMonth(t *testing.T) {
	ts, _ := startPageServer(t)
	icons := ts.useFakeIcons()
	ts.get("/favicons/github.com").assertIcon(pngIcon)

	icons.answer(http.StatusOK, pngIcon+" redesigned")
	ts.clock.advance(29 * 24 * time.Hour)
	ts.get("/favicons/github.com").assertIcon(pngIcon)

	ts.clock.advance(2 * 24 * time.Hour)
	ts.get("/favicons/github.com").assertIcon(pngIcon + " redesigned")
}

func TestFaviconKeepsTheOldIconWhenARefreshFails(t *testing.T) {
	ts, _ := startPageServer(t)
	icons := ts.useFakeIcons()
	ts.get("/favicons/github.com").assertIcon(pngIcon)

	icons.answer(http.StatusBadGateway, "")
	ts.clock.advance(31 * 24 * time.Hour)
	ts.get("/favicons/github.com").assertIcon(pngIcon)
}

// Only an image is ever served from this origin. An SVG is not one here: it
// can carry a script, which would run as this app if somebody opened it.
func TestFaviconServesOnlyBitmaps(t *testing.T) {
	for name, body := range map[string]string{
		"html":    "<!DOCTYPE html><script>alert(1)</script>",
		"svg":     `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"empty":   "",
		"too big": pngIcon + strings.Repeat("x", maxFaviconBytes),
	} {
		t.Run(name, func(t *testing.T) {
			ts, _ := startPageServer(t)
			ts.useFakeIcons().answer(http.StatusOK, body)

			resp := ts.get("/favicons/odd.example")
			resp.assertStatus(http.StatusNotFound)
			if strings.Contains(resp.body, "alert") {
				t.Error("what the service sent was passed on")
			}
		})
	}
}

func TestFaviconNeverAsksAboutAnInternalHost(t *testing.T) {
	ts, _ := startPageServer(t)
	icons := ts.useFakeIcons()

	for _, host := range []string{"", "localhost", "nas", "192.168.1.10", "[::1]", "a.example/..%2f", "a.example%3fx"} {
		ts.get("/favicons/" + host).assertStatus(http.StatusNotFound)
	}
	icons.assertAsked(t)
}

// People leave a start page fast. The fetch has to outlive the request, or a
// slow icon is dropped on every visit and never stored.
func TestFaviconIsKeptWhenTheVisitorLeavesEarly(t *testing.T) {
	ts, _ := startPageServer(t)
	ts.useFakeIcons()

	gone, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(gone, http.MethodGet, "/favicons/github.com", nil)
	req.SetPathValue("host", "github.com")
	ts.app.handleFavicon().ServeHTTP(httptest.NewRecorder(), req)

	if _, err := ts.db.FaviconByHost(t.Context(), "github.com"); err != nil {
		t.Errorf("the icon was not kept: %v", err)
	}
}

func TestStartPageDrawsAnIconBesideEachTile(t *testing.T) {
	ts, user := startPageServer(t)
	group := ts.newGroup(user.ID, "Daily", 1)
	ts.newItem(user.ID, group.ID, "GitHub", "https://github.com:8443/jaimerodas?tab=stars")

	ts.get("/").assertStatus(http.StatusOK).assertContains(`<img src="/favicons/github.com" alt=""`)
}
