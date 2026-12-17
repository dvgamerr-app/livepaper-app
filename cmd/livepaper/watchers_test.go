//go:build windows

package main

import (
	"testing"
	"time"
)

func TestTrackCover(t *testing.T) {
	var st playerState
	t0 := time.Now()
	if st.trackCover(true, t0) {
		t.Error("suspended as soon as it was covered")
	}
	if st.trackCover(true, t0.Add(suspendAfter-time.Second)) {
		t.Error("suspended too early")
	}
	if !st.trackCover(true, t0.Add(suspendAfter)) {
		t.Error("not suspended after suspendAfter")
	}
	if st.trackCover(false, t0.Add(suspendAfter+time.Second)) {
		t.Error("still suspended while visible")
	}
	if st.trackCover(true, t0.Add(suspendAfter+2*time.Second)) {
		t.Error("the cover timer did not restart after the wallpaper was visible")
	}
}
