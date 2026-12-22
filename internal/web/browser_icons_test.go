//go:build browser

package web

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaimerodas/tinystart/internal/store"
)

// The icon field of a tile's edit form. The browser makes the PNG that is
// stored, so only a browser can test it.

const (
	iconField   = `.start-page-item [name="start_page_item[icon]"]`
	iconPreview = `.start-page-item .icon-field img`
	orangeSVG   = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="#f60"/></svg>`
)

// openTileForm is the editor with one tile, for a site no icon service knows,
// and its form open.
func openTileForm(t *testing.T) (*browserPage, *store.User, *store.Item) {
	t.Helper()
	p, user := startPageBrowser(t)
	group := p.ts.newGroup(user.ID, "Home", 1)
	item := p.ts.newItem(user.ID, group.ID, "NAS", "http://nas.local:8123")
	p.visit("/start/edit")
	p.clickOn(itemSel(item), "Edit tile")
	return p, user, item
}

// handOver gives the form a file the way a paste or a drop does.
func (p *browserPage) handOver(event, body, name, mime string) {
	p.t.Helper()
	p.evalString(fmt.Sprintf(`(() => {
		const data = new DataTransfer()
		data.items.add(new File([%q], %q, { type: %q }))
		const target = document.querySelector('.start-page-item [aria-label="Title"]')
		const init = { bubbles: true, cancelable: true }
		target.dispatchEvent(%q === "paste"
			? new ClipboardEvent("paste", { ...init, clipboardData: data })
			: new DragEvent("drop", { ...init, dataTransfer: data }))
		return ""
	})()`, body, name, mime, event))
}

func (p *browserPage) waitForPickedIcon() {
	p.t.Helper()
	p.waitFor(fmt.Sprintf(`document.querySelector(%q).value.startsWith("data:image/png")
		&& document.querySelector(%q).src.startsWith("data:image/png")
		&& document.querySelector(%[2]q).checkVisibility({ checkVisibilityCSS: true })`, iconField, iconPreview),
		"the picked icon to show")
}

func TestBrowserUploadingAnIconAndRemovingIt(t *testing.T) {
	p, user, item := openTileForm(t)
	p.assertNoSelector(`.start-page-item .icon-remove`)

	file := filepath.Join(t.TempDir(), "icon.svg")
	if err := os.WriteFile(file, []byte(orangeSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	p.attachFile(`.start-page-item input[type="file"]`, file)
	p.waitForPickedIcon()
	p.clickOn(itemSel(item), "Save")

	var stored []byte
	p.waitForDB("the icon to be stored", func() bool {
		var err error
		stored, err = p.ts.db.UserFavicon(t.Context(), user.ID, "nas.local:8123")
		return err == nil
	})
	icon, err := png.Decode(bytes.NewReader(stored))
	if err != nil {
		t.Fatalf("the stored icon is not a PNG: %v", err)
	}
	if size := icon.Bounds().Size(); size.X != 64 || size.Y != 64 {
		t.Errorf("the stored icon is %v, want 64x64", size)
	}
	if r, g, b, _ := icon.At(32, 32).RGBA(); r>>8 != 255 || g>>8 != 102 || b>>8 != 0 {
		t.Errorf("the stored icon is not orange: %d %d %d", r>>8, g>>8, b>>8)
	}

	p.visit("/")
	p.waitFor(`document.querySelector(".tile-icon").naturalWidth === 64`, "the start page to show the icon")

	p.visit("/start/edit")
	p.clickOn(itemSel(item), "Edit tile")
	p.clickOn(itemSel(item), "Remove icon")
	p.assertNoSelector(`.start-page-item .icon-remove`)
	p.clickOn(itemSel(item), "Save")
	p.waitForDB("the icon to be gone", func() bool {
		_, err := p.ts.db.UserFavicon(t.Context(), user.ID, "nas.local:8123")
		return errors.Is(err, store.ErrNotFound)
	})
}

func TestBrowserAnIconCanBePastedOrDropped(t *testing.T) {
	for _, event := range []string{"paste", "drop"} {
		t.Run(event, func(t *testing.T) {
			p, _, _ := openTileForm(t)
			p.handOver(event, orangeSVG, "icon.svg", "image/svg+xml")
			p.waitForPickedIcon()
		})
	}
}

func TestBrowserCancelThrowsThePickedIconAway(t *testing.T) {
	p, _, item := openTileForm(t)
	p.handOver("paste", orangeSVG, "icon.svg", "image/svg+xml")
	p.waitForPickedIcon()

	p.clickOn(itemSel(item), "Cancel")
	p.clickOn(itemSel(item), "Edit tile")

	if got := p.evalString(fmt.Sprintf(`document.querySelector(%q).value`, iconField)); got != "" {
		t.Errorf("the field still holds %.40q", got)
	}
	if got := p.evalString(fmt.Sprintf(`document.querySelector(%q).getAttribute("src")`, iconPreview)); strings.HasPrefix(got, "data:") {
		t.Error("the preview still shows the picked icon")
	}
	p.assertNoSelector(`.start-page-item .icon-remove`)
}

func TestBrowserAFileThatIsNotAnImageSaysSo(t *testing.T) {
	p, _, _ := openTileForm(t)
	p.assertNoSelector(`.start-page-item .icon-error`)

	p.handOver("drop", "just text", "notes.txt", "text/plain")

	p.assertSelector(`.start-page-item .icon-error`)
	if got := p.evalString(fmt.Sprintf(`document.querySelector(%q).value`, iconField)); got != "" {
		t.Errorf("the field holds %.40q", got)
	}
}
