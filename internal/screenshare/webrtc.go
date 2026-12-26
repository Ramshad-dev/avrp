package screenshare

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mysterion/avrp/internal/utils"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// ICEServer represents a WebRTC ICE server entry exposed to clients.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type reconfigureRequest struct {
	cfg Config
	ack chan error
}

type WebRTCState struct {
	cfgMu  sync.RWMutex
	cfg    Config
	ffmpeg string
	dir    string

	cmdMu     sync.Mutex
	cmd       *exec.Cmd
	done      chan struct{}
	stop      chan struct{}
	restartCh chan reconfigureRequest

	stopOnce sync.Once
	doneOnce sync.Once

	pc *webrtc.PeerConnection

	offerMu    sync.Mutex
	offerText  string
	offerReady chan struct{}

	answerMu   sync.Mutex
	answerChan chan string
	lastAnswer string

	iceURLs []string
}

var (
	webRTCStateMu sync.Mutex
	freshOfferMu  sync.Mutex
	webRTCState   *WebRTCState
	webrtcCfg     Config
	webrtcFFmpeg  string
)

// SetWebRTCState replaces the active WebRTC session, stopping the previous one.
func SetWebRTCState(s *WebRTCState) {
	webRTCStateMu.Lock()
	old := webRTCState
	webRTCState = s
	if s == nil {
		webrtcCfg = Config{}
		webrtcFFmpeg = ""
	}
	webRTCStateMu.Unlock()

	if old != nil && old != s {
		old.Stop()
	}
}

// ActiveWebRTC returns the currently active WebRTC session, or nil.
func ActiveWebRTC() *WebRTCState {
	webRTCStateMu.Lock()
	defer webRTCStateMu.Unlock()
	return webRTCState
}

// StopCurrentWebRTC stops the active session and clears the saved config so
// stale offers cannot be served after screenshare is disabled or restarted.
func StopCurrentWebRTC() {
	SetWebRTCState(nil)
}

func NewWebRTC(cfg Config, ffmpeg string) (*WebRTCState, error) {
	if !cfg.Enabled {
		return nil, errors.New("screenshare is not enabled")
	}
	if runtime.GOOS != "windows" {
		return nil, errors.New("screenshare WebRTC currently requires Windows gdigrab")
	}
	if ffmpeg == "" {
		return nil, errors.New("ffmpeg path is required")
	}

	StopCurrentWebRTC()

	dir := filepath.Join(utils.ConfigDir, "screenshare-webrtc")
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	s, err := newWebRTCState(cfg, ffmpeg, dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	webRTCStateMu.Lock()
	webrtcCfg = cfg
	webrtcFFmpeg = ffmpeg
	webRTCStateMu.Unlock()
	SetWebRTCState(s)
	return s, nil
}

func newWebRTCState(cfg Config, ffmpeg, dir string) (*WebRTCState, error) {
	mediaEngine := &webrtc.MediaEngine{}
	// Offer H.264 level 4.2 first so resolution/FPS changes up to 1080p60 on
	// an existing peer connection stay within the negotiated decoder level.
	if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeH264,
			ClockRate:   90000,
			SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e02a",
		},
		PayloadType: 110,
	}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, fmt.Errorf("register h264 level 4.2: %w", err)
	}
	if err := mediaEngine.RegisterDefaultCodecs(); err != nil {
		return nil, fmt.Errorf("register codecs: %w", err)
	}

	api := webrtc.NewAPI(webrtc.WithMediaEngine(mediaEngine))
	pc, err := api.NewPeerConnection(webrtc.Configuration{
		ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}},
	})
	if err != nil {
		return nil, fmt.Errorf("create peer connection: %w", err)
	}

	videoTrack, err := webrtc.NewTrackLocalStaticRTP(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000},
		"video", "screenshare",
	)
	if err != nil {
		_ = pc.Close()
		return nil, fmt.Errorf("create video track: %w", err)
	}
	videoSender, err := pc.AddTrack(videoTrack)
	if err != nil {
		_ = pc.Close()
		return nil, fmt.Errorf("add video track: %w", err)
	}

	var audioTrack *webrtc.TrackLocalStaticRTP
	if cfg.Audio && cfg.AudioDevice != "" {
		audioTrack, err = webrtc.NewTrackLocalStaticRTP(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2},
			"audio", "screenshare",
		)
		if err != nil {
			_ = pc.Close()
			return nil, fmt.Errorf("create audio track: %w", err)
		}
		if _, err := pc.AddTrack(audioTrack); err != nil {
			_ = pc.Close()
			return nil, fmt.Errorf("add audio track: %w", err)
		}
	}

	drainRTCP(videoSender)

	s := &WebRTCState{
		cfg:        cfg,
		ffmpeg:     ffmpeg,
		dir:        dir,
		done:       make(chan struct{}),
		stop:       make(chan struct{}),
		restartCh:  make(chan reconfigureRequest, 1),
		offerReady: make(chan struct{}),
		answerChan: make(chan string, 1),
		iceURLs:    []string{"stun:stun.l.google.com:19302"},
		pc:         pc,
	}

	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		log.Printf("screenshare: webrtc ice state: %s", state.String())
		if state == webrtc.ICEConnectionStateFailed || state == webrtc.ICEConnectionStateClosed {
			s.killFFmpeg()
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		_ = pc.Close()
		return nil, fmt.Errorf("create offer: %w", err)
	}
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		_ = pc.Close()
		return nil, fmt.Errorf("set local description: %w", err)
	}
	<-gatherComplete

	local := pc.LocalDescription()
	if local == nil {
		_ = pc.Close()
		return nil, errors.New("missing local description")
	}
	s.setOfferText(local.SDP)

	go s.run(videoTrack, audioTrack)
	return s, nil
}

