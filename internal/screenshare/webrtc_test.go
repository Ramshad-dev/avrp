package screenshare

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

// Opt-in integration test: exercises offer/answer + real RTP flow from ffmpeg.
// Enable with AVRP_WEBRTC_INTEGRATION=1 on a Windows desktop with ffmpeg available.
func TestWebRTCMediaFlow(t *testing.T) {
	if os.Getenv("AVRP_WEBRTC_INTEGRATION") != "1" {
		t.Skip("set AVRP_WEBRTC_INTEGRATION=1 to run")
	}
	if runtime.GOOS != "windows" {
		t.Skip("Windows gdigrab required")
	}
	ffmpeg, err := FindFFmpeg()
	if err != nil {
		t.Skipf("ffmpeg unavailable: %v", err)
	}

	cfg, err := Build(Options{
		Enabled:   true,
		Transport: "webrtc",
		Preset:    "low",
		Width:     640,
		Height:    360,
		FPS:       10,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Audio = false

	state, err := NewWebRTC(cfg, ffmpeg)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Stop()

	offerSDP := state.OfferText()
	if offerSDP == "" {
		t.Fatal("empty offer")
	}

	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	gotTrack := make(chan struct{}, 1)
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		select {
		case gotTrack <- struct{}{}:
		default:
		}
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		t.Fatal(err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	<-gathered

	answerSDP := pc.LocalDescription().SDP
	t.Logf("answer len=%d", len(answerSDP))
	if err := state.SetAnswer(answerSDP); err != nil {
		t.Fatal(err)
	}

	select {
	case <-gotTrack:
	case <-time.After(20 * time.Second):
		t.Fatal("no media track received")
	}
}
