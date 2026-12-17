package wallpaper

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14
	lwaColorKey              = 0x1
	monitorDefaultToNearest  = 2

	// coveredFraction is how much of a monitor's work area must sit behind
	// opaque windows before its wallpaper counts as hidden. Slightly below 1 so
	// rounded corners and thin snap gaps do not keep a hidden video rendering.
	coveredFraction = 0.95
)

// seeThroughClasses are top-level windows that belong to the desktop/shell or
// that show the desktop behind them, so they never hide a wallpaper.
var seeThroughClasses = map[string]bool{
	"Progman":                      true,
	"WorkerW":                      true,
	"Shell_TrayWnd":                true,
	"Shell_SecondaryTrayWnd":       true,
	"Windows.UI.Core.CoreWindow":   true,
	"XamlExplorerHostIslandWindow": true,
}

// WindowRects is a snapshot of the screen areas hidden by opaque windows.
type WindowRects []winRect

var (
	opaqueMu    sync.Mutex
	opaqueRects WindowRects
)

// enumOpaqueProc is package level because Windows callbacks are never freed;
// opaqueMu guards the slice it appends to.
var enumOpaqueProc = windows.NewCallback(func(hwnd, _ uintptr) uintptr {
	if r, ok := opaqueWindowRect(hwnd); ok {
		opaqueRects = append(opaqueRects, r)
	}
	return 1
})

// OpaqueWindows returns the bounds of every top-level window the user can see
// and that hides what is behind it.
func OpaqueWindows() WindowRects {
	opaqueMu.Lock()
	defer opaqueMu.Unlock()
	opaqueRects = nil
	enumWindows.Call(enumOpaqueProc, 0)
	return opaqueRects
}

func opaqueWindowRect(hwnd uintptr) (winRect, bool) {
	var r winRect
	if v, _, _ := isWindowVisible.Call(hwnd); v == 0 {
		return r, false
	}
	if v, _, _ := isIconic.Call(hwnd); v != 0 {
		return r, false
	}

	// Cloaked windows (other virtual desktops, suspended UWP apps) report as
	// visible but are not on screen.
	var cloaked uint32
	dwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	if cloaked != 0 {
		return r, false
	}

	exStyle, _, _ := getWindowLongPtrW.Call(hwnd, gwlpExStyle)
	if exStyle&wsExTransparent != 0 {
		return r, false // click-through overlay
	}
	if exStyle&wsExLayered != 0 {
		// Windows using per-pixel alpha fail this call: treat them as see-through.
		var key, flags uint32
		var alpha byte
		ok, _, _ := getLayeredWindowAttributes.Call(hwnd,
			uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&alpha)), uintptr(unsafe.Pointer(&flags)))
		if ok == 0 || flags&lwaColorKey != 0 || (flags&uint32(lwaAlpha) != 0 && alpha < 255) {
			return r, false
		}
	}

	var class [64]uint16
	n, _, _ := getClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if seeThroughClasses[windows.UTF16ToString(class[:n])] {
		return r, false
	}

	// The extended frame excludes the invisible resize border GetWindowRect adds.
	if hr, _, _ := dwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBounds,
		uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr != 0 {
		return r, false
	}
	return r, r.right > r.left && r.bottom > r.top
}

// cover reports whether the windows together hide at least coveredFraction of
// area, by sampling a grid of points.
func (rects WindowRects) cover(area winRect) bool {
	const cols, rows = 64, 36
	w, h := int(area.right-area.left), int(area.bottom-area.top)
	if w <= 0 || h <= 0 {
		return false
	}
	hidden := 0
	for row := 0; row < rows; row++ {
		y := area.top + int32((2*row+1)*h/(2*rows))
		for col := 0; col < cols; col++ {
			x := area.left + int32((2*col+1)*w/(2*cols))
			for _, r := range rects {
				if x >= r.left && x < r.right && y >= r.top && y < r.bottom {
					hidden++
					break
				}
			}
		}
	}
	return float64(hidden) >= coveredFraction*cols*rows
}

// workArea returns the part of the monitor under r that the taskbar leaves to
// applications, or r itself when the monitor cannot be queried. The taskbar is
// excluded because a maximized window never covers it.
func workArea(r winRect) winRect {
	mon, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNearest)
	mi := monitorInfo{}
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := getMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return r
	}
	return winRect{mi.RcWork.Left, mi.RcWork.Top, mi.RcWork.Right, mi.RcWork.Bottom}
}
