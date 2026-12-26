package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"
)

// ListeningURLs returns the deduplicated base HTTPS URLs the server listens on,
// in the same order as the startup "Server listening on:" output.
func ListeningURLs() []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	for _, ip := range getIps() {
		base := fmt.Sprintf("https://%s:%d", ip, Port())
		if !seen[base] {
			seen[base] = true
			out = append(out, base)
		}
	}
	return out
}

// localAdminURL is the admin URL on loopback, always reachable from the host PC.
func localAdminURL() string {
	return fmt.Sprintf("https://127.0.0.1:%d/admin", Port())
}

// primaryIP returns the LAN address best suited for phone/headset QR scanning.
func primaryIP() string {
	ips := getIps()
	for _, ip := range ips {
		if ip != "127.0.0.1" && !strings.HasPrefix(ip, "169.254.") {
			return ip
		}
	}
	if len(ips) > 0 {
		return ips[0]
	}
	return "127.0.0.1"
}

// ServiceURL returns the HTTPS URL for the player or admin UI on the LAN IP.
func ServiceURL(target string) string {
	path := "/"
	if target == "admin" {
		path = "/admin"
	}
	return fmt.Sprintf("https://%s:%d%s", primaryIP(), Port(), path)
}

func validQRURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Path != "/" && u.Path != "/admin" {
		return false
	}
	base := fmt.Sprintf("https://%s", u.Host)
	for _, listening := range ListeningURLs() {
		if base == listening {
			return true
		}
	}
	return false
}

// qrPNGHandler serves a QR code PNG for any of this server's listening URLs.
// Use ?url=<full https URL>; ?target=player|admin is kept for the primary LAN IP.
func qrPNGHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	targetURL := r.URL.Query().Get("url")
	if targetURL == "" {
		target := r.URL.Query().Get("target")
		if target != "" && target != "player" && target != "admin" {
			http.Error(w, "invalid target", http.StatusBadRequest)
			return
		}
		targetURL = ServiceURL(target)
	}
	if !validQRURL(targetURL) {
		http.Error(w, "URL is not one of the listening addresses", http.StatusBadRequest)
		return
	}

	png, err := qrcode.Encode(targetURL, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}
