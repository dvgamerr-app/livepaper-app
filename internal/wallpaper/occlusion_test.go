package wallpaper

import "testing"

func TestWindowRectsCover(t *testing.T) {
	area := winRect{0, 0, 2560, 1392}
	tests := []struct {
		name  string
		rects WindowRects
		want  bool
	}{
		{"no windows", nil, false},
		{"maximized", WindowRects{{0, 0, 2560, 1392}}, true},
		{"fullscreen spills over the taskbar", WindowRects{{0, 0, 2560, 1440}}, true},
		{"half", WindowRects{{0, 0, 1280, 1392}}, false},
		{"two snapped halves", WindowRects{{0, 0, 1280, 1392}, {1280, 0, 2560, 1392}}, true},
		{"same half twice", WindowRects{{0, 0, 1280, 1392}, {0, 0, 1280, 1392}}, false},
		{"thin gap around the window", WindowRects{{8, 8, 2552, 1384}}, true},
		{"visible strip", WindowRects{{0, 0, 2300, 1392}}, false},
		{"maximized on another monitor", WindowRects{{2560, 0, 4000, 1392}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rects.cover(area); got != tt.want {
				t.Errorf("cover = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWindowRectsCover_NegativeOrigin(t *testing.T) {
	area := winRect{2560, -774, 4000, 1738}
	if !(WindowRects{{2560, -774, 4000, 1738}}).cover(area) {
		t.Error("maximized window on a monitor above the primary should cover it")
	}
	if (WindowRects{{2560, 0, 4000, 1738}}).cover(area) {
		t.Error("window below the top third should not cover the monitor")
	}
}

func TestWindowRectsCover_EmptyArea(t *testing.T) {
	if (WindowRects{{0, 0, 100, 100}}).cover(winRect{}) {
		t.Error("an empty area is never covered")
	}
}
