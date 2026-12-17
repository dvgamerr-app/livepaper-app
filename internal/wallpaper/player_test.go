package wallpaper

import (
	"bytes"
	"os/exec"
	"testing"
)

func TestVideoPlayer_SuspendBlocksStartUntilResume(t *testing.T) {
	p := newVideoPlayer(VideoTarget{Path: "x.mp4", W: 10, H: 10}, 0)
	stop := make(chan struct{})

	p.Suspend()
	p.Suspend() // idempotent
	cmd, wake, err := p.start(stop, &bytes.Buffer{})
	if cmd != nil || err != nil || wake == nil {
		t.Fatalf("start while suspended = (%v, %v, %v), want only a wake channel", cmd, wake, err)
	}

	p.Resume()
	p.Resume() // idempotent
	select {
	case <-wake:
	default:
		t.Error("Resume did not release the waiting player")
	}
}

func TestVideoPlayer_SuspendKillsProcess(t *testing.T) {
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	ConfigureBackgroundCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Skipf("could not start ping process: %v", err)
	}
	p := &VideoPlayer{cmd: cmd}
	p.Suspend()
	p.Resume() // before run() notices the exit
	if !p.ended {
		t.Error("exit caused by Suspend would be reported as an mpv failure")
	}
	p.Suspend()
	if err := cmd.Wait(); err == nil {
		t.Error("process survived Suspend")
	}
	if p.ifCurrent(cmd, func() {}) {
		t.Error("a suspended player must not be shown")
	}
}

func TestVideoPlayer_NoStartAfterStop(t *testing.T) {
	p := newVideoPlayer(VideoTarget{Path: "x.mp4", W: 10, H: 10}, 0)
	stop := make(chan struct{})
	close(stop)
	cmd, wake, err := p.start(stop, &bytes.Buffer{})
	if cmd != nil || wake != nil || err != nil || p.Starts() != 0 {
		t.Errorf("start after stop = (%v, %v, %v), want nothing", cmd, wake, err)
	}
}
