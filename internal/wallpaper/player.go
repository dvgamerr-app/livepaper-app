package wallpaper

import (
	"bytes"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// VideoPlayer is one video wallpaper: a desktop window plus the mpv process
// drawing into it. sessionMu guards every field below the blank line.
type VideoPlayer struct {
	path string
	hwnd uintptr
	pipe string // mpv IPC pipe name for playback control
	area winRect

	cmd    *exec.Cmd
	starts int           // mpv launches so far; a new launch forgets pause/speed
	wake   chan struct{} // non-nil while suspended; closed by Resume
	ended  bool          // Suspend killed cmd, so its exit is not a failure
}

func newVideoPlayer(t VideoTarget, hwnd uintptr) *VideoPlayer {
	return &VideoPlayer{
		path: t.Path,
		hwnd: hwnd,
		pipe: mpvPipeName(hwnd),
		area: winRect{int32(t.X), int32(t.Y), int32(t.X + t.W), int32(t.Y + t.H)},
	}
}

// Starts counts how many times mpv was launched. When it changes, the caller
// must push pause/speed again because the new process starts with defaults.
func (p *VideoPlayer) Starts() int {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return p.starts
}

// HiddenBy reports whether windows hide this wallpaper from the user.
func (p *VideoPlayer) HiddenBy(windows WindowRects) bool {
	return windows.cover(workArea(p.area))
}

// Suspend ends the mpv process, returning its RAM and VRAM, and hides the
// desktop window so the matching static wallpaper shows until Resume.
func (p *VideoPlayer) Suspend() {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if p.wake != nil {
		return
	}
	p.wake = make(chan struct{})
	p.hideWindow()
	p.ended = p.cmd != nil
	p.kill()
}

// Resume starts mpv again after Suspend.
func (p *VideoPlayer) Resume() {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if p.wake != nil {
		close(p.wake)
		p.wake = nil
	}
}

// kill ends the running mpv process, if any. Must be called with sessionMu held.
func (p *VideoPlayer) kill() {
	if p.cmd != nil {
		_ = p.cmd.Process.Kill()
	}
}

// start launches mpv. It returns a nil command and no error when the player was
// suspended or stopped meanwhile; wake is then what the caller must wait for.
func (p *VideoPlayer) start(stop <-chan struct{}, stderr *bytes.Buffer) (cmd *exec.Cmd, wake chan struct{}, err error) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	// stopSession and Suspend hold sessionMu too, so a process can never start
	// after they ran and be missed by their kill.
	select {
	case <-stop:
		return nil, nil, nil
	default:
	}
	if p.wake != nil {
		return nil, p.wake, nil
	}

	args := []string{
		"--wid=" + strconv.FormatUint(uint64(p.hwnd), 10),
		"--loop=inf",
		"--no-border",
		"--no-osc",
		"--no-terminal",
		"--keepaspect=no",
		"--hwdec=auto",
		"--input-ipc-server=" + p.pipe,
	}
	args = append(args, extraMpvArgs...)
	cmd = exec.Command(MediaTool("mpv"), append(args, p.path)...)
	ConfigureBackgroundCommand(cmd)
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	p.cmd = cmd
	p.starts++
	return cmd, nil, nil
}

// run keeps mpv playing (crash recovery, suspend/resume) until stop is closed.
func (p *VideoPlayer) run(stop <-chan struct{}, onError func(string)) {
	// mpv runs with --no-terminal and therefore prints nothing to stderr, so a
	// bad file would otherwise loop forever exiting with status 2 and no reason.
	// Validate once up front and bail with a clear, actionable message instead.
	if !IsPlayableVideo(p.path) {
		log.Printf("mpv: skipping %q — not a playable video (corrupt, zero-byte, or missing); re-encode required", p.path)
		if onError != nil {
			onError("The wallpaper video is missing or damaged. Select the original file again.")
		}
		return
	}

	for {
		// Capture mpv stderr so we can log the reason for any unexpected exit.
		var stderrBuf bytes.Buffer
		cmd, wake, runErr := p.start(stop, &stderrBuf)
		if cmd == nil && runErr == nil {
			if wake == nil {
				return // stopped
			}
			select {
			case <-stop:
				return
			case <-wake:
				continue
			}
		}

		if cmd != nil {
			go p.showWhenReady(cmd)
			runErr = cmd.Wait()

			sessionMu.Lock()
			ended := p.ended
			p.cmd, p.ended = nil, false
			sessionMu.Unlock()
			if ended {
				continue // Resume may already have been called; start decides
			}
		}

		// A stop request kills mpv (exit status 1 on Windows). Check stop before
		// classifying so a normal teardown does not log a spurious failure.
		select {
		case <-stop:
			return
		default:
		}

		if runErr == nil {
			return // clean exit (e.g. mpv quit) — nothing to recover
		}

		code, msg, recoverable := classifyMpvExit(runErr)
		if stderr := strings.TrimSpace(stderrBuf.String()); stderr != "" {
			log.Printf("mpv exited (code %d): %s\n%s", code, msg, stderr)
		} else {
			log.Printf("mpv exited (code %d): %s", code, msg)
		}
		if !recoverable {
			if onError != nil {
				onError(msg)
			}
			return
		}

		// Brief pause before restarting to avoid a tight CPU-spinning loop on
		// repeated transient crashes (e.g. renderer hiccup).
		select {
		case <-stop:
			return
		case <-time.After(time.Second):
		}
	}
}

// showWhenReady fades the window in once mpv has a picture, so the static
// wallpaper stays visible instead of an empty window while mpv starts.
func (p *VideoPlayer) showWhenReady(cmd *exec.Cmd) {
	for i := 0; i < 50 && !mpvHasPicture(p.pipe); i++ {
		time.Sleep(100 * time.Millisecond)
	}

	exStyle, _, _ := getWindowLongPtrW.Call(p.hwnd, gwlpExStyle)
	if exStyle&wsExLayered == 0 {
		p.ifCurrent(cmd, func() { showWindowAsync.Call(p.hwnd, swShowNoActivate) })
		return
	}
	const steps = 60
	const delay = 10 * time.Millisecond // 600 ms total
	for i := 0; i <= steps; i++ {
		if !p.ifCurrent(cmd, func() {
			setLayeredWindowAttributesW.Call(p.hwnd, 0, uintptr(255*i/steps), lwaAlpha)
		}) {
			return
		}
		time.Sleep(delay)
	}
}

// ifCurrent runs fn only while cmd is still this player's live process, so a
// late fade can never reveal a window that Suspend just hid.
func (p *VideoPlayer) ifCurrent(cmd *exec.Cmd, fn func()) bool {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if p.cmd != cmd || p.wake != nil {
		return false
	}
	fn()
	return true
}

// hideWindow makes the desktop window invisible without destroying it.
func (p *VideoPlayer) hideWindow() {
	exStyle, _, _ := getWindowLongPtrW.Call(p.hwnd, gwlpExStyle)
	if exStyle&wsExLayered == 0 {
		// Async: sessionMu is held and the window lives on another thread.
		showWindowAsync.Call(p.hwnd, swHide)
		return
	}
	setLayeredWindowAttributesW.Call(p.hwnd, 0, 0, lwaAlpha)
}
