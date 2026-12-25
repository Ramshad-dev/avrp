package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mysterion/avrp/internal/screenshare"
)

// WebRTCOfferHandler serves a JSON offer that the caller can pass to RTCPeerConnection
// to establish a one-way WebRTC video pipeline from the server to the browser.
func WebRTCOfferHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !screenInfo.Enabled || screenInfo.Transport != "webrtc" {
		http.Error(w, "webrtc screenshare is not enabled", http.StatusServiceUnavailable)
		return
	}

	sdp := screenshare.WebRTCOfferText()
	if strings.TrimSpace(sdp) == "" {
		http.Error(w, "webrtc offer not ready", http.StatusServiceUnavailable)
		return
	}

	offer := struct {
		SdpType string `json:"type"`
		Sdp     string `json:"sdp"`
	}{
		SdpType: "offer",
		Sdp:     sdp,
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(offer); err != nil {
		http.Error(w, "encoding offer", http.StatusInternalServerError)
	}
}

// WebRTCAnswerHandler accepts a JSON answer from the browser and returns a JSON
// payload that confirms the answer was received.
func WebRTCAnswerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !screenInfo.Enabled || screenInfo.Transport != "webrtc" {
		http.Error(w, "webrtc screenshare is not enabled", http.StatusServiceUnavailable)
		return
	}

	var answer struct {
		Type string `json:"type"`
		SDP  string `json:"sdp"`
	}
	if err := json.NewDecoder(r.Body).Decode(&answer); err != nil {
		http.Error(w, "decoding answer", http.StatusBadRequest)
		return
	}
	if answer.Type == "" || answer.SDP == "" {
		http.Error(w, "invalid answer", http.StatusBadRequest)
		return
	}

	if err := screenshare.WebRTCAnswerText(answer.SDP); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNoContent)
}

// WebRTCIceServersHandler returns the ICE servers that the caller must pass to the
// RTCPeerConnection. By default this is an empty list; pass the same ICE servers
// to both peers in your client code.
func WebRTCIceServersHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(struct {
		ICEServers []screenshare.ICEServer `json:"iceServers"`
	}{
		ICEServers: screenshare.WebRTCIceServers(),
	})
}
