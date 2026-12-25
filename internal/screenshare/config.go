package screenshare

import (
	"errors"
	"fmt"
	"strings"
)

// HlsConfig is the hls.js tuning sent to the player through /screen/config.
type HlsConfig struct {
	LowLatencyMode              bool `json:"lowLatencyMode"`
	LiveSyncDurationCount       int  `json:"liveSyncDurationCount"`
	LiveMaxLatencyDurationCount int  `json:"liveMaxLatencyDurationCount,omitempty"`
	MaxLiveSyncPlaybackRate     int  `json:"maxLiveSyncPlaybackRate,omitempty"`
}

// Options mirrors the command-line flags for screenshare.
type Options struct {
	Enabled        bool
	Transport      string
	Preset         string
	Latency        string
	SegmentSeconds int
	Width          int
	Height         int
	FPS            int
	BitrateMbps    int
	Source         string
	Window         string
	AudioDevice    string
}

// Config is the validated, runtime configuration used to build the ffmpeg command.
type Config struct {
	Enabled     bool
	Transport   string
	Preset      string
	LatencyMode string
	Source      string
	Window      string
	Width       int
	Height      int
	FPS         int
	BitrateMbps int
	AudioDevice string
	Audio       bool

	SegmentSeconds  int
	PlaylistSize    int
	KeyframeSeconds int
	H264Level       string
	Hls             HlsConfig
}

