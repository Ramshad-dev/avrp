package server

import (
	"errors"
	"io/fs"
	"os"
	"sync"
)

type serverSettings struct {
	mu      sync.RWMutex
	servDir string
	port    int
}

var settings = &serverSettings{port: 5000}

// InitDir sets the directory served by /file/, /list/ and /thumb/.
func InitDir(sd string) {
	settings.mu.Lock()
	settings.servDir = sd
	settings.mu.Unlock()
}

func ServDir() string {
	settings.mu.RLock()
	defer settings.mu.RUnlock()
	return settings.servDir
}

func Port() int {
	settings.mu.RLock()
	defer settings.mu.RUnlock()
	return settings.port
}

func SetPort(p int) {
	settings.mu.Lock()
	settings.port = p
	settings.mu.Unlock()
}

func IsPathValid(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
