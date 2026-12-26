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

// Opt-in integration test: changing capture settings on a live WebRTC session
// restarts ffmpeg without dropping the peer connection or the media track.
func TestWebRTCReconfigure(t *testing.T) {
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

	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	packets := make(chan struct{}, 1000)
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		go func() {
			for {
				if _, _, err := track.ReadRTP(); err != nil {
					return
				}
				select {
				case packets <- struct{}{}:
				default:
				}
			}
		}()
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: state.OfferText()}); err != nil {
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
	if err := state.SetAnswer(pc.LocalDescription().SDP); err != nil {
		t.Fatal(err)
	}

	waitPackets := func(n int) {
		t.Helper()
		for i := 0; i < n; i++ {
			select {
			case <-packets:
			case <-time.After(20 * time.Second):
				t.Fatal("no media packets received")
			}
		}
	}
	waitPackets(5)

	state.cmdMu.Lock()
	oldCmd := state.cmd
	state.cmdMu.Unlock()

	newCfg, err := Build(Options{
		Enabled:   true,
		Transport: "webrtc",
		Preset:    "medium",
		Width:     1280,
		Height:    720,
		FPS:       30,
	})
	if err != nil {
		t.Fatal(err)
	}
	newCfg.Audio = false
	if err := state.Reconfigure(newCfg); err != nil {
		t.Fatalf("reconfigure: %v", err)
	}

	state.cmdMu.Lock()
	newCmd := state.cmd
	state.cmdMu.Unlock()
	if newCmd == oldCmd {
		t.Fatal("ffmpeg was not restarted for the new resolution")
	}
	if state.Config().Width != 1280 || state.Config().Height != 720 || state.Config().FPS != 30 {
		t.Fatalf("unexpected config after reconfigure: %+v", state.Config())
	}
	select {
	case <-state.done:
		t.Fatal("webrtc session ended after reconfigure")
	default:
	}
	waitPackets(5)
	if pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		t.Fatalf("peer connection not connected after reconfigure: %s", pc.ConnectionState())
	}
}
