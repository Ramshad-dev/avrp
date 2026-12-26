package server

import (
	"encoding/json"
	"mime"
	"net/http"
	"path/filepath"
	"sync"

	"github.com/mysterion/avrp/internal/screenshare"
)

var (
	screenMu      sync.RWMutex
	screenInfo    screenshare.Info
	screenDir     string
	screenOptions screenshare.Options
	activeCapture *screenshare.Capture
)

func init() {
	_ = mime.AddExtensionType(".m3u8", "application/vnd.apple.mpegurl")
	_ = mime.AddExtensionType(".ts", "video/mp2t")
}

// SetScreenshare registers an already running capture (used at startup).
func SetScreenshare(info screenshare.Info, dir string) {
	screenMu.Lock()
	screenInfo = info
	screenDir = dir
	screenMu.Unlock()
}

// ScreenshareState returns a snapshot of the active screenshare configuration.
func ScreenshareState() (screenshare.Info, screenshare.Options) {
	screenMu.RLock()
	defer screenMu.RUnlock()
	return screenInfo, screenOptions
}

// ApplyScreenshare stops the current capture and starts a new one according to opts.
// When opts.Enabled is false it only stops the active capture.
func ApplyScreenshare(opts screenshare.Options) error {
	screenMu.Lock()
	defer screenMu.Unlock()

	if !opts.Enabled {
		stopActiveScreenshareLocked()
		screenInfo = screenshare.Info{}
		screenDir = ""
		screenOptions = screenshare.Options{}
		return nil
	}

	// Changing capture settings on a live WebRTC session restarts only ffmpeg
	// on the existing peer connection, so the player keeps watching.
	// Always look up the active state: a player reload gets a fresh offer via
	// WebRTCFreshOffer, which replaces the session behind admin's back.
	if opts.Transport == "webrtc" {
		if state := screenshare.ActiveWebRTC(); state != nil {
			cfg, err := screenshare.Build(opts)
			if err != nil {
				return err
			}
			ffmpeg, err := screenshare.FindFFmpeg()
			if err != nil {
				return err
			}
			cfg.AudioDevice, cfg.Audio = screenshare.PickAudioDevice(ffmpeg, cfg.AudioDevice)
			if err := state.Reconfigure(cfg); err == nil {
				screenInfo = cfg.Info()
				screenOptions = opts
				return nil
			}
		}
	}

	stopActiveScreenshareLocked()

	cfg, err := screenshare.Build(opts)
	if err != nil {
		return err
	}
	ffmpeg, err := screenshare.FindFFmpeg()
	if err != nil {
		return err
	}

	cfg.AudioDevice, cfg.Audio = screenshare.PickAudioDevice(ffmpeg, cfg.AudioDevice)

	if cfg.Transport == "webrtc" {
		state, err := screenshare.NewWebRTC(cfg, ffmpeg)
		if err != nil {
			return err
		}
		screenInfo = cfg.Info()
		screenDir = state.Dir()
	} else {
		capture, err := screenshare.Start(cfg, ffmpeg)
		if err != nil {
			return err
		}
		activeCapture = capture
		screenInfo = cfg.Info()
		screenDir = capture.Dir()
	}
	screenOptions = opts
	return nil
}

func stopActiveScreenshareLocked() {
	if activeCapture != nil {
		activeCapture.Stop()
		activeCapture = nil
	}
	screenshare.StopCurrentWebRTC()
}

// StopScreenshare stops capture without changing the stored options.
func StopScreenshare() {
	screenMu.Lock()
	defer screenMu.Unlock()
	stopActiveScreenshareLocked()
	screenInfo = screenshare.Info{}
	screenDir = ""
}

func currentScreenshare() (screenshare.Info, string) {
	screenMu.RLock()
	defer screenMu.RUnlock()
	return screenInfo, screenDir
}

type noStoreHandler struct {
	next http.Handler
}

func (h noStoreHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	h.next.ServeHTTP(w, r)
}

func screenshareConfigHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	info, _ := currentScreenshare()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(info)
}

// mountScreenshare exposes the synthetic playlist and its segments inside the
// existing /file/ namespace so the player's file browser can open it directly.
// Routes are always registered so the admin UI can toggle screenshare at runtime.
func mountScreenshare(mux *http.ServeMux) {
	mux.HandleFunc("/screen/config", screenshareConfigHandler)

	playlist := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info, dir := currentScreenshare()
		if !info.Enabled || dir == "" || info.Transport == "webrtc" {
			http.NotFound(w, r)
			return
		}
		// ffmpeg writes absolute segment URLs via -hls_base_url.
		http.ServeFile(w, r, filepath.Join(dir, screenshare.PlaylistName))
	})
	mux.Handle("/file/screenshare.m3u8", noStoreHandler{next: playlist})

	segments := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info, dir := currentScreenshare()
		if !info.Enabled || dir == "" || info.Transport == "webrtc" {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix("/file/screenshare/", http.FileServer(http.Dir(dir))).ServeHTTP(w, r)
	})
	mux.Handle("/file/screenshare/", noStoreHandler{next: segments})
}
