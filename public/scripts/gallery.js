// Gallery strip: build cards, render strip, preview overlay.

import { lp, call } from '/scripts/store.js'
import { deleteRecent, loadGalleryItems, pruneRecent } from '/scripts/db.js'
import { extOf, escapeHtml, status } from '/scripts/ui.js'

export function deleteButton(entry, index) {
  const button = document.getElementById('delete-button').content.firstElementChild.cloneNode(true)
  const filename = entry.filePath.split(/[\\/]/).pop()
  const size = entry.width && entry.height ? ` · ${entry.width}×${entry.height}` : ''
  button.setAttribute('aria-label', `Delete ${filename}${size} from history`)
  button.addEventListener('click', (event) => {
    event.stopPropagation()
    const dialog = document.getElementById('delete-dialog')
    document.getElementById('delete-name').textContent = filename + size
    dialog.returnValue = ''
    dialog.onclose = async () => {
      dialog.onclose = null
      if (dialog.returnValue !== 'delete') return
      const container = button.closest('#gallery-strip, #library-grid')
      try {
        await deleteRecent(entry.id)
        await refreshGallery()
        await lp.fn.renderLibrary(lp.galleryItems)
        if (!container || !container.getClientRects().length) return
        const buttons = container.querySelectorAll('.wallpaper-delete')
        const next =
          buttons[index] || buttons[index - 1] || document.querySelector('.nav-item.active')
        next.focus()
      } catch (err) {
        status(`Could not remove wallpaper: ${err?.message || err}`, 'error')
      }
    }
    dialog.showModal()
  })
  return button
}

// ── Gallery strip ─────────────────────────────────────────────────────────────

export function buildGalleryCard(entry, index) {
  const card = document.createElement('div')
  card.className = 'gallery-strip-card wails-no-drag'
  card.dataset.index = index

  const ext = extOf(entry.filePath)
  const badgeClass = entry.isVideo && ext !== 'gif' ? 'video' : ext === 'gif' ? 'gif' : 'image'
  const badgeText = entry.isVideo && ext !== 'gif' ? 'VIDEO' : ext === 'gif' ? 'GIF' : 'IMG'
  const name = entry.filePath
    .replace(/\\/g, '/')
    .split('/')
    .pop()
    .replace(/\.[^.]+$/, '')
  if (entry.width && entry.height) card.style.aspectRatio = `${entry.width} / ${entry.height}`

  const isNonGifVideo = entry.isVideo && ext !== 'gif'

  const payload = JSON.stringify({
    filePath: entry.filePath,
    cachedPath: entry.cachedPath,
    isVideo: entry.isVideo,
    thumbnail: entry.thumbnail,
    width: entry.width || 0,
    height: entry.height || 0,
  })

  card.draggable = true
  card.innerHTML = `
    <img class="gc-img" src="${entry.thumbnail || ''}" alt="" draggable="false">
    <div class="gc-overlay"></div>
    <span class="gc-badge ${badgeClass}">${badgeText}</span>
    <div class="gc-grip" aria-hidden="true">
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="9" cy="5" r="1"/><circle cx="9" cy="12" r="1"/><circle cx="9" cy="19" r="1"/>
        <circle cx="15" cy="5" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="15" cy="19" r="1"/>
      </svg>
    </div>
    <div class="gc-info"><div class="gc-name"></div></div>
  `
  card.querySelector('.gc-name').textContent = name
  const imgEl = card.querySelector('.gc-img')
  imgEl.alt = name

  card.addEventListener('dragstart', (e) => {
    e.dataTransfer.setData('application/livepaper', payload)
    e.dataTransfer.effectAllowed = 'copy'
    card.classList.add('dragging')
  })
  card.addEventListener('dragend', () => card.classList.remove('dragging'))

  let _gifLoading = false
  let _gifUrl = entry._animGif || null
  let _hovering = false

  card.addEventListener('mouseenter', async () => {
    setActiveDot(index)
    _hovering = true
    if (!isNonGifVideo) return
    if (_gifUrl) {
      imgEl.src = _gifUrl
      return
    }
    if (_gifLoading) return
    _gifLoading = true
    try {
      const gif = await call('GetAnimatedThumbnail', entry.filePath)
      if (gif) {
        _gifUrl = gif
        entry._animGif = gif
        if (_hovering) imgEl.src = gif
      }
    } catch (_) {}
    _gifLoading = false
  })

  card.addEventListener('mouseleave', () => {
    _hovering = false
    if (isNonGifVideo && _gifUrl) imgEl.src = entry.thumbnail || ''
  })

  card.appendChild(deleteButton(entry, index))
  card.addEventListener('click', () => openGalleryPreview(lp.galleryItems, index))

  return card
}

export function setActiveDot(index) {
  const dotsEl = document.getElementById('gallery-dots')
  if (!dotsEl) return
  dotsEl.querySelectorAll('.gallery-dot').forEach((d, i) => {
    d.classList.toggle('active', i === index)
  })
}

