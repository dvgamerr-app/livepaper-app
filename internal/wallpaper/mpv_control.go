//go:build windows

package wallpaper

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

const mpvIPCTimeout = 300 * time.Millisecond

// mpvPipeName returns the named-pipe path used for an mpv instance bound to a
// given desktop window handle.
func mpvPipeName(hwnd uintptr) string {
	return `\\.\pipe\livepaper-mpv-` + strconv.FormatUint(uint64(hwnd), 10)
}

// sendMpv sends one JSON IPC command line and returns mpv's reply to it. An
// error means mpv did not take the command, e.g. because it is still starting.
func sendMpv(pipe, command string) (string, error) {
	timeout := mpvIPCTimeout
	conn, err := winio.DialPipe(pipe, &timeout)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte(command + "\n")); err != nil {
		return "", err
	}
	// mpv also broadcasts events on this pipe; the reply is the line carrying
	// an "error" field ("success" when it worked).
	sc := bufio.NewScanner(conn)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, `"error":`) {
			continue
		}
		if !strings.Contains(line, `"error":"success"`) {
			return line, fmt.Errorf("mpv rejected %s: %s", command, line)
		}
		return line, nil
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("mpv closed the pipe without a reply")
}

// mpvHasPicture reports whether mpv opened its video output and can draw.
func mpvHasPicture(pipe string) bool {
	reply, err := sendMpv(pipe, `{"command":["get_property","vo-configured"]}`)
	return err == nil && strings.Contains(reply, `"data":true`)
}

// SetPaused pauses or resumes this wallpaper's playback.
func (p *VideoPlayer) SetPaused(paused bool) error {
	_, err := sendMpv(p.pipe, fmt.Sprintf(`{"command":["set_property","pause",%t]}`, paused))
	return err
}

// SetSpeed sets the playback speed multiplier (1.0 = normal). Used by the
// "reduce motion on focus" setting.
func (p *VideoPlayer) SetSpeed(speed float64) error {
	if speed <= 0 {
		speed = 1
	}
	_, err := sendMpv(p.pipe, fmt.Sprintf(`{"command":["set_property","speed",%s]}`,
		strconv.FormatFloat(speed, 'f', 2, 64)))
	return err
}

// VideoPlayers returns the video wallpapers of the current session, including
// suspended ones.
func VideoPlayers() []*VideoPlayer {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return append([]*VideoPlayer(nil), sessionPlayers...)
}
