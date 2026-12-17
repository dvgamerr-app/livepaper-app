//go:build windows

package wallpaper

import (
	"bufio"
	"fmt"
	"testing"

	"github.com/Microsoft/go-winio"
)

func TestMpvPipeName(t *testing.T) {
	tests := []struct {
		hwnd uintptr
		want string
	}{
		{0, `\\.\pipe\livepaper-mpv-0`},
		{12345, `\\.\pipe\livepaper-mpv-12345`},
		{0xDEADBEEF, fmt.Sprintf(`\\.\pipe\livepaper-mpv-%d`, uintptr(0xDEADBEEF))},
	}
	for _, tt := range tests {
		if got := mpvPipeName(tt.hwnd); got != tt.want {
			t.Errorf("mpvPipeName(0x%X) = %q, want %q", tt.hwnd, got, tt.want)
		}
	}
}

// serveMpv runs a fake mpv IPC server that answers every command with reply and
// reports the command it received.
func serveMpv(t *testing.T, pipe, reply string) <-chan string {
	t.Helper()
	ln, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Skipf("could not create test pipe: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	received := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		received <- line
		_, _ = conn.Write([]byte(reply))
	}()
	return received
}

func TestSendMpv_SkipsEventsBeforeReply(t *testing.T) {
	const reply = "{\"event\":\"playback-restart\"}\n{\"data\":true,\"request_id\":0,\"error\":\"success\"}\n"
	pipe := `\\.\pipe\livepaper-test-reply`
	received := serveMpv(t, pipe, reply)

	if !mpvHasPicture(pipe) {
		t.Error("mpvHasPicture = false, want true")
	}
	want := `{"command":["get_property","vo-configured"]}` + "\n"
	if got := <-received; got != want {
		t.Errorf("received %q, want %q", got, want)
	}
}

func TestSendMpv_RejectedCommand(t *testing.T) {
	pipe := `\\.\pipe\livepaper-test-rejected`
	serveMpv(t, pipe, "{\"request_id\":0,\"error\":\"property unavailable\"}\n")
	if err := (&VideoPlayer{pipe: pipe}).SetPaused(true); err == nil {
		t.Error("SetPaused error = nil, want mpv's rejection")
	}
}

// The watcher retries on error, so a pipe that is not up yet must report one.
func TestSetPausedAndSpeed_NoPipe(t *testing.T) {
	p := &VideoPlayer{pipe: `\\.\pipe\livepaper-test-nonexistent`}
	if p.SetPaused(true) == nil {
		t.Error("SetPaused error = nil with no mpv running")
	}
	if p.SetSpeed(0.6) == nil {
		t.Error("SetSpeed error = nil with no mpv running")
	}
}

func TestSetSpeed_ClampsNonPositive(t *testing.T) {
	pipe := `\\.\pipe\livepaper-test-speed`
	received := serveMpv(t, pipe, "{\"request_id\":0,\"error\":\"success\"}\n")
	if err := (&VideoPlayer{pipe: pipe}).SetSpeed(0); err != nil {
		t.Fatalf("SetSpeed: %v", err)
	}
	if got, want := <-received, `{"command":["set_property","speed",1.00]}`+"\n"; got != want {
		t.Errorf("received %q, want %q", got, want)
	}
}
