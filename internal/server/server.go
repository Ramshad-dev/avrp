package server

import (
	"context"
	"crypto/tls"
	"embed"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/mysterion/avrp/internal/utils"
)

//go:embed certs/*
var certs embed.FS

func getIps() []string {
	if utils.IsGoRun() {
		return []string{"127.0.0.1"}
	}
	ips := make([]string, 0)
	ifaces, err := net.Interfaces()
	if err != nil {
		panic(err)
	}
	for _, i := range ifaces {
		addrs, err := i.Addrs()
		if err != nil {
			panic(err)
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip.To4() != nil && (ip.IsPrivate() || ip.IsLoopback()) {
				ips = append(ips, ip.String())
			}
		}
	}
	return ips
}

func getTlsConfig() (*tls.Config, error) {
	config := &tls.Config{
		MinVersion:               tls.VersionTLS12,
		PreferServerCipherSuites: true,
		Certificates:             make([]tls.Certificate, 1),
	}

	certBlock, err := certs.ReadFile("certs/cert.pem")
	if err != nil {
		return nil, err
	}

	keyBlock, err := certs.ReadFile("certs/key.pem")
	if err != nil {
		return nil, err
	}

	config.Certificates[0], err = tls.X509KeyPair(certBlock, keyBlock)
	if err != nil {
		return nil, err
	}

	return config, nil
}

// port = 0, for a random port
//
// mux can be nil
//
// tlsConfig can be nil
//
// returns [<-done], [*http.Server], [bound port], [error]
func serve(port int, mux http.Handler, tlsConfig *tls.Config) (<-chan bool, *http.Server, int, error) {
	done := make(chan bool, 1)

	url := "0.0.0.0"
	if utils.IsGoRun() {
		url = "127.0.0.1"
	}

	listener, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", url, port))
	if err != nil {
		return nil, nil, 0, err
	}

	server := http.Server{
		Handler:   mux,
		TLSConfig: tlsConfig,
		Addr:      listener.Addr().String(),
	}

	go func() {
		defer close(done)
		err := server.ServeTLS(listener, "", "")
		if err != nil && err != http.ErrServerClosed {
			fmt.Println(err.Error())
			panic(err)
		}
	}()

	return done, &server, listener.Addr().(*net.TCPAddr).Port, nil
}

func shutdownServer(s *http.Server, done <-chan bool) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithDeadline(context.TODO(), time.Now().Add(time.Second*3))
	defer cancel()
	_ = s.Shutdown(ctx)
	select {
	case <-done:
	case <-ctx.Done():
		log.Println("shutdown request timed out..")
	}
}

var (
	restartPortCh = make(chan restartRequest)
	shutdownCh    = make(chan struct{}, 1)
)

type restartRequest struct {
	port int
	err  chan error
}

// RequestRestart switches the HTTPS listener to a new port without leaving the process.
func RequestRestart(newPort int) error {
	if newPort < 1 || newPort > 65535 {
		return fmt.Errorf("invalid port %d (valid: 1-65535)", newPort)
	}
	req := restartRequest{port: newPort, err: make(chan error, 1)}
	select {
	case restartPortCh <- req:
		return <-req.err
	default:
		return fmt.Errorf("server is not running")
	}
}

// RequestShutdown stops the HTTPS server and exits avrp.
func RequestShutdown() {
	select {
	case shutdownCh <- struct{}{}:
	default:
	}
}

func buildMux() *http.ServeMux {
	mux := http.NewServeMux()

	const filePath = "/file/"
	fileHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.StripPrefix(filePath, http.FileServer(http.Dir(ServDir()))).ServeHTTP(w, r)
	})
	mux.Handle(filePath, fileHandler)

	const distPath = "/"
	var distHandler = http.FileServer(http.Dir(utils.DistDir))
	mux.Handle(distPath, distHandler)

	mux.HandleFunc(listPath, listHandler)
	mux.HandleFunc(thumbPath, thumbHandler)
	mountScreenshare(mux)
	mux.HandleFunc("/screen/webrtc/offer", WebRTCOfferHandler)
	mux.HandleFunc("/screen/webrtc/answer", WebRTCAnswerHandler)
	mux.HandleFunc("/screen/webrtc/ice_servers", WebRTCIceServersHandler)
	mux.HandleFunc("/qr.png", qrPNGHandler)
	registerAdmin(mux)

	return mux
}

func printURLs(port int) {
	fmt.Println("Server listening on: ")
	for _, ip := range getIps() {
		fmt.Printf("https://%v:%v\n", ip, port)
	}
	fmt.Printf("Admin UI: %s\n", ServiceURL("admin"))
	if qr := terminalQR(ServiceURL("")); qr != "" {
		fmt.Printf("\nScan with your phone/headset to open the player:\n%s\n", ServiceURL(""))
		fmt.Print(qr)
	}
}

func Start(port int) {
	tlsConfig, err := getTlsConfig()
	if err != nil {
		panic(err)
	}
	SetPort(port)
	mux := buildMux()

	sigint := make(chan os.Signal, 1)
	signal.Notify(sigint, os.Interrupt)

	for {
		done, s, boundPort, err := serve(port, mux, tlsConfig)
		if err != nil {
			log.Fatalf("could not start server on port %d: %v", port, err)
		}
		port = boundPort
		SetPort(port)
		printURLs(port)

		select {
		case <-sigint:
			log.Println("Shutting down..")
			shutdownServer(s, done)
			log.Println("bye")
			return
		case <-shutdownCh:
			log.Println("Shutting down..")
			shutdownServer(s, done)
			log.Println("bye")
			return
		case req := <-restartPortCh:
			shutdownServer(s, done)
			port = req.port
			SetPort(port)
			req.err <- nil
		}
	}
}