func drainRTCP(sender *webrtc.RTPSender) {
	go func() {
		buf := make([]byte, 1500)
		for {
			if _, _, err := sender.Read(buf); err != nil {
				return
			}
		}
	}()
}

func (s *WebRTCState) Config() Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func (s *WebRTCState) setConfig(cfg Config) {
	s.cfgMu.Lock()
	s.cfg = cfg
	s.cfgMu.Unlock()
}

func (s *WebRTCState) Dir() string { return s.dir }

func (s *WebRTCState) markDone() {
	s.doneOnce.Do(func() { close(s.done) })
}

func (s *WebRTCState) killFFmpeg() {
	s.cmdMu.Lock()
	defer s.cmdMu.Unlock()
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
}

func (s *WebRTCState) setCmd(cmd *exec.Cmd) {
	s.cmdMu.Lock()
	s.cmd = cmd
	s.cmdMu.Unlock()
}

func (s *WebRTCState) run(videoTrack, audioTrack *webrtc.TrackLocalStaticRTP) {
	defer s.markDone()

	answer, err := s.waitForAnswer(2 * time.Minute)
	if err != nil {
		log.Printf("screenshare: webrtc answer not received: %v", err)
		_ = s.pc.Close()
		return
	}
	if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		log.Printf("screenshare: set remote description failed: %v", err)
		_ = s.pc.Close()
		return
	}

	videoConn, videoPort, err := listenRTP()
	if err != nil {
		log.Printf("screenshare: webrtc video udp bind: %v", err)
		_ = s.pc.Close()
		return
	}
	defer videoConn.Close()

	var audioConn *net.UDPConn
	audioPort := 0
	if audioTrack != nil {
		audioConn, audioPort, err = listenRTP()
		if err != nil {
			log.Printf("screenshare: webrtc audio udp bind: %v", err)
			_ = s.pc.Close()
			return
		}
		defer audioConn.Close()
	}

	go forwardRTP(videoConn, videoTrack)
	if audioConn != nil && audioTrack != nil {
		go forwardRTP(audioConn, audioTrack)
	}

	var pendingAck chan error
	ack := func(err error) {
		if pendingAck != nil {
			pendingAck <- err
			pendingAck = nil
		}
	}

	for {
		cfg := s.Config()
		args := buildWebRTCArgs(cfg, videoPort, audioPort, audioTrack != nil)
		log.Printf("screenshare: starting webrtc %s %dx%d@%d, %d Mbps, audio=%v",
			cfg.Source, cfg.Width, cfg.Height, cfg.FPS, cfg.BitrateMbps, audioTrack != nil)

		cmd := exec.Command(s.ffmpeg, args...)
		cmd.Stdout = nil
		cmd.Stderr = os.Stderr
		s.setCmd(cmd)
		if err := cmd.Start(); err != nil {
			log.Printf("screenshare: ffmpeg start failed: %v", err)
			ack(err)
			_ = s.pc.Close()
			return
		}
		ack(nil)

		cmdDone := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(cmdDone)
		}()

		select {
		case <-cmdDone:
			log.Println("screenshare: webrtc ffmpeg exited")
			// A reconfigure may have killed ffmpeg to restart it with new settings.
			select {
			case req := <-s.restartCh:
				s.setConfig(req.cfg)
				pendingAck = req.ack
				continue
			default:
			}
			_ = s.pc.Close()
			s.killFFmpeg()
			return
		case req := <-s.restartCh:
			s.setConfig(req.cfg)
			s.killFFmpeg()
			<-cmdDone
			pendingAck = req.ack
			continue
		case <-s.stop:
			log.Println("screenshare: webrtc stopping")
			ack(errors.New("webrtc state stopped"))
			_ = s.pc.Close()
			s.killFFmpeg()
			<-cmdDone
			return
		}
	}
}

