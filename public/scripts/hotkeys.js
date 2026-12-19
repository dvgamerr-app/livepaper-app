// Hotkeys: Go events, GPU stats polling.

import { lp, call, onEvent } from '/scripts/store.js'
import { status } from '/scripts/ui.js'

// ── Cycle gallery wallpapers ───────────────────────────────────────────────────

async function cycleGallery(dir) {
  const items = lp.galleryItems
  if (!items.length) {
    status('No recent wallpapers to cycle', 'error')
    return
  }
  lp.galleryCursor = (lp.galleryCursor + dir + items.length) % items.length
  const entry = items[lp.galleryCursor]
  const target = lp.monitors.find((m) => m.primary) || lp.monitors[0]
  if (!target || !entry) return
  try {
    let cached = entry.filePath
    if (entry.isVideo) {
      status('Encoding…')
      cached = await call('PreprocessVideo', entry.filePath, target.width, target.height)
    }
    status('Applying…')
    await call('ApplyWallpapers', [{ monitorIndex: target.index, filePath: cached }])
    lp.state[target.index] = {
      filePath: entry.filePath,
      cachedPath: cached,
      isVideo: entry.isVideo,
      ready: true,
      thumbnail: entry.thumbnail,
    }
    lp.fn.commitApply?.()
    lp.fn.applyThumb?.(target.index, entry.thumbnail, entry.filePath, entry.isVideo)
    lp.fn.refreshApply?.()
    status('Applied!', 'success', 2000)
  } catch (e) {
    status(`Failed: ${e}`, 'error')
  }
}

// ── Wails events ───────────────────────────────────────────────────────────────

onEvent('hotkey:next', () => cycleGallery(1))
onEvent('hotkey:prev', () => cycleGallery(-1))
onEvent('hotkey:open', () => lp.fn.showView?.('displays'))
onEvent('video:paused', (evt) => {
  const p = evt && evt.data && evt.data.paused
  lp.fn.syncPauseBtn?.(p)
  status(p ? 'Paused' : 'Resumed', '', 1500)
})

// ── GPU stats polling ──────────────────────────────────────────────────────────

const gpuEl = document.getElementById('gpu-stats')
const gpuSep = document.getElementById('gpu-sep')

async function updateGPUStats() {
  // Skip while the window is hidden in the tray; nobody can see the readout.
  if (!gpuEl || document.hidden) return
  try {
    const s = await call('GetGPUStats')
    if (!s) return
    const pct = Math.round(s.usagePct)
    const vram = s.usedMB >= 1024 ? `${(s.usedMB / 1024).toFixed(1)} GB` : `${s.usedMB} MB`
    gpuEl.textContent = `GPU · ${pct}% · ${vram} VRAM`
    gpuEl.classList.remove('hidden')
    if (gpuSep) gpuSep.classList.remove('hidden')
  } catch (_) {
    gpuEl.classList.add('hidden')
    if (gpuSep) gpuSep.classList.add('hidden')
  }
}

setTimeout(() => {
  updateGPUStats()
  setInterval(updateGPUStats, 2000)
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) updateGPUStats()
  })
}, 1500)
