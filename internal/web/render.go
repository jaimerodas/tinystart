package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/jaimerodas/tinystart/internal/store"
)

// templateFS holds every page, layout and partial. Embedding them means the
// binary is self-contained and that a template that does not parse is a boot
// failure — newRenderer parses all of them at startup — rather than a 500 the
// first time someone opens the page it is on.
//
//go:embed templates
var templateFS embed.FS

// The three layouts, named exactly as the files in app/views/layouts are.
const (
	layoutApplication = "application"
	layoutSession     = "session"
	layoutStart       = "start"
)

// renderer is the parsed templates.
//
// Each page gets its own template set rather than all of them sharing one.
// Every page defines a template called "content", and a layout renders
// "content". Putting two pages in the same set redefines it. Parsing the
// layouts and partials again for each page costs a few hundred microseconds,
// once, at boot.
type renderer struct {
	pages map[string]*template.Template
	mail  *template.Template
}

func newRenderer(assets *assetSet) (*renderer, error) {
	funcs := templateFuncs(assets)

	// The layouts, the two shared partials, and the start page's own family of
	// partials. This parses the last of these into every page set, rather
	// than only the two start pages. A Turbo Stream renders one of them on
	// its own, and renderPartial looks it up through a page's set.
	shared := []string{
		"templates/layouts/*.html",
		"templates/shared/*.html",
		"templates/startpage/*.html",
	}

	pageFiles, err := fs.Glob(templateFS, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}

	r := &renderer{pages: map[string]*template.Template{}}
	for _, file := range pageFiles {
		set, err := template.New(path.Base(file)).Funcs(funcs).ParseFS(templateFS, append(shared, file)...)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", file, err)
		}
		r.pages[strings.TrimSuffix(path.Base(file), ".html")] = set
	}

	r.mail, err = template.New("mail").ParseFS(templateFS, "templates/mail/*")
	if err != nil {
		return nil, fmt.Errorf("parsing mail templates: %w", err)
	}

	return r, nil
}

// templateFuncs is everything a template can call. They are all pure functions
// of the assets, which are fixed at boot. So binding them once here is
// enough, and no request has to carry them.
func templateFuncs(assets *assetSet) template.FuncMap {
	return template.FuncMap{
		// asset is Rails' asset_path: a logical name in, a fingerprinted URL
		// out.
		"asset": assets.path,
		// stylesheetTags and importmapTags are stylesheet_link_tag :app and
		// javascript_importmap_tags. See assets.go for what each emits.
		"stylesheetTags": assets.stylesheetTags,
		"importmapTags":  assets.importmapTags,
		// icon is ApplicationHelper#icon.
		"icon": assets.icon,
		// fontStylesheet is the Google Fonts stylesheet for one typeface.
		"fontStylesheet": func(font string) template.URL { return fontStylesheets[font] },
		// faviconPath is the icon for a tile's URL, given the user's uploads.
		"faviconPath": faviconPath,
		// title composes <title>: the page's own name and the app's, or just
		// the app's. Rails did it with safe_join and select(&:present?).
		"title": func(name string) string {
			if name == "" {
				return "TinyStart"
			}
			return name + " - TinyStart"
		},
		// htmlComment puts an HTML comment back into the output. html/template
		// elides comments as it escapes, and the start page has one that is
		// not a note to the reader. command_bar_controller.js empties
		// .command-bar-suggestions and fills it, and the comment is what the
		// markup says about that. Every caller passes a literal, and this
		// drops the one sequence that can end the comment early.
		"htmlComment": func(text string) template.HTML {
			return template.HTML("<!-- " + strings.ReplaceAll(text, "--", "") + " -->") //nolint:gosec // see above
		},
		// pluralize is ActionView's, in the one place a view uses it: "1
		// error", "2 errors".
		"pluralize": func(count int, word string) string {
			if count == 1 {
				return fmt.Sprintf("%d %s", count, word)
			}
			return fmt.Sprintf("%d %ss", count, word)
		},
	}
}

