import { Controller } from "@hotwired/stimulus"

// The icon is measured at the size it is drawn, more or less. Small is enough,
// and quick.
const SIZE = 16

// Less than this share of the icon can be seen on the dark theme, and it needs
// help. Real logos leave a gap here: GitHub's and Tailscale's are under 0.07,
// and the ones that are black with a white mark, like X's, are over 0.14.
const ENOUGH = 0.1

// The luminance of --bg-color in the dark theme, and the contrast WCAG asks of
// a graphic.
const DARK_BACKGROUND = 0.0085
const CONTRAST = 3

// Marks an icon that disappears on the dark theme, so start_pages.css can put a
// light background behind it. Here and not on the server, because the browser
// reads every image format and Go's standard library does not read .ico.
export default class extends Controller {
  connect() {
    // From the browser's cache, the icon can load before Stimulus starts.
    if (this.element.complete) this.check()
  }

  check() {
    // Nothing to measure: the site has no icon.
    if (this.element.naturalWidth === 0) return

    const canvas = document.createElement("canvas")
    canvas.width = canvas.height = SIZE
    const context = canvas.getContext("2d", { willReadFrequently: true })
    context.drawImage(this.element, 0, 0, SIZE, SIZE)
    const { data } = context.getImageData(0, 0, SIZE, SIZE)

    let drawn = 0
    let visible = 0
    for (let i = 0; i < data.length; i += 4) {
      const alpha = data[i + 3] / 255
      const own = 0.2126 * linear(data[i]) + 0.7152 * linear(data[i + 1]) + 0.0722 * linear(data[i + 2])
      const shown = own * alpha + DARK_BACKGROUND * (1 - alpha)
      drawn += alpha
      if ((shown + 0.05) / (DARK_BACKGROUND + 0.05) >= CONTRAST) visible += alpha
    }
    this.element.classList.toggle("dark-icon", visible < drawn * ENOUGH)
  }
}

// One sRGB channel, 0 to 255, as WCAG's relative luminance wants it.
function linear(channel) {
  const value = channel / 255
  return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
}