export function renderGalleryStrip() {
  const strip = document.getElementById('gallery-strip')
  const countEl = document.getElementById('gallery-count')
  const dotsEl = document.getElementById('gallery-dots')
  const prevBtn = document.getElementById('gallery-prev')
  const nextBtn = document.getElementById('gallery-next')
  if (!strip) return

  strip.innerHTML = ''

  if (lp.galleryItems.length === 0) {
    strip.innerHTML =
      '<div class="gallery-empty">No recent wallpapers yet — apply one to add it here</div>'
    if (countEl) countEl.textContent = 'No wallpapers yet'
    if (dotsEl) dotsEl.innerHTML = ''
    return
  }

  lp.galleryItems.forEach((entry, i) => strip.appendChild(buildGalleryCard(entry, i)))

  const n = lp.galleryItems.length
  if (countEl)
    countEl.textContent = `${n} wallpaper${n !== 1 ? 's' : ''} · Drag onto a display to apply`

  if (dotsEl) {
    dotsEl.innerHTML = ''
    lp.galleryItems.forEach((_, i) => {
      const dot = document.createElement('button')
      dot.className = 'gallery-dot' + (i === 0 ? ' active' : '')
      dot.setAttribute('aria-label', `Wallpaper ${i + 1}`)
      dot.addEventListener('click', () => {
        const cards = strip.querySelectorAll('.gallery-strip-card')
        if (cards[i])
          cards[i].scrollIntoView({ behavior: 'smooth', inline: 'center', block: 'nearest' })
        setActiveDot(i)
      })
      dotsEl.appendChild(dot)
    })
  }

  if (prevBtn) prevBtn.onclick = () => strip.scrollBy({ left: -260, behavior: 'smooth' })
  if (nextBtn) nextBtn.onclick = () => strip.scrollBy({ left: 260, behavior: 'smooth' })
}

export async function refreshGallery() {
  lp.galleryItems = await loadGalleryItems()
  renderGalleryStrip()
}

export function pruneAndRefresh() {
  pruneRecent().catch(() => {})
  refreshGallery().catch(() => {})
}

// ── Gallery strip preview overlay ─────────────────────────────────────────────

export function openGalleryPreview(items, index) {
  if (!items[index]) return
  lp._gpItems = items
  lp._gpIndex = index
  _renderGalleryPreview()
}

function _renderGalleryPreview() {
  if (lp._pvOverlay) {
    lp._pvOverlay.remove()
    document.removeEventListener('keydown', lp._pvKeyHandler)
    lp._pvOverlay = null
  }

  const items = lp._gpItems
  const entry = items[lp._gpIndex]
  if (!entry) return

  const name =
    (entry.filePath || '')
      .replace(/\\/g, '/')
      .split('/')
      .pop()
      .replace(/\.[^.]+$/, '') || 'Wallpaper'
  const ext = entry.isVideo ? (extOf(entry.filePath || '') === 'gif' ? 'gif' : 'video') : 'image'

  const ov = document.createElement('div')
  ov.className = 'dc-preview-overlay'
  ov.innerHTML = `
    <img class="dc-preview-bg" src="${entry.thumbnail || ''}" alt="" draggable="false">
    <div class="dc-preview-scrim"></div>
    <div class="dc-preview-top">
      <button class="dc-preview-close" aria-label="Close preview">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
      </button>
      <span></span>
    </div>
    <div class="dc-preview-bottom">
      <div class="dc-preview-title">${escapeHtml(name)}</div>
      ${entry.width && entry.height ? `<div class="dc-preview-meta">${ext.toUpperCase()} · ${entry.width}×${entry.height}</div>` : ''}
      <div class="dc-preview-actions">
        <button id="gp-back" class="dc-preview-btn secondary">
          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="15 18 9 12 15 6"/></svg>
          Back
        </button>
        <button id="gp-random" class="dc-preview-btn secondary">
          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="16 3 21 3 21 8"/><line x1="4" y1="20" x2="21" y2="3"/><polyline points="21 16 21 21 16 21"/><line x1="15" y1="15" x2="21" y2="21"/></svg>
          Random
        </button>
        <button id="gp-next" class="dc-preview-btn secondary">
          Next
          <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="9 18 15 12 9 6"/></svg>
        </button>
        <span class="dc-preview-counter">${lp._gpIndex + 1} / ${items.length}</span>
      </div>
    </div>`

  const closeGP = () => {
    ov.remove()
    document.removeEventListener('keydown', gpKey)
    lp._pvOverlay = null
  }

  ov.querySelector('.dc-preview-close').addEventListener('click', closeGP)

  ov.querySelector('#gp-back').addEventListener('click', () => {
    lp._gpIndex = (lp._gpIndex - 1 + items.length) % items.length
    _renderGalleryPreview()
  })
  ov.querySelector('#gp-next').addEventListener('click', () => {
    lp._gpIndex = (lp._gpIndex + 1) % items.length
    _renderGalleryPreview()
  })
  ov.querySelector('#gp-random').addEventListener('click', () => {
    lp._gpIndex = Math.floor(Math.random() * items.length)
    _renderGalleryPreview()
  })

  const gpKey = (e) => {
    if (e.key === 'Escape') closeGP()
    if (e.key === 'ArrowLeft') ov.querySelector('#gp-back')?.click()
    if (e.key === 'ArrowRight') ov.querySelector('#gp-next')?.click()
  }

  document.body.appendChild(ov)
  document.addEventListener('keydown', gpKey)
  lp._pvOverlay = ov
  lp._pvKeyHandler = gpKey
}

// ── Gallery wheel → horizontal scroll ────────────────────────────────────────

document.getElementById('gallery-strip')?.addEventListener(
  'wheel',
  (e) => {
    if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
      e.preventDefault()
      e.currentTarget.scrollLeft += e.deltaY * 3
    }
  },
  { passive: false }
)

// Register in cross-module registry
lp.fn.refreshGallery = refreshGallery
lp.fn.pruneAndRefresh = pruneAndRefresh
lp.fn.openGalleryPreview = openGalleryPreview
lp.fn.renderGalleryStrip = renderGalleryStrip
