package screenshare

import "testing"

func TestBuildDefaults(t *testing.T) {
	c, err := Build(Options{Enabled: true, Preset: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Width != 1920 || c.Height != 1080 || c.FPS != 30 || c.BitrateMbps != 8 {
		t.Fatalf("unexpected preset values: %+v", c)
	}
	if c.H264Level != "4.1" {
		t.Fatalf("expected level 4.1, got %s", c.H264Level)
	}
	if c.LatencyMode != "low" || c.SegmentSeconds != 1 || c.PlaylistSize != 2 || c.KeyframeSeconds != 1 {
		t.Fatalf("unexpected low-latency defaults: %+v", c)
	}
	if !c.Hls.LowLatencyMode || c.Hls.LiveSyncDurationCount != 1 {
		t.Fatalf("unexpected hls tuning: %+v", c.Hls)
	}
}

func TestBuildLatencyModes(t *testing.T) {
	stable, err := Build(Options{Enabled: true, Preset: "high", Latency: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	if stable.SegmentSeconds != 3 || stable.PlaylistSize != 4 || stable.Hls.LowLatencyMode {
		t.Fatalf("unexpected stable mode: %+v, %+v", stable, stable.Hls)
	}

	balanced, err := Build(Options{Enabled: true, Latency: "balanced"})
	if err != nil {
		t.Fatal(err)
	}
	if balanced.SegmentSeconds != 2 || balanced.PlaylistSize != 3 {
		t.Fatalf("unexpected balanced mode: %+v", balanced)
	}
}

func TestBuildSegmentOverride(t *testing.T) {
	c, err := Build(Options{Enabled: true, Latency: "low", SegmentSeconds: 2})
	if err != nil {
		t.Fatal(err)
	}
	if c.SegmentSeconds != 2 || c.KeyframeSeconds != 2 || c.PlaylistSize != 2 {
		t.Fatalf("segment override not applied: %+v", c)
	}
}

func TestBuildOverrides(t *testing.T) {
	c, err := Build(Options{
		Enabled:     true,
		Preset:      "medium",
		Width:       1280,
		Height:      720,
		FPS:         60,
		BitrateMbps: 12,
		Source:      "desktop",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.FPS != 60 || c.BitrateMbps != 12 {
		t.Fatalf("overrides not applied: %+v", c)
	}
	if c.H264Level != "4.2" {
		t.Fatalf("expected level 4.2 for 60 fps, got %s", c.H264Level)
	}
}

func TestBuildRejectsInvalid(t *testing.T) {
	tests := []Options{
		{Enabled: true, Preset: "nope"},
		{Enabled: true, Width: 1281},
		{Enabled: true, FPS: 61},
		{Enabled: true, BitrateMbps: -1, Preset: "medium"},
		{Enabled: true, Source: "window"},
		{Enabled: true, Latency: "realtime"},
		{Enabled: true, SegmentSeconds: 6},
	}
	for i, o := range tests {
		if _, err := Build(o); err == nil {
			t.Fatalf("case %d should have failed", i)
		}
	}
}

func TestBuildDisabled(t *testing.T) {
	c, err := Build(Options{})
	if err != nil || c.Enabled {
		t.Fatalf("disabled config should be empty: %+v, %v", c, err)
	}
}
