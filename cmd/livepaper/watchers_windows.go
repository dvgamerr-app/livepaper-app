//go:build windows

package main

import (
	"sync"
	"syscall"
	"time"
	"unsafe"

	wp "github.com/dvgamerr/go-livepaper/internal/wallpaper"
)

var (
	kernel32win              = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemPowerStatus = kernel32win.NewProc("GetSystemPowerStatus")

	procGetForegroundWindow = user32win.NewProc("GetForegroundWindow")
	procGetWindowRect       = user32win.NewProc("GetWindowRect")
	procMonitorFromWindow   = user32win.NewProc("MonitorFromWindow")
	procGetMonitorInfoW     = user32win.NewProc("GetMonitorInfoW")
	procGetClassNameW       = user32win.NewProc("GetClassNameW")
)

const monitorDefaultToNearest = 2

type rect struct{ left, top, right, bottom int32 }

type monitorInfo struct {
	cbSize    uint32
	rcMonitor rect
	rcWork    rect
	dwFlags   uint32
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

// shellClasses are foreground window classes that represent the desktop / shell
// rather than a real foreground application.
var shellClasses = map[string]bool{
	"Progman":                      true,
	"WorkerW":                      true,
	"Shell_TrayWnd":                true,
	"Windows.UI.Core.CoreWindow":   true,
	"XamlExplorerHostIslandWindow": true,
	"LivepaperWindow":              true, // our wallpaper takes the foreground when created
}

func foregroundClass() (uintptr, string) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0, ""
	}
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return hwnd, syscall.UTF16ToString(buf[:n])
}

// foregroundHasApp reports whether a real application (not the shell, not our
// own window) currently holds the foreground.
func foregroundHasApp() bool {
	hwnd, class := foregroundClass()
	if hwnd == 0 || shellClasses[class] {
		return false
	}
	return hwnd != findMainWindow()
}

// foregroundFullscreen reports whether the foreground window covers an entire
// monitor — a strong signal that a fullscreen game or video is running.
func foregroundFullscreen() bool {
	hwnd, class := foregroundClass()
	if hwnd == 0 || shellClasses[class] || hwnd == findMainWindow() {
		return false
	}

	var wr rect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r == 0 {
		return false
	}

	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest)
	if mon == 0 {
		return false
	}
	mi := monitorInfo{cbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	if r, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); r == 0 {
		return false
	}

	m := mi.rcMonitor
	return wr.left <= m.left && wr.top <= m.top && wr.right >= m.right && wr.bottom >= m.bottom
}

func batterySaverOn() bool {
	var st systemPowerStatus
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&st))); r == 0 {
		return false
	}
	// SystemStatusFlag bit 0 set == "battery saver" / power-saving mode engaged.
	return st.SystemStatusFlag&1 == 1
}

// ── Combined power / focus state ────────────────────────────────────────────

// suspendAfter is how long a wallpaper must stay covered before its mpv process
// is ended to give back RAM and VRAM. Shorter covers only pause it, so switching
// between windows does not restart mpv every time.
const suspendAfter = 30 * time.Second

// playerState is what the watcher last pushed to one video wallpaper.
type playerState struct {
	starts       int // mpv launch the values below were sent to; 0 = none yet
	paused       bool
	speed        float64
	coveredSince time.Time // zero while the wallpaper is visible
	suspended    bool
}

var (
	powerMu     sync.Mutex
	manualPause bool
	playback    = map[*wp.VideoPlayer]*playerState{}
)

// toggleManualPause flips the manual (hotkey-driven) pause flag and returns the
// new value.
func toggleManualPause() bool {
	powerMu.Lock()
	manualPause = !manualPause
	v := manualPause
	powerMu.Unlock()
	applyPowerState()
	return v
}

// applyPowerState computes the desired playback state from the current settings
// plus live system signals and pushes it to each video wallpaper, sending IPC
// only when that wallpaper's state actually changes.
func applyPowerState() {
	powerMu.Lock()
	defer powerMu.Unlock()

	players := wp.VideoPlayers()
	active := make(map[*wp.VideoPlayer]*playerState, len(players))
	for _, p := range players {
		if active[p] = playback[p]; active[p] == nil {
			active[p] = &playerState{}
		}
	}
	playback = active
	if len(players) == 0 {
		return
	}

	s := getSettings()
	pauseAll := manualPause ||
		(s.PauseOnGame && foregroundFullscreen()) ||
		(s.PauseOnBattery && batterySaverOn())
	speed := 1.0
	if s.ReduceMotionOnFocus && foregroundHasApp() {
		speed = 0.6
	}
	var windows wp.WindowRects
	if s.PauseWhenCovered {
		windows = wp.OpaqueWindows()
	}

	now := time.Now()
	for p, st := range playback {
		covered := p.HiddenBy(windows)
		suspend := st.trackCover(covered, now)
		if suspend != st.suspended {
			if suspend {
				p.Suspend()
			} else {
				p.Resume()
			}
			st.suspended = suspend
		}
		if !suspend {
			st.push(p, pauseAll || covered, speed)
		}
	}
}

// trackCover records whether the wallpaper is covered and reports whether it
// has been covered long enough to suspend.
func (st *playerState) trackCover(covered bool, now time.Time) bool {
	if !covered {
		st.coveredSince = time.Time{}
		return false
	}
	if st.coveredSince.IsZero() {
		st.coveredSince = now
	}
	return now.Sub(st.coveredSince) >= suspendAfter
}

// push sends pause and speed to mpv when they differ from what that process
// already has. A failed send (mpv still starting) is retried on the next tick.
func (st *playerState) push(p *wp.VideoPlayer, pause bool, speed float64) {
	starts := p.Starts()
	if starts == 0 {
		return
	}
	if starts != st.starts {
		// A fresh mpv process plays at normal speed.
		st.paused, st.speed = false, 1
		st.starts = starts
	}
	if pause != st.paused && p.SetPaused(pause) == nil {
		st.paused = pause
	}
	if !pause && speed != st.speed && p.SetSpeed(speed) == nil {
		st.speed = speed
	}
}

// startPowerFocusWatcher polls system state and keeps the video wallpapers'
// playback in sync with the game / battery / focus / covered settings. The
// interval bounds how long an uncovered wallpaper stays frozen.
func startPowerFocusWatcher() {
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			applyPowerState()
		}
	}()
}