// Reconfigure applies new capture settings to a live WebRTC session by
// restarting only ffmpeg on the same peer connection and RTP ports, so the
// browser keeps playing without re-signaling. It returns an error when a
// full session restart is required (e.g. the audio track changed).
func (s *WebRTCState) Reconfigure(cfg Config) error {
	if s == nil {
		return errors.New("no active webrtc session")
	}
	select {
	case <-s.stop:
		return errors.New("webrtc state stopped")
	case <-s.done:
		return errors.New("webrtc state done")
	default:
	}

	cur := s.Config()
	if (cur.Audio && cur.AudioDevice != "") != (cfg.Audio && cfg.AudioDevice != "") {
		return errors.New("audio track change requires a new peer connection")
	}

	webRTCStateMu.Lock()
	webrtcCfg = cfg
	webRTCStateMu.Unlock()
	s.setConfig(cfg)

	// Before the browser answers, ffmpeg has not started yet; run() will pick
	// up the new config when it does.
	if s.LastAnswer() == "" {
		return nil
	}

	req := reconfigureRequest{cfg: cfg, ack: make(chan error, 1)}
	select {
	case s.restartCh <- req:
	case <-s.done:
		return errors.New("webrtc state done")
	case <-s.stop:
		return errors.New("webrtc state stopped")
	case <-time.After(10 * time.Second):
		return errors.New("webrtc reconfigure timed out")
	}
	select {
	case err := <-req.ack:
		return err
	case <-s.done:
		return errors.New("webrtc state done")
	case <-time.After(10 * time.Second):
		return errors.New("webrtc reconfigure timed out")
	}
}

func listenRTP() (*net.UDPConn, int, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return nil, 0, err
	}
	return conn, conn.LocalAddr().(*net.UDPAddr).Port, nil
}

func forwardRTP(conn *net.UDPConn, track *webrtc.TrackLocalStaticRTP) {
	buf := make([]byte, 65535)
	var packet rtp.Packet
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if err := packet.Unmarshal(buf[:n]); err != nil {
			continue
		}
		p := packet.Clone()
		if err := track.WriteRTP(p); err != nil {
			return
		}
	}
}

func buildWebRTCArgs(cfg Config, videoPort, audioPort int, audio bool) []string {
	input := "desktop"
	if cfg.Source == "window" {
		input = "title=" + cfg.Window
	}

	args := []string{
		"-hide_banner",
		"-loglevel", "warning",
		"-y",
		"-thread_queue_size", "4096",
		"-f", "gdigrab",
		"-framerate", fmt.Sprintf("%d", cfg.FPS),
		"-draw_mouse", "1",
		"-i", input,
	}

	if audio && cfg.AudioDevice != "" {
		args = append(args,
			"-thread_queue_size", "4096",
			"-f", "dshow",
			"-i", "audio="+cfg.AudioDevice,
		)
	}

	vf := fmt.Sprintf(
		"scale=%d:%d:force_original_aspect_ratio=decrease:flags=lanczos,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,setsar=1",
		cfg.Width, cfg.Height, cfg.Width, cfg.Height,
	)
	gop := cfg.FPS * cfg.KeyframeSeconds
	maxRateKbps := cfg.BitrateMbps * 1200
	bufSizeMb := cfg.BitrateMbps * 2

	args = append(args,
		"-map", "0:v:0",
		"-vf", vf,
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-tune", "zerolatency",
		"-bf", "0",
		"-g", fmt.Sprintf("%d", gop),
		"-keyint_min", fmt.Sprintf("%d", gop),
		"-sc_threshold", "0",
		"-x264-params", "repeat-headers=1",
		"-pix_fmt", "yuv420p",
		"-profile:v", "baseline",
		"-level:v", cfg.H264Level,
		"-b:v", fmt.Sprintf("%dM", cfg.BitrateMbps),
		"-maxrate", fmt.Sprintf("%dk", maxRateKbps),
		"-bufsize", fmt.Sprintf("%dM", bufSizeMb),
		"-f", "rtp",
		fmt.Sprintf("rtp://127.0.0.1:%d", videoPort),
	)

	if audio && cfg.AudioDevice != "" {
		audioBitrate := 96
		if cfg.BitrateMbps >= 16 {
			audioBitrate = 128
		}
		args = append(args,
			"-map", "1:a:0",
			"-c:a", "libopus",
			"-b:a", fmt.Sprintf("%dk", audioBitrate),
			"-ar", "48000",
			"-ac", "2",
			"-f", "rtp",
			fmt.Sprintf("rtp://127.0.0.1:%d", audioPort),
		)
	}

	return args
}

