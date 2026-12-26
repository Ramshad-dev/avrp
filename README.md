# avrp
single executable program for aframe-vr-player with update feature

# usage
```
Usage of avrp:
  -dev
        starts in dev mode, serves 'index.html' from current directory
  -dist string
        path to aframe-vr-player folder to serve (default: ~/.avrp/dist)
  -d string
        path to video files (default: current directory)
  -ffmpeg
        downloads ffmpeg
  -nt
        disable thumbnail generation for current session
  -p int
        port to serve on (default 5000)
  -reset
        removes all configs, thumbnails & 'aframe-vr-player' files
  -sha string
        Optional - download a specific commit of aframe-vr-player (default "latest")
  -tt
        toggles disable/enable thumbnail generation
  -ss
        captures the Windows desktop and exposes it as a video source
  -ss-p string
        screenshare preset: low, medium, high, ultra or custom (default medium)
  -ss-l string
        screenshare latency mode: low, balanced or stable (default "low")
  -ss-seg int
        screenshare HLS segment length in seconds (1-5, overrides latency mode)
  -ss-w int
        screenshare capture width (overrides preset)
  -ss-h int
        screenshare capture height (overrides preset)
  -ss-fps int
        screenshare capture fps (overrides preset)
  -ss-br int
        screenshare video bitrate in Mbps (overrides preset)
  -ss-src string
        screenshare source: desktop or window (default "desktop")
  -ss-win string
        window title to capture when -ss-src=window
  -ss-audio string
        DirectShow audio loopback device for screenshare
  -ss-t string
        screenshare transport: hls or webrtc (default "hls")
  -u
        checks & downloads the latest version(commit) of 'aframe-vr-player'
```

### Examples
```sh
# -flag
# --flag
# -flag=x

# deletes all configs of avrp and aframe-vr-player / factory reset
avrp -reset

# serve video directory 
avrp -d "C:\\Users\\User\\Video\\"
# linux path
avrp -d "/home/user/Videos/"

# downloads the latest version(commit) of aframe-vr-player
avrp -u

# downloads https://github.com/Ramshad-dev/aframe-vr-player/tree/6757b3a6266be91c57e6236505249508b3e7d9af
# https://github.com/Ramshad-dev/aframe-vr-player/commits/main/
avrp -u -sha 6757b3a6266be91c57e6236505249508b3e7d9af

# point the updater at a different fork without rebuilding
AVRP_REPO_OWNER=mysterion AVRP_REPO_NAME=aframe-vr-player avrp -u

# share the desktop to the headset (720p30 by default)
avrp -d "C:\Users\User\Video\" -ss

# 1080p30 with a specific system-audio loopback device
avrp -d "C:\Users\User\Video\" -ss -ss-p high -ss-audio "virtual-audio-capturer"

# lower latency, more tolerant of weak Wi-Fi
avrp -d "C:\Users\User\Video\" -ss -ss-l stable
```

### Settings UI & QR codes

On startup `avrp` prints every listening URL and automatically opens `/admin` (`https://127.0.0.1:<port>/admin`) in the default browser. The admin panel shows a QR code for both the player (`/`) and the admin (`/admin`) at every listening address — LAN IPs and loopback — so a phone or headset can scan the one that matches its network:

- **Server options:** change the served directory and HTTPS port (port changes restart the listener in place), or shut down `avrp`.
- **Screenshare:** turn capture on/off, switch between `hls` and `webrtc`, pick preset/latency/source/window/audio device, override size/FPS/bitrate/segment length, apply or stop.

The HTTP endpoints behind the UI are `GET /admin/state`, `POST /admin/settings`, `POST /admin/screenshare`, `POST /admin/action`, and `GET /qr.png?url=<listening-url>` (or `?target=player|admin` for the primary LAN IP).

### Screensharing

`-ss` captures the Windows desktop with ffmpeg, encodes H.264/AAC, and serves an HLS playlist as a synthetic `screenshare.m3u8` entry in the player's file browser. Capture settings can be set at startup with `-ss-*` flags or toggled live from `/admin`. If no DirectShow loopback device is found, capture falls back to video-only.

Presets: `low` (960x540@15), `medium` (1280x720@30), `high` (1920x1080@30), `ultra` (1920x1080@60), and `custom` (starts from `medium` and lets you set width, height, FPS and bitrate yourself). In `/admin`, choosing a preset fills the editable fields with its defaults; selecting `custom` (or editing a parameter) uses your exact values. On the CLI, use `-ss-p custom -ss-w ... -ss-h ... -ss-fps ... -ss-br ...`, or pass individual `-ss-*` overrides with any preset. System audio requires a virtual audio device such as `virtual-audio-capturer` or VB-Audio Cable; use `-ss-audio` to pick one explicitly.

Latency is controlled by `-ss-l` (or the `/admin` UI):

| Mode | Segments | Playlist | Expected latency | Notes |
| --- | --- | --- | --- | --- |
| `low` (default) | 1s | 2 entries | ~1-1.5s | Aggressive live-edge playback |
| `balanced` | 2s | 3 entries | ~2s | Moderate |
| `stable` | 3s | 4 entries | ~3-4s | Most tolerant of weak Wi-Fi |

`-ss-seg 1-5` overrides the segment length from the chosen mode. The player reads the active mode and its hls.js tuning from `GET /screen/config`; ordinary `.m3u8` files in the library are unaffected.

The player must include HLS support (`libs/hls/hls.min.js` and the `hls.js` hook in `main/components/VideoState.js`). The installed `dist` is already patched, but running `-u` will replace it with the published player; publish those player changes to the fork to keep screensharing after updates.

### WebRTC transport mode

Screensharing can use a real WebRTC media path instead of HLS:

```sh
avrp -d "C:\Users\User\Video\" -ss -ss-t webrtc
```

`avrp` uses `pion/webrtc` to generate a real SDP offer with ICE candidates and forwards ffmpeg's RTP stream (H.264 video, plus Opus audio when a DirectShow loopback device is found) to the browser. In this mode the server exposes `GET /screen/webrtc/offer`, `POST /screen/webrtc/answer`, and `GET /screen/webrtc/ice_servers`. Each offer request can create a fresh peer connection so reconnecting after a reload works. When `-ss-t webrtc` is active, the root listing exposes a synthetic `screenshare.webrtc` entry instead of `screenshare.m3u8`.

In the player, open `screenshare.webrtc` from the file browser to start WebRTC playback (the same way HLS uses `screenshare.m3u8`). The player needs the matching `aframe-vr-player` changes (`main/main.js`, `main/web/webrtc.js`, `main/components/VideoState.js`, `main/components/dialog/Utils.js`) for this flow. Changing preset or custom resolution from `/admin` restarts only ffmpeg on the existing peer connection, so playback continues without re-signaling.

WebRTC gives lower latency than HLS (~100-300 ms on LAN) but is less tolerant of weak Wi-Fi. Use `-ss-t hls` for the more resilient HLS transport.

# installation
## go cli
```sh
# install ffmpeg and add it to path
go install github.com/mysterion/avrp@latest
```
## standalone binary
[https://github.com/mysterion/avrp/releases](https://github.com/mysterion/avrp/releases)
