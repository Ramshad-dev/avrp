package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"

	"github.com/mysterion/avrp/internal/thumbnails"
	"github.com/mysterion/avrp/internal/utils"
)

type File struct {
	Name     string `json:"name"`
	Duration int    `json:"duration"`
}

type ListData struct {
	Files   []File   `json:"files"`
	Folders []string `json:"folders"`
}

const listPath = "/list/"

func listHandler(w http.ResponseWriter, r *http.Request) {
	listDir, err := url.PathUnescape(filepath.Join(ServDir(), filepath.FromSlash(r.URL.Path[len(listPath):])))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	files, folders, err := listFilesAndFolders(listDir)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	listData := ListData{
		Files:   files,
		Folders: folders,
	}

	info, _ := currentScreenshare()
	if info.Enabled && r.URL.Path[len(listPath):] == "" {
		name := "screenshare.m3u8"
		if info.Transport == "webrtc" {
			name = "screenshare.webrtc"
		}
		listData.Files = append([]File{{Name: name, Duration: 0}}, listData.Files...)
	}
	jsonData, err := json.Marshal(listData)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(jsonData)
}

func listFilesAndFolders(dirPath string) ([]File, []string, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, nil, err
	}
	files := make([]File, 0)
	folders := make([]string, 0)
	for _, entry := range entries {
		if entry.IsDir() {
			folders = append(folders, entry.Name())
		} else {
			if !utils.CanServe(entry.Name()) {
				continue
			}
			secs := 0.0
			if utils.IsVideo(path.Join(dirPath, entry.Name())) {
				secs, _ = thumbnails.GetDuration(path.Join(dirPath, entry.Name()))
			}

			files = append(files, File{Name: entry.Name(), Duration: int(secs)})
		}
	}
	return files, folders, nil
}

const thumbPath = "/thumb/"

func thumbHandler(w http.ResponseWriter, r *http.Request) {

	if !thumbnails.Available {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, "Thumbnails not available for now. Check logs for more info.")
		return
	}

	id := r.URL.Query().Get("id")
	file, err := url.PathUnescape(filepath.Join(ServDir(), filepath.FromSlash(r.URL.Path[len(thumbPath):])))

	if id == "" || err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	_, err = os.Stat(file)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintln(w, "Not Found")
		return
	}

	if !thumbnails.Generated(file) {
		thumbnails.Generate(file)
	}

	p, err := thumbnails.Get(id, file)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintln(w, err.Error())
		return
	}

	http.ServeFile(w, r, p)
}
