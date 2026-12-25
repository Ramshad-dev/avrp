package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/skip2/go-qrcode"
)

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

// ServiceURL returns the HTTPS URL for the player or the admin UI on the LAN IP.
func ServiceURL(target string) string {
	path := "/"
	if target == "admin" {
		path = "/admin"
	}
	return fmt.Sprintf("https://%s:%d%s", primaryIP(), Port(), path)
}

// qrPNGHandler serves a QR code PNG for the player or admin URL.
func qrPNGHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	target := r.URL.Query().Get("target")
	if target != "" && target != "player" && target != "admin" {
		http.Error(w, "invalid target", http.StatusBadRequest)
		return
	}
	url := ServiceURL(target)
	png, err := qrcode.Encode(url, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// terminalQR renders an ASCII QR code (works in every Windows console code page).
func terminalQR(url string) string {
	code, err := qrcode.New(url, qrcode.Low)
	if err != nil {
		return ""
	}
	bits := code.Bitmap()
	var b strings.Builder
	for _, row := range bits {
		for _, dark := range row {
			if dark {
				b.WriteString("##")
			} else {
				b.WriteString("  ")
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