func (s *WebRTCState) waitForAnswer(timeout time.Duration) (string, error) {
	select {
	case ans := <-s.answerChan:
		return ans, nil
	case <-time.After(timeout):
		return "", fmt.Errorf("timed out waiting for browser answer (%s)", timeout)
	case <-s.stop:
		return "", errors.New("webrtc state stopped")
	}
}

func (s *WebRTCState) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stop)
		_ = s.pc.Close()
		s.killFFmpeg()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			log.Println("screenshare: webrtc did not exit in time")
		}
		if err := os.RemoveAll(s.dir); err != nil {
			log.Printf("screenshare: could not clean %s: %v", s.dir, err)
		}
		log.Println("screenshare: webrtc stopped")
	})
}

func (s *WebRTCState) setOfferText(text string) {
	s.offerMu.Lock()
	s.offerText = text
	close(s.offerReady)
	s.offerReady = make(chan struct{})
	s.offerMu.Unlock()
}

func (s *WebRTCState) OfferText() string {
	s.offerMu.Lock()
	defer s.offerMu.Unlock()
	return s.offerText
}

func (s *WebRTCState) OfferReady() <-chan struct{} {
	s.offerMu.Lock()
	ch := s.offerReady
	s.offerMu.Unlock()
	return ch
}

func (s *WebRTCState) SetAnswer(answer string) error {
	if strings.TrimSpace(answer) == "" {
		return errors.New("empty answer")
	}
	s.answerMu.Lock()
	s.lastAnswer = answer
	s.answerMu.Unlock()

	select {
	case s.answerChan <- answer:
	default:
	}
	return nil
}

func (s *WebRTCState) LastAnswer() string {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	return s.lastAnswer
}

func (s *WebRTCState) ICEServers() []ICEServer {
	out := make([]ICEServer, 0, len(s.iceURLs))
	for _, u := range s.iceURLs {
		out = append(out, ICEServer{URLs: []string{u}})
	}
	if len(out) == 0 {
		out = append(out, ICEServer{URLs: []string{"stun:stun.l.google.com:19302"}})
	}
	return out
}

// WebRTCFreshOffer creates a new WebRTC peer connection/offer for a client,
// replacing any previous session. This allows reconnects after a player reload.
func WebRTCFreshOffer() (string, error) {
	freshOfferMu.Lock()
	defer freshOfferMu.Unlock()

	webRTCStateMu.Lock()
	cfg, ffmpeg := webrtcCfg, webrtcFFmpeg
	webRTCStateMu.Unlock()
	if !cfg.Enabled {
		return "", errors.New("webrtc screenshare is not enabled")
	}

	SetWebRTCState(nil)

	dir := filepath.Join(utils.ConfigDir, "screenshare-webrtc")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	s, err := newWebRTCState(cfg, ffmpeg, dir)
	if err != nil {
		return "", err
	}
	webRTCStateMu.Lock()
	webrtcCfg = cfg
	webrtcFFmpeg = ffmpeg
	webRTCStateMu.Unlock()
	SetWebRTCState(s)
	return s.OfferText(), nil
}

// Package-level helpers used by HTTP handlers.
func WebRTCOfferText() string {
	webRTCStateMu.Lock()
	active := webRTCState
	enabled := webrtcCfg.Enabled
	webRTCStateMu.Unlock()

	if !enabled {
		return ""
	}
	if active != nil && active.LastAnswer() == "" {
		select {
		case <-active.done:
		default:
			return active.OfferText()
		}
	}
	sdp, err := WebRTCFreshOffer()
	if err != nil {
		log.Printf("screenshare: webrtc offer failed: %v", err)
		return ""
	}
	return sdp
}

func WebRTCAnswerText(answer string) error {
	webRTCStateMu.Lock()
	active := webRTCState
	webRTCStateMu.Unlock()

	if active == nil {
		return errors.New("webrtc screenshare is not enabled")
	}
	return active.SetAnswer(answer)
}

func WebRTCIceServers() []ICEServer {
	webRTCStateMu.Lock()
	active := webRTCState
	webRTCStateMu.Unlock()
	if active != nil {
		return active.ICEServers()
	}
	return []ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
}
