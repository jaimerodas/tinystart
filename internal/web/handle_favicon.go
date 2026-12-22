package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jaimerodas/tinystart/internal/store"
)

// The icons beside the tiles. They come from DuckDuckGo's icon service, and
// the server asks for them, not the browser: DuckDuckGo sees host names from
// one address, and never who has which links.
//
// Nothing fills the table ahead of time. The first page that draws a site's
// icon is what fetches it, so an import and an edited URL need no code here.

// defaultFaviconURL is the icon service. It has one fixed address, so no tile
// can make this server send a request to a host of its choice.
const defaultFaviconURL = "https://icons.duckduckgo.com"

const (
	faviconTimeout  = 5 * time.Second
	maxFaviconBytes = 256 * 1024

	// How long an answer is good for. A site without an icon is asked about
	// more often, because a new site gets one sooner than an old one redesigns.
	faviconMaxAge   = 30 * 24 * time.Hour
	noFaviconMaxAge = 7 * 24 * time.Hour
)

// publicHost is a name with a dot in it whose last part starts with a letter.
// That leaves out localhost, a machine on the local network and an IP address:
// the icon service knows nothing about them, and they are nobody's business.
var publicHost = regexp.MustCompile(`^([a-z0-9-]+\.)+[a-z][a-z0-9-]*$`)

// faviconPath is where the start page finds the icon for a tile.
func faviconPath(itemURL string) string {
	parsed, err := url.Parse(itemURL)
	if err != nil {
		return "/favicons/"
	}
	return "/favicons/" + parsed.Hostname()
}

// handleFavicon is GET /favicons/{host}. A site without an icon is a 404, and
// the page leaves the space beside its tile blank.
func (s *Server) handleFavicon() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Not the request's own cancellation. People leave a start page fast,
		// and a slow icon must still be there on the next visit.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), faviconTimeout)
		defer cancel()

		host := strings.ToLower(r.PathValue("host"))
		if !publicHost.MatchString(host) {
			writeFavicon(w, nil)
			return
		}

		icon, err := s.db.FaviconByHost(ctx, host)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.serverError(w, r, err)
			return
		}
		if icon != nil && s.now().Before(faviconExpiry(icon)) {
			writeFavicon(w, icon.Image)
			return
		}

		image, err := s.fetchFavicon(ctx, host)
		if err != nil {
			s.log.WarnContext(ctx, "fetching a favicon", "error", err, "host", host)
			if icon != nil {
				writeFavicon(w, icon.Image)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := s.db.SaveFavicon(ctx, host, image, s.now()); err != nil {
			s.log.ErrorContext(ctx, "saving a favicon", "error", err, "host", host)
		}
		writeFavicon(w, image)
	})
}

func faviconExpiry(icon *store.Favicon) time.Time {
	if len(icon.Image) == 0 {
		return icon.FetchedAt.Add(noFaviconMaxAge)
	}
	return icon.FetchedAt.Add(faviconMaxAge)
}

// fetchFavicon asks the icon service. No image and no error means the site has
// no icon this app can show. An error means nobody knows, so ask again later.
func (s *Server) fetchFavicon(ctx context.Context, host string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.FaviconURL+"/ip3/"+host+".ico", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// The 404 has a placeholder image in it, which is not the site's icon.
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the icon service answered %d", resp.StatusCode)
	}

	image, err := io.ReadAll(io.LimitReader(resp.Body, maxFaviconBytes+1))
	if err != nil {
		return nil, err
	}
	// The bytes say what they are, not the header beside them. SVG is not on
	// DetectContentType's list, and that is right: an SVG can carry a script,
	// and this one would run on our origin.
	if len(image) > maxFaviconBytes || !strings.HasPrefix(http.DetectContentType(image), "image/") {
		return nil, nil
	}
	return image, nil
}

// writeFavicon serves an icon, or a 404 when there is none. The browser keeps
// either answer for a day.
func writeFavicon(w http.ResponseWriter, image []byte) {
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if len(image) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(image))
	w.Write(image) //nolint:errcheck // nothing to do if the browser hangs up
}