// view is what every template is handed. It carries the parts of the page
// that come from the request rather than from the handler, plus the
// handler's own data under Data.
//
// Keeping the page's data in a field, rather than embedding it, means a
// page template says .Data.Email. There is never a question of which
// struct a name came from.
type view struct {
	Title string
	Theme string
	Color string
	Font  string
	Flash []flashMessage
	User  *store.User
	Data  any

	// Nav is the Settings menu, which only the application layout draws.
	Nav []settingsNavItem
}

// render writes one page.
//
// It renders into a buffer first. A template can fail halfway — a nil
// dereference in a field, a function that panics. Without the buffer, that
// already writes a 200 and half a document, with no taking it back. With
// the buffer, a failure is still a clean 500.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, layout, page string, data any) {
	set := s.templates.pages[page]
	if set == nil {
		s.serverError(w, r, fmt.Errorf("no template named %q", page))
		return
	}

	user := userFrom(r.Context())
	v := view{
		Title: pageTitles[page],
		Theme: themeFor(user),
		Color: colorFor(user),
		Font:  fontFor(user),
		Flash: s.takeFlash(w, r),
		User:  user,
		Data:  data,
	}
	if layout == layoutApplication && user != nil {
		v.Nav = settingsNav(user, r.URL.Path)
	}

	var body bytes.Buffer
	if err := set.ExecuteTemplate(&body, layout, v); err != nil {
		s.serverError(w, r, fmt.Errorf("rendering %s: %w", page, err))
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(body.Bytes()) //nolint:errcheck // the client hanging up is not something this can act on
}

// pageTitles is content_for(:title), which in this app is always a constant
// and so belongs next to the page names rather than threaded through every
// handler. A page with no entry gets the bare "TinyStart".
var pageTitles = map[string]string{
	"users_new":              "New user",
	"invitations_show":       "Welcome to TinyStart",
	"passwords_new":          "Forgot your password?",
	pageSettingsShow:         "Settings",
	pageSettingsPasswordEdit: "Change password",
	pageSettingsConnections:  "Connections",
	pageSettingsImportExport: "Import & Export",
	pageSettingsBrowsers:     "Browsers",
	pageSettingsUsers:        "Users",
}

// renderJSON writes one JSON body. Marshal rather than Encoder, because
// Encoder appends a newline. The two endpoints that use this — the command
// bar's search and the device flow's poller — answer bodies that Rails wrote
// without one.
func (s *Server) renderJSON(w http.ResponseWriter, r *http.Request, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(body) //nolint:errcheck // nothing to do if the client hangs up
}

// themeFor and colorFor are ApplicationHelper's theme_data_attribute and
// color_data_attribute: the signed-in user's preference, or the defaults.
// Those make the sign-in page look like the app before anyone has said who
// they are.
func themeFor(user *store.User) string {
	if user == nil {
		return "system"
	}
	return user.ThemePreference
}

func colorFor(user *store.User) string {
	if user == nil {
		return "teal"
	}
	return user.ColorPreference
}

// fontFor is the same for the typeface, which came after Rails.
func fontFor(user *store.User) string {
	if user == nil {
		return "geist"
	}
	return user.FontPreference
}

// fontStylesheets is the Google Fonts stylesheet for each of
// store.ValidFonts. A page links only its reader's typeface, except Settings,
// which sets each choice in its own. The browser downloads only the font
// files a page uses, but it fetches each stylesheet it is given, with all the
// @font-face rules in it. To add a typeface, add it here, to
// store.ValidFonts, to the Settings choices and to fonts.css.
var fontStylesheets = map[string]template.URL{
	"geist":    "https://fonts.googleapis.com/css2?family=Geist:wght@100..900&display=swap",
	"literata": "https://fonts.googleapis.com/css2?family=Literata:ital,opsz,wght@0,7..72,200..900;1,7..72,200..900&display=swap",
}

// serverError is the one place this app turns an unexpected failure into a
// page. It logs the failure with the request id, and the visitor gets the
// same static 500 the Rails app served.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "server error",
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", requestIDFrom(r.Context()))
	s.serveErrorPage(w, http.StatusInternalServerError, "/500.html")
}

// serveErrorPage writes one of the static pages out of public/. They are plain
// files with no template in them precisely so that they still work when the
// thing that failed is the template layer.
func (s *Server) serveErrorPage(w http.ResponseWriter, status int, page string) {
	body := s.assets.public[page]
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(body) //nolint:errcheck // as above
}
