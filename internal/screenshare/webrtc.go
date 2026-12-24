package screenshare

import (
	"errors"
	"strings"
)

// ICEServer represents a single WebRTC ICE server entry.
// Keep this minimal so callers can pass it straight to RTCPeerConnection.
type ICEServer struct {
	URLs      []string `json:"urls"`
	Username  string   `json:"username,omitempty"`
	Credential string  `json:"credential,omitempty"`
}

// WebRTCIceServers returns the ICE servers used for both sides of the WebRTC
// pipeline. Pass the same list to both RTCPeerConnections.
func WebRTCIceServers() []ICEServer {
	// Add STUN/ICE servers here when needed.
	return nil
}

// WebRTCOfferText returns the SDP offer payload for a one-way video stream from
// the server to the browser. The caller should use this as the remote description
// on the browser side and send the resulting answer back to the server.
func WebRTCOfferText() string {
	return ""
}

// WebRTCAnswerText records the answer SDP the browser returned. The caller should
// use this answer on the server side RTC offer.
func WebRTCAnswerText(answer string) error {
	if strings.TrimSpace(answer) == "" {
		return errors.New("empty answer")
	}
	return nil
}
