package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/mysterion/avrp/internal/screenshare"
	"github.com/pion/webrtc/v4"
)

func TestLiveWebRTCReconfigureViaAdmin(t *testing.T) {
	if os.Getenv("AVRP_WEBRTC_INTEGRATION") != "1" {
		t.Skip("set AVRP_WEBRTC_INTEGRATION=1 to run")
	}
	if runtime.GOOS != "windows" {
		t.Skip("Windows gdigrab required")
	}

	mux := buildMux()
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: mux}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	base := "http://" + ln.Addr().String()

	post := func(path string, body any) {
		t.Helper()
		b, _ := json.Marshal(body)
		res, err := http.Post(base+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode >= 400 {
			out, _ := io.ReadAll(res.Body)
			t.Fatalf("%s: %d %s", path, res.StatusCode, out)
		}
	}
	get := func(path string) []byte {
		t.Helper()
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 400 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, out)
		}
		return out
	}

	post("/admin/screenshare", map[string]any{
		"enabled": true, "transport": "webrtc", "preset": "low", "source": "desktop",
	})
	defer ApplyScreenshare(screenshare.Options{})

	var offer struct {
		Type string `json:"type"`
		SDP  string `json:"sdp"`
	}
	if err := json.Unmarshal(get("/screen/webrtc/offer"), &offer); err != nil {
		t.Fatal(err)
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
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.SDP}); err != nil {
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
	post("/screen/webrtc/answer", map[string]string{"type": "answer", "sdp": pc.LocalDescription().SDP})

	for i := 0; i < 5; i++ {
		select {
		case <-packets:
		case <-time.After(20 * time.Second):
			t.Fatal("no media before reconfigure")
		}
	}

	// Apply a new custom resolution through the admin endpoint.
	post("/admin/screenshare", map[string]any{
		"enabled": true, "transport": "webrtc", "preset": "custom",
		"width": 1024, "height": 576, "fps": 24, "bitrateMbps": 7, "source": "desktop",
	})

	var info screenshare.Info
	if err := json.Unmarshal(get("/screen/config"), &info); err != nil {
		t.Fatal(err)
	}
	if info.Width != 1024 || info.Height != 576 || info.FPS != 24 {
		t.Fatalf("unexpected /screen/config: %+v", info)
	}
	for i := 0; i < 5; i++ {
		select {
		case <-packets:
		case <-time.After(20 * time.Second):
			t.Fatal("media stopped after admin reconfigure")
		}
	}
	if pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		t.Fatalf("connection state: %s", pc.ConnectionState())
	}
}

// A second player (e.g. reopening the player after leaving /admin) gets a fresh
// offer; the next admin apply must reconfigure that live session instead of
// tearing it down and creating another offer the player never negotiated.
func TestWebRTCSurvivesFreshOfferAndAdminApply(t *testing.T) {
	if os.Getenv("AVRP_WEBRTC_INTEGRATION") != "1" {
		t.Skip("set AVRP_WEBRTC_INTEGRATION=1 to run")
	}
	if runtime.GOOS != "windows" {
		t.Skip("Windows gdigrab required")
	}

	mux := buildMux()
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: mux}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	base := "http://" + ln.Addr().String()

	post := func(path string, body any) {
		t.Helper()
		b, _ := json.Marshal(body)
		res, err := http.Post(base+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode >= 400 {
			out, _ := io.ReadAll(res.Body)
			t.Fatalf("%s: %d %s", path, res.StatusCode, out)
		}
	}
	get := func(path string) []byte {
		t.Helper()
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 400 {
			t.Fatalf("%s: %d %s", path, res.StatusCode, out)
		}
		return out
	}

	post("/admin/screenshare", map[string]any{
		"enabled": true, "transport": "webrtc", "preset": "low", "source": "desktop",
	})
	defer ApplyScreenshare(screenshare.Options{})

	connect := func() (*webrtc.PeerConnection, <-chan struct{}) {
		t.Helper()
		var offer struct {
			Type string `json:"type"`
			SDP  string `json:"sdp"`
		}
		if err := json.Unmarshal(get("/screen/webrtc/offer"), &offer); err != nil {
			t.Fatal(err)
		}
		me := &webrtc.MediaEngine{}
		if err := me.RegisterDefaultCodecs(); err != nil {
			t.Fatal(err)
		}
		pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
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
		if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.SDP}); err != nil {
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
		post("/screen/webrtc/answer", map[string]string{"type": "answer", "sdp": pc.LocalDescription().SDP})
		for i := 0; i < 5; i++ {
			select {
			case <-packets:
			case <-time.After(20 * time.Second):
				t.Fatal("no media packets after connecting")
			}
		}
		return pc, packets
	}

	pc1, _ := connect()
	defer pc1.Close()

	// Leaving /admin and opening the player again requests a fresh offer.
	pc2, packets := connect()
	defer pc2.Close()

	// Applying a new resolution in /admin after the player was reopened must
	// reconfigure the second player's live session instead of leaking it and
	// starting a third, unnegotiated session.
	post("/admin/screenshare", map[string]any{
		"enabled": true, "transport": "webrtc", "preset": "custom",
		"width": 1024, "height": 576, "fps": 24, "bitrateMbps": 7, "source": "desktop",
	})

	for i := 0; i < 5; i++ {
		select {
		case <-packets:
		case <-time.After(20 * time.Second):
			t.Fatal("media stopped after admin apply following a fresh offer")
		}
	}
	if pc2.ConnectionState() != webrtc.PeerConnectionStateConnected {
		t.Fatalf("connection state: %s", pc2.ConnectionState())
	}
	state := screenshare.ActiveWebRTC()
	if state == nil || state.LastAnswer() != pc2.LocalDescription().SDP {
		t.Fatal("admin apply replaced the active webrtc session instead of reconfiguring it")
	}
	if state.Config().Width != 1024 || state.Config().Height != 576 {
		t.Fatalf("admin apply did not update the active session config: %+v", state.Config())
	}
}
