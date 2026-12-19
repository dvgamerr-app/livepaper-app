package wallpaper

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// SourceCacheKey invalidates derived media when a file is replaced in place.
func SourceCacheKey(src string) (string, error) {
	path, err := filepath.Abs(src)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%d", path, info.Size(), info.ModTime().UnixNano())))
	return hex.EncodeToString(sum[:]), nil
}

// Bump only when encoding settings or output compatibility change.
const encodingVersion = 3

func VideoCachePath(src string, w, h int, profile string) (string, error) {
	key, err := SourceCacheKey(src)
	if err != nil {
		return "", fmt.Errorf("ffmpeg input: %w", err)
	}
	name := fmt.Sprintf("%s_%dx%d_%s_v%d.mp4", key, w, h, profile, encodingVersion)
	return filepath.Join(CacheDir(), name), nil
}

var videoExts = map[string]bool{
	".mp4": true, ".mkv": true, ".avi": true,
	".mov": true, ".webm": true, ".m4v": true, ".flv": true,
	".gif": true,
}

func IsVideoFile(path string) bool {
	return videoExts[strings.ToLower(filepath.Ext(path))]
}

type VideoTarget struct {
	Path string
	X, Y int
	W, H int
}

// ── Session state ─────────────────────────────────────────────────────────────
// Tracks the current video players (mpv process + desktop window) so that a new
// call to RunVideoWallpapers can cleanly tear down the previous session before
// starting a fresh one.

const wmClose uintptr = 0x0010

var (
	sessionMu      sync.Mutex
	sessionStop    chan struct{}  // closed to signal player goroutines to exit
	sessionPlayers []*VideoPlayer // one per monitor showing a video
	extraMpvArgs   []string       // extra mpv flags from settings (GPU adapter, cache cap)
)

// SetExtraMpvArgs sets additional mpv command-line flags applied to every video
// wallpaper spawned afterwards (e.g. GPU adapter selection, demuxer cache cap).
func SetExtraMpvArgs(args []string) {
	sessionMu.Lock()
	extraMpvArgs = args
	sessionMu.Unlock()
}

// stopSession kills all running mpv processes, signals goroutines to stop, and
// posts WM_CLOSE to every desktop window so their message loops exit.
// Must be called with sessionMu held.
func stopSession() {
	if sessionStop != nil {
		close(sessionStop)
		sessionStop = nil
	}
	for _, p := range sessionPlayers {
		p.kill()
		postMessageW.Call(p.hwnd, wmClose, 0, 0)
	}
	sessionPlayers = nil
}

// ── Public API ────────────────────────────────────────────────────────────────

func RunVideoWallpapers(targets []VideoTarget, onError func(string)) error {
	sessionMu.Lock()
	stopSession()
	stop := make(chan struct{})
	sessionStop = stop
	sessionMu.Unlock()

	for _, t := range targets {
		hwnd, _, err := CreateDesktopWindow(t.X, t.Y, t.W, t.H)
		if err != nil {
			return fmt.Errorf("desktop window for %s: %w", t.Path, err)
		}
		p := newVideoPlayer(t, hwnd)
		sessionMu.Lock()
		sessionPlayers = append(sessionPlayers, p)
		sessionMu.Unlock()

		go p.run(stop, onError)
	}

	RunMessageLoop()
	return nil
}

// StopVideoWallpapers tears down the current session (called on app exit or
// when switching away from video mode entirely).
func StopVideoWallpapers() {
	sessionMu.Lock()
	stopSession()
	sessionMu.Unlock()
}

