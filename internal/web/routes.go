package web

import (
	"maps"
	"net/http"
	"slices"
)

// addRoutes lists every URL this app answers, in one function, on purpose:
// there is exactly one place to look to find out what the surface is, and a
// route that is not here does not exist.
//
// The patterns are net/http's own, method and path in one string, matched by
// specificity rather than by declaration order — so "/passwords/new" wins over
// "/passwords/{token}" without anything having to be arranged.
func addRoutes(mux *http.ServeMux, s *Server) {
	// Health check. kamal-proxy polls it. logRequests keeps it out of the log.
	mux.HandleFunc("GET "+healthCheckPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n")) //nolint:errcheck // nothing to do if the prober hangs up
	})

	// Fingerprinted CSS and JavaScript, and the handful of files Rails served
	// straight out of public/ at the root.
	mux.Handle("GET /assets/", s.assets.handleAsset())
	// Sorted so registration is deterministic: ServeMux does not care, but a
	// test that prints the routes does, and so does anyone reading a diff.
	for _, path := range slices.Sorted(maps.Keys(s.assets.public)) {
		mux.Handle("GET "+path, s.handlePublicFile(path))
	}

	// Sign in and out. new and create are the two pages an anonymous visitor
	// can reach, at /sign_in to match /sign_up. destroy is behind the wall,
	// because signing out is something only a signed-in person can do — it
	// stays at /session, reached through the hidden _method field on the
	// header's log-out button.
	mux.Handle("GET /sign_in", s.handleSessionNew())
	mux.Handle("POST /sign_in", s.rateLimited(s.signIn, s.handleSessionCreate()))
	mux.Handle("DELETE /session", s.requireAuthentication(s.handleSessionDestroy()))
	// ServeMux only sends 405 on its own when no other pattern matches the
	// request. The catch-all "/" below matches every path and method, so
	// without this line a wrong method on /session would fall through to the
	// 404 page instead. This bare pattern matches every method, but the
	// method-specific pattern above wins for DELETE — see the ServeMux docs
	// on precedence.
	mux.Handle("/session", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "DELETE")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}))

	// The page moved to /sign_in in August 2026. Bookmarks still point here.
	mux.Handle("GET /session/new", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := "/sign_in"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	}))

	// Sign up makes the first user, the admin. Once anyone exists, both
	// actions are a 404: everyone else gets in by invitation.
	mux.Handle("GET /sign_up", s.handleUserNew())
	mux.Handle("POST /sign_up", s.rateLimited(s.signUp, s.handleUserCreate()))

	// Accepting an invitation, by the link in the mail. Open, like the
	// password reset: the person following it has no account to sign in to
	// yet.
	mux.Handle("GET /invitations/{token}", s.handleInvitationShow())
	mux.Handle("POST /invitations/{token}", s.handleInvitationAccept())

	// Password reset. Every action is open: the whole point is to be usable by
	// someone who cannot sign in. PUT and PATCH are the same handler because
	// the form says method="put" through _method and a Turbo submission says
	// PATCH.
	mux.Handle("GET /passwords/new", s.handlePasswordNew())
	mux.Handle("POST /passwords", s.handlePasswordCreate())
	mux.Handle("GET /passwords/{token}/edit", s.handlePasswordEdit())
	mux.Handle("PUT /passwords/{token}", s.handlePasswordUpdate())
	mux.Handle("PATCH /passwords/{token}", s.handlePasswordUpdate())

	// The start page. "/{$}" is the root and only the root: without the {$}
	// the pattern is a prefix and swallows every URL below it. Signed out, the
	// same URL serves the demo page instead of bouncing to sign-in: resumeSession
	// runs on every request, so the handler can tell which one to draw.
	mux.Handle("GET /{$}", s.handleStartPage())

	// The editor. There is deliberately no GET /start — the start page is
	// served at "/" and nowhere else — so a visit there falls through to the
	// catch-all and gets a 404. What survives of /start is this PATCH and the
	// prefix every group and item route hangs off.
	mux.Handle("GET /start/edit", s.requireAuthentication(s.handleStartEdit()))
	mux.Handle("PATCH /start", s.requireAuthentication(s.handleStartUpdate()))
	mux.Handle("PUT /start", s.requireAuthentication(s.handleStartUpdate()))

	// Groups. PUT alongside PATCH because Rails' resource routes accepted
	// both, and the form says method="patch" through _method while a Turbo
	// submission says PATCH outright.
	mux.Handle("POST /start/groups", s.requireAuthentication(s.handleGroupCreate()))
	mux.Handle("PATCH /start/groups/{id}", s.requireAuthentication(s.handleGroupUpdate()))
	mux.Handle("PUT /start/groups/{id}", s.requireAuthentication(s.handleGroupUpdate()))
	mux.Handle("DELETE /start/groups/{id}", s.requireAuthentication(s.handleGroupDestroy()))
	mux.Handle("POST /start/groups/{id}/move", s.requireAuthentication(s.handleGroupMove()))

	// Tiles. visit is the one write with nothing to say back: the grid
	// records a click and carries on to the link.
	mux.Handle("POST /start/items", s.requireAuthentication(s.handleItemCreate()))
	mux.Handle("PATCH /start/items/{id}", s.requireAuthentication(s.handleItemUpdate()))
	mux.Handle("PUT /start/items/{id}", s.requireAuthentication(s.handleItemUpdate()))
	mux.Handle("DELETE /start/items/{id}", s.requireAuthentication(s.handleItemDestroy()))
	mux.Handle("POST /start/items/{id}/move", s.requireAuthentication(s.handleItemMove()))
	mux.Handle("POST /start/items/{id}/visit", s.requireAuthentication(s.handleItemVisit()))

	// The icon beside each tile.
	mux.Handle("GET /favicons/{host}", s.requireAuthentication(s.handleFavicon()))

	// The command bar's federated half. Rails routed /search as a resource and
	// the JS asks for /search.json. Both spellings answer the same JSON,
	// because the Rails controller rendered JSON whatever format was asked
	// for.
	mux.Handle("GET /search", s.requireAuthentication(s.handleSearch()))
	mux.Handle("GET /search.json", s.requireAuthentication(s.handleSearch()))
	mux.Handle("POST /visits", s.requireAuthentication(s.handleVisitCreate()))

	// Settings. PUT alongside PATCH again, for the same reason as above.
	mux.Handle("GET /settings", s.requireAuthentication(s.handleSettings()))
	mux.Handle("PATCH /settings", s.requireAuthentication(s.handleSettingsUpdate()))
	mux.Handle("PUT /settings", s.requireAuthentication(s.handleSettingsUpdate()))

	// One address for the page and its form, so a refusal, which draws the
	// form again where it was sent, is still on the page the menu marks.
	mux.Handle("GET /settings/password", s.requireAuthentication(s.handleSettingsPasswordEdit()))
	mux.Handle("PATCH /settings/password", s.requireAuthentication(s.handleSettingsPasswordUpdate()))
	mux.Handle("PUT /settings/password", s.requireAuthentication(s.handleSettingsPasswordUpdate()))

	// Import and export of the interchange format in
	// docs/start-page-format.md. The download is its own path rather than a
	// format on the page, because the file is a .yml.
	mux.Handle("GET /settings/import_export", s.requireAuthentication(s.handleImportExport()))
	mux.Handle("POST /settings/import_export", s.requireAuthentication(s.handleImportCreate()))
	mux.Handle("GET /settings/export", s.requireAuthentication(s.handleExport()))

	mux.Handle("GET /settings/browsers", s.requireAuthentication(s.handleBrowsers()))
	mux.Handle("GET /settings/extension.zip", s.requireAuthentication(s.handleExtension()))

	// Connections. One per user — the plural is what the section is called and
	// what the URL reads — and no admin gate: connecting your own account on
	// the other app needs no privilege.
	mux.Handle("GET /settings/connections", s.requireAuthentication(s.handleConnections()))
	mux.Handle("POST /settings/connections", s.requireAuthentication(s.handleConnectionCreate()))
	mux.Handle("DELETE /settings/connections", s.requireAuthentication(s.handleConnectionDestroy()))
	mux.Handle("GET /settings/connections/poll", s.requireAuthentication(s.handleConnectionPoll()))

	// The admin section, which is the only place adminOnly is used.
	mux.Handle("GET /settings/admin/users",
		s.requireAuthentication(s.adminOnly(s.handleAdminUsers())))
	mux.Handle("POST /settings/admin/users",
		s.requireAuthentication(s.adminOnly(s.handleAdminUserInvite())))
	mux.Handle("POST /settings/admin/users/{id}/approve",
		s.requireAuthentication(s.adminOnly(s.handleAdminUserApprove())))
	mux.Handle("POST /settings/admin/users/{id}/password_reset",
		s.requireAuthentication(s.adminOnly(s.handleAdminUserPasswordReset())))
	mux.Handle("DELETE /settings/admin/users/{id}",
		s.requireAuthentication(s.adminOnly(s.handleAdminUserDestroy())))

	// Anything else, GET /start included.
	mux.Handle("/", s.handleNotFound())
}

// handlePublicFile serves one of the files that used to live in public/.
//
// They are not fingerprinted — /icon.png is named in the layouts and in other
// people's bookmarks — so they get a short cache instead of a permanent one: a
// changed favicon must reach people the same day.
func (s *Server) handlePublicFile(path string) http.Handler {
	body := s.assets.public[path]
	contentType := contentTypeFor(path)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(body) //nolint:errcheck // nothing to do if the client hangs up
	})
}

// handleNotFound is Rails' 404: the static page out of public/, with the
// status to match.
func (s *Server) handleNotFound() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveErrorPage(w, http.StatusNotFound, "/404.html")
	})
}

// rateLimited turns the sign-in and sign-up limits into middleware. Both
// policies answer the same way, which is what SessionsController and
// UsersController did: back to the sign-in form, with an alert that says
// nothing about which limit was hit or how long it lasts.
func (s *Server) rateLimited(l *limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(remoteIP(r)) {
			s.redirect(w, r, "/sign_in", flashAlert, "Try again later.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