// Info is the JSON representation exposed to the player.
type Info struct {
	Enabled        bool      `json:"enabled"`
	Preset         string    `json:"preset"`
	LatencyMode    string    `json:"latencyMode"`
	Source         string    `json:"source"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	FPS            int       `json:"fps"`
	BitrateKbps    int       `json:"bitrateKbps"`
	Audio          bool      `json:"audioEnabled"`
	AudioDevice    string    `json:"audioDevice,omitempty"`
	Transport      string    `json:"transport"`
	Path           string    `json:"path"`
	SegmentSeconds int       `json:"segmentSeconds"`
	Hls            HlsConfig `json:"hls"`
}

type preset struct {
	width  int
	height int
	fps    int
	bps    int
}

var presets = map[string]preset{
	"low":    {width: 960, height: 540, fps: 15, bps: 2},
	"medium": {width: 1280, height: 720, fps: 30, bps: 5},
	"high":   {width: 1920, height: 1080, fps: 30, bps: 8},
	"ultra":  {width: 1920, height: 1080, fps: 60, bps: 16},
	// custom starts from medium defaults and uses explicit overrides from the UI/CLI.
	"custom": {width: 1280, height: 720, fps: 30, bps: 5},
}

type latencyMode struct {
	segmentSeconds  int
	playlistSize    int
	keyframeSeconds int
	hls             HlsConfig
}

var latencyModes = map[string]latencyMode{
	"low": {
		segmentSeconds: 1, playlistSize: 2, keyframeSeconds: 1,
		hls: HlsConfig{LowLatencyMode: true, LiveSyncDurationCount: 1, LiveMaxLatencyDurationCount: 2, MaxLiveSyncPlaybackRate: 2},
	},
	"balanced": {
		segmentSeconds: 2, playlistSize: 3, keyframeSeconds: 2,
		hls: HlsConfig{LowLatencyMode: true, LiveSyncDurationCount: 2, LiveMaxLatencyDurationCount: 4, MaxLiveSyncPlaybackRate: 2},
	},
	"stable": {
		segmentSeconds: 3, playlistSize: 4, keyframeSeconds: 3,
		hls: HlsConfig{LowLatencyMode: false, LiveSyncDurationCount: 3},
	},
}

// PresetNames returns the supported preset names in a stable order.
func PresetNames() []string {
	return []string{"low", "medium", "high", "ultra", "custom"}
}

// PresetValues returns the default capture parameters for a preset.
func PresetValues(name string) (width, height, fps, bitrateMbps int, ok bool) {
	p, ok := presets[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return 0, 0, 0, 0, false
	}
	return p.width, p.height, p.fps, p.bps, true
}

// LatencySegmentSeconds returns the default HLS segment length for a latency mode.
func LatencySegmentSeconds(name string) (int, bool) {
	lm, ok := latencyModes[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return 0, false
	}
	return lm.segmentSeconds, true
}

// LatencyNames returns the supported latency mode names in a stable order.
func LatencyNames() []string {
	return []string{"low", "balanced", "stable"}
}

// Build validates the options and fills in preset defaults.
func Build(o Options) (Config, error) {
	var c Config
	if !o.Enabled {
		return c, nil
	}

	name := strings.ToLower(strings.TrimSpace(o.Preset))
	if name == "" {
		name = "medium"
	}
	p, ok := presets[name]
	if !ok {
		return c, fmt.Errorf("unknown screen preset %q (valid: %s)", o.Preset, strings.Join(PresetNames(), ", "))
	}

	latency := strings.ToLower(strings.TrimSpace(o.Latency))
	if latency == "" {
		latency = "low"
	}
	lm, ok := latencyModes[latency]
	if !ok {
		return c, fmt.Errorf("unknown screen latency mode %q (valid: %s)", o.Latency, strings.Join(LatencyNames(), ", "))
	}

	c.Enabled = true
	c.Preset = name
	c.LatencyMode = latency
	c.Width = o.Width
	if c.Width == 0 {
		c.Width = p.width
	}
	c.Height = o.Height
	if c.Height == 0 {
		c.Height = p.height
	}
	c.FPS = o.FPS
	if c.FPS == 0 {
		c.FPS = p.fps
	}
	c.BitrateMbps = o.BitrateMbps
	if c.BitrateMbps == 0 {
		c.BitrateMbps = p.bps
	}

	c.Source = strings.ToLower(strings.TrimSpace(o.Source))
	if c.Source == "" {
		c.Source = "desktop"
	}
	if c.Source != "desktop" && c.Source != "window" {
		return c, fmt.Errorf("invalid screen source %q (valid: desktop, window)", o.Source)
	}
	c.Window = strings.TrimSpace(o.Window)
	if c.Source == "window" && c.Window == "" {
		return c, errors.New("-ss-win is required when -ss-src=window")
	}
	c.AudioDevice = strings.TrimSpace(o.AudioDevice)

	c.Transport = strings.ToLower(strings.TrimSpace(o.Transport))
	if c.Transport == "" {
		c.Transport = "hls"
	}
	if c.Transport != "hls" && c.Transport != "webrtc" {
		return c, fmt.Errorf("invalid screen transport %q (valid: hls, webrtc)", o.Transport)
	}

	if c.Width < 320 || c.Width > 7680 || c.Height < 240 || c.Height > 4320 {
		return c, fmt.Errorf("invalid screen size %dx%d", c.Width, c.Height)
	}
	if c.Width%2 != 0 || c.Height%2 != 0 {
		return c, errors.New("screen width and height must be even numbers")
	}
	if c.FPS < 1 || c.FPS > 60 {
		return c, fmt.Errorf("invalid screen fps %d (valid: 1-60)", c.FPS)
	}
	if c.BitrateMbps < 1 || c.BitrateMbps > 100 {
		return c, fmt.Errorf("invalid screen bitrate %d Mbps (valid: 1-100)", c.BitrateMbps)
	}

	c.SegmentSeconds = lm.segmentSeconds
	c.PlaylistSize = lm.playlistSize
	c.KeyframeSeconds = lm.keyframeSeconds
	c.Hls = lm.hls
	if o.SegmentSeconds != 0 {
		if o.SegmentSeconds < 1 || o.SegmentSeconds > 5 {
			return c, fmt.Errorf("invalid screen segment length %d seconds (valid: 1-5)", o.SegmentSeconds)
		}
		c.SegmentSeconds = o.SegmentSeconds
		c.KeyframeSeconds = o.SegmentSeconds
	}

	if c.FPS > 30 || c.Width*c.Height > 1920*1080 {
		c.H264Level = "4.2"
	} else {
		c.H264Level = "4.1"
	}

	return c, nil
}

// Info returns the JSON-safe view of the active configuration.
func (c Config) Info() Info {
	return Info{
		Enabled:        c.Enabled,
		Preset:         c.Preset,
		LatencyMode:    c.LatencyMode,
		Source:         c.Source,
		Width:          c.Width,
		Height:         c.Height,
		FPS:            c.FPS,
		BitrateKbps:    c.BitrateMbps * 1000,
		Audio:          c.Audio,
		AudioDevice:    c.AudioDevice,
		Transport:      c.Transport,
		Path:           "/file/screenshare.m3u8",
		SegmentSeconds: c.SegmentSeconds,
		Hls:            c.Hls,
	}
}
