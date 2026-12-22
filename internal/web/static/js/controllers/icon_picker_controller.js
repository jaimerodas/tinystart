import { Controller } from "@hotwired/stimulus"

// The most the server takes (maxUploadSide in handle_favicon.go), and four
// times the size an icon is drawn at.
const SIZE = 64

// The field's value that deletes the uploaded icon.
const REMOVE = "remove"

// Connects to data-controller="icon-picker", the edit form of a tile.
//
// Takes an image that was chosen, dropped or pasted and turns it into a small
// PNG in the hidden field. The browser does it, so the server never sees the
// original: not a 5 MB photo, and not an SVG with a script in it.
export default class extends Controller {
  static targets = ["value", "file", "preview", "remove", "error"]
  // current: the icon as saved. site: the one there is without an upload.
  static values = { uploaded: Boolean, current: String, site: String }

  // A refused save comes back with the picked icon still in the field.
  connect() {
    this.render()
  }

  browse() {
    this.fileTarget.click()
  }

  picked() {
    this.use(this.fileTarget.files[0])
    // Or picking the same file again is not a change, and nothing happens.
    this.fileTarget.value = ""
  }

  // Only files. A tile dragged over an open form belongs to drag-drop.
  dragOver(event) {
    if (!event.dataTransfer.types.includes("Files")) return
    event.preventDefault()
    event.stopPropagation()
  }

  drop(event) {
    if (!event.dataTransfer.types.includes("Files")) return
    event.preventDefault()
    event.stopPropagation()
    this.use(event.dataTransfer.files[0])
  }

  // Pasted text still goes into the field it was pasted in.
  paste(event) {
    const file = event.clipboardData.files[0]
    if (!file) return
    event.preventDefault()
    this.use(file)
  }

  remove() {
    this.valueTarget.value = REMOVE
    this.render()
  }

  // Cancel has already emptied the field.
  closed(event) {
    if (event.target.contains(this.element)) this.render()
  }

  async use(file) {
    if (!file) return
    const url = URL.createObjectURL(file)
    try {
      const image = new Image()
      image.src = url
      await image.decode()
      this.valueTarget.value = shrink(image, file.type === "image/svg+xml")
      this.render()
    } catch {
      this.errorTarget.hidden = false
    } finally {
      URL.revokeObjectURL(url)
    }
  }

  render() {
    const icon = this.valueTarget.value
    this.errorTarget.hidden = true
    this.removeTarget.hidden = icon ? icon === REMOVE : !this.uploadedValue

    const src = icon === REMOVE ? this.siteValue : icon || this.currentValue
    const image = this.previewTarget.querySelector("img")
    if (image.getAttribute("src") === src) return
    // tile_icon.html hides an icon that did not load. This one may.
    image.style.visibility = ""
    image.src = src
  }
}

// The image as a PNG data URL, inside a SIZE square and in its own proportions.
// A bitmap is never made bigger, which only blurs it. An SVG has no size of its
// own to respect, and some do not even say one.
function shrink(image, vector) {
  const width = image.naturalWidth || SIZE
  const height = image.naturalHeight || SIZE
  const fit = SIZE / Math.max(width, height)
  const scale = vector ? fit : Math.min(1, fit)

  const canvas = document.createElement("canvas")
  canvas.width = Math.max(1, Math.round(width * scale))
  canvas.height = Math.max(1, Math.round(height * scale))
  const context = canvas.getContext("2d")
  context.imageSmoothingQuality = "high"
  context.drawImage(image, 0, 0, canvas.width, canvas.height)
  return canvas.toDataURL("image/png")
}