// PreprocessVideo transcodes src to a resolution-matched mp4 in the livepaper
// temp dir. Returns the cached output path (skips ffmpeg if already exists).
func PreprocessVideo(src string, w, h int) (string, error) {
	tmpDir := CacheDir()
	if err := os.MkdirAll(tmpDir, 0755); err != nil {
		return "", err
	}

	out, err := VideoCachePath(src, w, h, "cli")
	if err != nil {
		return "", err
	}

	if _, err := os.Stat(out); err == nil {
		if IsPlayableVideo(out) {
			log.Printf("video cache: %s", out)
			return out, nil
		}
		// Stale cache: an earlier encode was interrupted/killed and left a
		// truncated (no moov atom) or zero-byte file. Reusing it makes both
		// ffmpeg frame extraction and mpv playback fail. Discard and re-encode.
		log.Printf("video cache invalid, re-encoding: %s", out)
		os.Remove(out)
	}

	log.Printf("transcoding %s → %dx%d ...", filepath.Base(src), w, h)
	cmd := exec.Command(MediaTool("ffmpeg"),
		"-i", src,
		"-vf", fmt.Sprintf(
			"scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d",
			w, h, w, h,
		),
		"-c:v", "libx264",
		"-crf", "23",
		"-preset", "fast",
		"-movflags", "+faststart",
		"-r", "30",
		"-an",
		"-y", out,
	)
	ConfigureBackgroundCommand(cmd)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.Remove(out)
		return "", fmt.Errorf("ffmpeg encode: %w", err)
	}

	log.Printf("transcoded: %s", out)
	return out, nil
}

// IsPlayableVideo reports whether path is a decodable video file: it must exist,
// be non-empty, and expose a positive container duration via ffprobe. A
// truncated or interrupted encode (missing moov atom) or a zero-byte file fails
// this check, letting callers re-encode instead of handing a corrupt file to
// mpv/ffmpeg (which would otherwise fail with ffmpeg exit 0xfffffffe / mpv exit 2).
//
// If ffprobe itself cannot be found, the probe is skipped and the file is assumed
// playable (only the size guard applies) so a tool-less setup does not wrongly
// reject otherwise-valid cached files.
func IsPlayableVideo(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.Size() == 0 {
		return false
	}
	cmd := exec.Command(MediaTool("ffprobe"),
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	)
	ConfigureBackgroundCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return true // ffprobe missing — can't prove it's bad, don't block
		}
		return false // non-zero exit = invalid/corrupt input
	}
	d, perr := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return perr == nil && d > 0
}

// ExtractVideoFrame extracts a single frame from the middle of the video,
// scaled and center-cropped to the given dimensions. Returns image.Image.
func ExtractVideoFrame(path string, w, h int) (image.Image, error) {
	seekSec := VideoMidSec(path)

	cmd := exec.Command(MediaTool("ffmpeg"),
		"-ss", fmt.Sprintf("%.3f", seekSec),
		"-i", path,
		"-vf", fmt.Sprintf(
			"scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d",
			w, h, w, h,
		),
		"-frames:v", "1",
		"-f", "image2pipe",
		"-vcodec", "png",
		"-",
	)
	ConfigureBackgroundCommand(cmd)
	// Capture stderr so a failure carries ffmpeg's reason (e.g. "moov atom not
	// found") instead of a bare exit status that hides the root cause.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil && len(out) == 0 {
		err = errors.New("no frame produced")
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = strings.TrimSpace(msg[i+1:]) // keep only ffmpeg's final line
		}
		if msg != "" {
			return nil, fmt.Errorf("ffmpeg frame extract: %w (%s)", err, msg)
		}
		return nil, fmt.Errorf("ffmpeg frame extract: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	return img, err
}

// VideoMidSec returns the timestamp (seconds) at the midpoint of the video.
func VideoMidSec(path string) float64 {
	cmd := exec.Command(MediaTool("ffprobe"),
		"-v", "quiet",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		path,
	)
	ConfigureBackgroundCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || f <= 0 {
		return 0
	}
	return f / 2
}

// ── Internal ──────────────────────────────────────────────────────────────────

// classifyMpvExit interprets an mpv process exit error against mpv's documented
// exit codes. `recoverable` reports whether restarting mpv with the same file
// and arguments could plausibly succeed.
//
//	1 = mpv failed to initialize (invalid option / no usable video output)
//	2 = the file could not be played (corrupt, unsupported, or missing)
//
// Both are permanent for an unchanged file+args, so neither is recoverable —
// retrying would just spin. (The previous code mislabeled 2 as "bad arguments".)
func classifyMpvExit(err error) (code int, msg string, recoverable bool) {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return -1, "mpv did not start (binary missing or spawn failed)", false
	}
	switch ee.ExitCode() {
	case 1:
		return 1, "mpv failed to initialize — invalid option or no usable video output", false
	case 2:
		return 2, "mpv could not play the file — corrupt, unsupported, or missing", false
	default:
		return ee.ExitCode(), "mpv exited unexpectedly", true
	}
}
