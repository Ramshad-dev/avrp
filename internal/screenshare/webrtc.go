package screenshare

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mysterion/avrp/internal/utils"
)

const (
	iceHTTPTimeout = 30 * time.Second
)

// ICEServer represents a single WebRTC ICE server entry.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type WebRTCState struct {
	cfg Config
	dir string

	done     chan struct{}
	stopOnce sync.Once

	offerMu    sync.Mutex
	offerText  string
	offerReady chan struct{}

	answerMu   sync.Mutex
	lastAnswer string

	iceMu    sync.Mutex
	iceReady chan struct{}
	iceURLs  []string
}

var (
	webRTCStateMu sync.Mutex
	webRTCState   *WebRTCState
)

// SetWebRTCState registers the active WebRTC capture for the HTTP handlers.
func SetWebRTCState(s *WebRTCState) {
	webRTCStateMu.Lock()
	defer webRTCStateMu.Unlock()
	webRTCState = s
}

func currentWebRTCState() *WebRTCState {
	webRTCStateMu.Lock()
	defer webRTCStateMu.Unlock()
	return webRTCState
}

func NewWebRTC(cfg Config, ffmpeg string) (*WebRTCState, error) {
	if !cfg.Enabled {
		return nil, errors.New("screenshare is not enabled")
	}
	if runtime.GOOS != "windows" {
		return nil, errors.New("screenshare WebRTC currently requires Windows gdigrab")
	}

	dir := filepath.Join(utils.ConfigDir, "screenshare-webrtc")
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	s := &WebRTCState{
		cfg:        cfg,
		dir:        dir,
		done:       make(chan struct{}),
		offerReady: make(chan struct{}),
		iceReady:   make(chan struct{}),
	}

	go func() {
		defer close(s.done)
		s.run()
	}()

	return s, nil
}

func (s *WebRTCState) Config() Config {
	return s.cfg
}

func (s *WebRTCState) Dir() string {
	return s.dir
}

func (s *WebRTCState) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
			log.Println("screenshare: webrtc did not exit in time")
		}
		if err := os.RemoveAll(s.dir); err != nil {
			log.Printf("screenshare: could not clean %s: %v", s.dir, err)
		}
		log.Println("screenshare: webrtc stopped")
	})
}

func (s *WebRTCState) run() {
	if err := s.refreshICE(); err != nil {
		log.Printf("screenshare: ice refresh failed: %v", err)
	}

	// WebRTC media is not yet wired to ffmpeg; expose a placeholder offer so the
	// signaling endpoints stay usable while the media path is added.
	s.writeOfferText(fmt.Sprintf("screenshare %s %dx%d", s.cfg.Source, s.cfg.Width, s.cfg.Height))

	go s.periodicICE()
}

func (s *WebRTCState) writeOfferText(text string) {
	s.offerMu.Lock()
	defer s.offerMu.Unlock()

	if text != s.offerText {
		s.offerText = text
		close(s.offerReady)
		s.offerReady = make(chan struct{})
	}
}

func (s *WebRTCState) OfferText() string {
	s.offerMu.Lock()
	defer s.offerMu.Unlock()
	return s.offerText
}

func (s *WebRTCState) WaitOffer() <-chan struct{} {
	return s.offerReady
}

func (s *WebRTCState) SetAnswer(answer string) error {
	if strings.TrimSpace(answer) == "" {
		return errors.New("empty answer")
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	s.lastAnswer = answer
	return nil
}

func (s *WebRTCState) LastAnswer() string {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	return s.lastAnswer
}

func (s *WebRTCState) ICEServers() []ICEServer {
	s.iceMu.Lock()
	defer s.iceMu.Unlock()
	if len(s.iceURLs) == 0 {
		// Fall back to a public STUN server so browsers can at least attempt a
		// connection on the same network.
		return []ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
	}
	out := make([]ICEServer, 0, len(s.iceURLs))
	for _, u := range s.iceURLs {
		out = append(out, ICEServer{URLs: []string{u}})
	}
	return out
}

func (s *WebRTCState) WaitICE() <-chan struct{} {
	return s.iceReady
}

func (s *WebRTCState) refreshICE() error {
	// The previous implementation called a non-existent endpoint. Keep the
	// signaling scaffold working without depending on an external service.
	s.iceMu.Lock()
	if len(s.iceURLs) == 0 {
		s.iceURLs = []string{"stun:stun.l.google.com:19302"}
	}
	s.iceMu.Unlock()
	return nil
}

func (s *WebRTCState) periodicICE() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
			if err := s.refreshICE(); err != nil {
				log.Printf("screenshare: periodic ice refresh failed: %v", err)
			}
		}
	}
}

// Package-level helpers used by the HTTP handlers.
func WebRTCOfferText() string {
	if s := currentWebRTCState(); s != nil {
		return s.OfferText()
	}
	return ""
}

func WebRTCAnswerText(answer string) error {
	if s := currentWebRTCState(); s != nil {
		return s.SetAnswer(answer)
	}
	return errors.New("webrtc screenshare is not enabled")
}

func WebRTCIceServers() []ICEServer {
	if s := currentWebRTCState(); s != nil {
		return s.ICEServers()
	}
	return []ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
}