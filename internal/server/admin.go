package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/mysterion/avrp/internal/screenshare"
	"github.com/mysterion/avrp/internal/utils"
)

type presetValues struct {
	Width       int `json:"width"`
	Height      int `json:"height"`
	FPS         int `json:"fps"`
	BitrateMbps int `json:"bitrateMbps"`
}

type adminState struct {
	ServDir         string                  `json:"servDir"`
	Port            int                     `json:"port"`
	PlayerURL       string                  `json:"playerUrl"`
	AdminURL        string                  `json:"adminUrl"`
	Urls            []string                `json:"urls"`
	Screenshare     screenshare.Info        `json:"screenshare"`
	Options         screenshare.Options     `json:"options"`
	Presets         []string                `json:"presets"`
	PresetDefaults  map[string]presetValues `json:"presetDefaults"`
	Latencies       []string                `json:"latencies"`
	LatencyDefaults map[string]int          `json:"latencyDefaults"`
	Transports      []string                `json:"transports"`
	Sources         []string                `json:"sources"`
	AudioDevices    []string                `json:"audioDevices"`
	ThumbDisabled   bool                    `json:"thumbDisabled"`
}

func currentAdminState(ffmpeg string, audioDevices []string) adminState {
	info, opts := ScreenshareState()
	_, err := os.Stat(utils.ThumbDisabledFile)
	thumbDisabled := err == nil

	presetDefaults := make(map[string]presetValues)
	for _, name := range screenshare.PresetNames() {
		w, h, fps, bps, ok := screenshare.PresetValues(name)
		if ok {
			presetDefaults[name] = presetValues{Width: w, Height: h, FPS: fps, BitrateMbps: bps}
		}
	}
	latencyDefaults := make(map[string]int)
	for _, name := range screenshare.LatencyNames() {
		if secs, ok := screenshare.LatencySegmentSeconds(name); ok {
			latencyDefaults[name] = secs
		}
	}

	return adminState{
		ServDir:         ServDir(),
		Port:            Port(),
		PlayerURL:       ServiceURL(""),
		AdminURL:        ServiceURL("admin"),
		Urls:            ListeningURLs(),
		Screenshare:     info,
		Options:         opts,
		Presets:         screenshare.PresetNames(),
		PresetDefaults:  presetDefaults,
		Latencies:       screenshare.LatencyNames(),
		LatencyDefaults: latencyDefaults,
		Transports:      []string{"hls", "webrtc"},
		Sources:         []string{"desktop", "window"},
		AudioDevices:    audioDevices,
		ThumbDisabled:   thumbDisabled,
	}
}

func listAudioDevices(ffmpeg string) []string {
	if ffmpeg == "" {
		return nil
	}
	return screenshare.ListDshowAudioDevices(ffmpeg)
}

func registerAdmin(mux *http.ServeMux) {
	mux.HandleFunc("/admin", adminPageHandler)
	mux.HandleFunc("/admin/state", adminStateHandler)
	mux.HandleFunc("/admin/settings", adminSettingsHandler)
	mux.HandleFunc("/admin/screenshare", adminScreenshareHandler)
	mux.HandleFunc("/admin/action", adminActionHandler)
}

func adminPageHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(adminHTML))
}

func adminStateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ffmpeg, _ := screenshare.FindFFmpeg()
	state := currentAdminState(ffmpeg, listAudioDevices(ffmpeg))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(state)
}

type serverSettingsRequest struct {
	ServDir string `json:"servDir"`
	Port    int    `json:"port"`
}

func adminSettingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req serverSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if req.Port < 0 || req.Port > 65535 {
		http.Error(w, "invalid port (valid: 1-65535)", http.StatusBadRequest)
		return
	}
	portChanged := req.Port != 0 && req.Port != Port()

	if req.ServDir != "" && req.ServDir != ServDir() {
		abs, err := filepath.Abs(req.ServDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			http.Error(w, "servDir must be an existing directory", http.StatusBadRequest)
			return
		}
		Init(abs)
	}

	if portChanged {
		SetPort(req.Port)
	}

	ffmpeg, _ := screenshare.FindFFmpeg()
	state := currentAdminState(ffmpeg, listAudioDevices(ffmpeg))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)

	if portChanged {
		// Restart after flushing this response so the client gets a clean reply.
		go func() {
			if err := RequestRestart(req.Port); err != nil {
				log.Printf("admin: restart on port %d failed: %v", req.Port, err)
			}
		}()
	}
}

func adminScreenshareHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var opts screenshare.Options
	if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if err := ApplyScreenshare(opts); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type adminActionRequest struct {
	Action string `json:"action"`
}

func adminActionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req adminActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "stop-screenshare":
		StopScreenshare()
	case "shutdown":
		RequestShutdown()
	case "reload-qr":
		// Client just re-fetches state/QR.
	default:
		http.Error(w, fmt.Sprintf("unknown action %q", req.Action), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const adminHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>avrp settings</title>
<style>
:root { color-scheme: dark; --bg:#101418; --panel:#182028; --line:#2b3744; --txt:#e8eef5; --muted:#9aabbd; --accent:#4f9cf9; --danger:#e26d6d; }
* { box-sizing:border-box }
body { margin:0; font:15px/1.45 system-ui, -apple-system, Segoe UI, sans-serif; background:var(--bg); color:var(--txt); padding:20px }
main { max-width:760px; margin:0 auto }
h1 { margin:0 0 4px; font-size:24px }
h2 { margin:0 0 14px; font-size:17px; border-bottom:1px solid var(--line); padding-bottom:8px }
.sub { color:var(--muted); margin:0 0 20px }
.card { background:var(--panel); border:1px solid var(--line); border-radius:12px; padding:18px 20px; margin:0 0 18px }
.row { display:flex; gap:12px; align-items:flex-start; flex-wrap:wrap }
.field { flex:1 1 200px; display:flex; flex-direction:column; gap:5px; margin-bottom:12px }
label { color:var(--muted); font-size:13px }
input, select, button { font:inherit; color:var(--txt); background:#202b36; border:1px solid var(--line); border-radius:8px; padding:9px 11px }
input:focus, select:focus { outline:2px solid var(--accent); outline-offset:0 }
button { cursor:pointer; background:var(--accent); border-color:var(--accent); color:#08111c; font-weight:600 }
button.secondary { background:#25323f; border-color:var(--line); color:var(--txt) }
button.danger { background:var(--danger); border-color:var(--danger); color:#1c0707 }
button:disabled { opacity:.5; cursor:default }
.actions { display:flex; gap:10px; flex-wrap:wrap; margin-top:6px }
.qr-grid { display:grid; grid-template-columns:repeat(auto-fill, minmax(180px, 1fr)); gap:14px }
.qr-card { background:#202b36; border:1px solid var(--line); border-radius:10px; padding:12px; text-align:center }
.qr-card img { width:144px; height:144px; background:#fff; border-radius:6px; border:6px solid #fff; display:block; margin:0 auto 10px }
.qr-card strong { display:block; font-size:13px; margin-bottom:3px }
.qr-card a { color:var(--accent); font-size:12px; word-break:break-all }
.msg { margin-top:12px; min-height:20px; font-size:13px }
.msg.ok { color:#6fd39b }
.msg.err { color:var(--danger) }
.badge { display:inline-block; padding:3px 8px; border-radius:999px; font-size:12px; background:#263746; color:#8fd3ff }
.badge.off { background:#2b2f34; color:var(--muted) }
</style>
</head>
<body>
<main>
<h1>avrp settings</h1>
<p class="sub">Toggle server options and live screensharing without restarting.</p>

<div class="card">
  <h2>Service &amp; QR codes</h2>
  <div id="qrGrid" class="qr-grid"></div>
</div>

<div class="card">
  <h2>Server options</h2>
  <div class="field"><label for="servDir">Served directory</label><input id="servDir" type="text" placeholder="C:\Videos"></div>
  <div class="field"><label for="port">HTTPS port</label><input id="port" type="number" min="1" max="65535"></div>
  <div class="actions">
    <button id="saveServer">Save server options</button>
    <button id="shutdown" class="danger">Shut down avrp</button>
  </div>
</div>

<div class="card">
  <h2>Screenshare <span id="ssBadge" class="badge off">off</span></h2>
  <div class="row">
    <div class="field"><label for="enabled">Enabled</label><select id="enabled"><option value="false">Off</option><option value="true">On</option></select></div>
    <div class="field"><label for="transport">Transport</label><select id="transport"><option value="hls">HLS (resilient)</option><option value="webrtc">WebRTC (low latency)</option></select></div>
    <div class="field"><label for="preset">Preset (custom = edit parameters)</label><select id="preset"></select></div>
  </div>
  <div class="row">
    <div class="field"><label for="source">Source</label><select id="source"><option value="desktop">Desktop</option><option value="window">Window</option></select></div>
    <div class="field"><label for="window">Window title</label><input id="window" type="text" placeholder="Title substring"></div>
    <div class="field"><label for="audioDevice">Audio device</label><select id="audioDevice"></select></div>
  </div>
  <div class="row">
    <div class="field"><label for="width">Width</label><input id="width" type="number" min="320" max="3840"></div>
    <div class="field"><label for="height">Height</label><input id="height" type="number" min="240" max="2160"></div>
    <div class="field"><label for="fps">FPS</label><input id="fps" type="number" min="1" max="60"></div>
    <div class="field"><label for="bitrate">Bitrate (Mbps)</label><input id="bitrate" type="number" min="1" max="50"></div>
    <div class="field"><label for="latency">HLS latency</label><select id="latency"></select></div>
    <div class="field"><label for="segmentSeconds">Segment seconds</label><input id="segmentSeconds" type="number" min="1" max="5"></div>
  </div>
  <div class="actions">
    <button id="applyScreenshare">Apply screenshare</button>
    <button id="stopScreenshare" class="secondary">Stop capture</button>
  </div>
  <div id="msg" class="msg"></div>
</div>
</main>
<script>
const $ = id => document.getElementById(id);
const setMsg = (text, ok) => { const m = $('msg'); m.textContent = text; m.className = 'msg ' + (ok ? 'ok' : 'err'); };
const num = (el, fallback) => { const v = parseInt(el.value, 10); return Number.isFinite(v) ? v : fallback; };
let state = null;
const paramFields = ['width', 'height', 'fps', 'bitrate'];

function fillSelect(el, values, selected) {
  el.innerHTML = '';
  for (const v of values) {
    const o = document.createElement('option');
    o.value = v; o.textContent = v;
    if (v === selected) o.selected = true;
    el.appendChild(o);
  }
}

function ipSortKey(urlStr) {
  const host = new URL(urlStr).hostname;
  if (host === '127.0.0.1') return [999, 999, 999, 999];
  return host.split('.').map(n => parseInt(n, 10) || 0);
}

function compareUrls(a, b) {
  const ka = ipSortKey(a), kb = ipSortKey(b);
  for (let i = 0; i < 4; i++) {
    if (ka[i] !== kb[i]) return ka[i] - kb[i];
  }
  return a.localeCompare(b);
}

function renderQRs(s) {
  const grid = $('qrGrid');
  grid.innerHTML = '';
  const bases = (s.urls && s.urls.length) ? s.urls.slice() : [s.playerUrl.replace(/\/$/, '')];
  bases.sort(compareUrls);
  const stamp = Date.now();
  for (const [label, path] of [['Player', '/'], ['Admin', '/admin']]) {
    for (const base of bases) {
      const full = base.replace(/\/$/, '') + path;
      const card = document.createElement('div');
      card.className = 'qr-card';
      const img = document.createElement('img');
      img.alt = label + ' QR: ' + full;
      img.src = '/qr.png?url=' + encodeURIComponent(full) + '&t=' + stamp;
      const title = document.createElement('strong');
      title.textContent = label + ' · ' + new URL(full).hostname;
      const link = document.createElement('a');
      link.href = full; link.target = '_blank'; link.rel = 'noopener'; link.textContent = full;
      card.append(img, title, link);
      grid.appendChild(card);
    }
  }
}

function render(s) {
  const portChanged = state && state.port !== s.port;
  state = s;
  $('servDir').value = s.servDir || '';
  $('port').value = s.port || '';
  renderQRs(s);
  const o = s.options;
  const active = s.screenshare;
  const defaults = s.presetDefaults || {};
  const latDefaults = s.latencyDefaults || {};
  const latency = o.latency || active.latencyMode || 'low';
  const applied = o.preset || active.preset || s.presets[0];
  const hasOverride = !!(o.width || o.height || o.fps || o.bitrateMbps);
  const preset = (applied === 'custom' || hasOverride) ? 'custom' : applied;
  const def = defaults[preset] || defaults.medium || { width:1280, height:720, fps:30, bitrateMbps:5 };
  fillSelect($('preset'), s.presets, preset);
  fillSelect($('transport'), s.transports, o.transport || active.transport || 'hls');
  fillSelect($('latency'), s.latencies, latency);
  const devs = ['', ...(s.audioDevices || [])];
  const curDev = o.audioDevice || active.audioDevice || '';
  fillSelect($('audioDevice'), devs, devs.includes(curDev) ? curDev : '');
  $('enabled').value = active.enabled ? 'true' : 'false';
  $('source').value = o.source || active.source || 'desktop';
  $('window').value = o.window || '';
  $('width').value = o.width || active.width || def.width;
  $('height').value = o.height || active.height || def.height;
  $('fps').value = o.fps || active.fps || def.fps;
  $('bitrate').value = o.bitrateMbps || (active.bitrateKbps / 1000) || def.bitrateMbps;
  $('segmentSeconds').value = o.segmentSeconds || active.segmentSeconds || latDefaults[latency] || 2;
  const b = $('ssBadge');
  b.textContent = active.enabled ? ('on · ' + active.transport) : 'off';
  b.className = 'badge' + (active.enabled ? '' : ' off');
  if (portChanged) {
    const next = location.protocol + '//' + location.hostname + ':' + s.port + '/admin';
    setMsg('Server restarted on port ' + s.port + ' — redirecting to ' + next, true);
    setTimeout(() => { location.href = next; }, 1000);
  }
}

async function load() {
  const r = await fetch('/admin/state', { cache: 'no-store' });
  if (!r.ok) throw new Error('state ' + r.status);
  render(await r.json());
}

async function post(url, body) {
  const r = await fetch(url, { method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(body || {}) });
  if (!r.ok) throw new Error((await r.text()) || ('HTTP ' + r.status));
  return r;
}

$('saveServer').onclick = async () => {
  try {
    await post('/admin/settings', { servDir: $('servDir').value.trim(), port: num($('port'), 0) });
    setMsg('Server options saved', true);
    await load();
  } catch (e) { setMsg(e.message, false); }
};

$('preset').onchange = () => {
  const d = state && state.presetDefaults && state.presetDefaults[$('preset').value];
  if (d && $('preset').value !== 'custom') {
    $('width').value = d.width;
    $('height').value = d.height;
    $('fps').value = d.fps;
    $('bitrate').value = d.bitrateMbps;
  }
};

for (const id of paramFields) {
  $(id).addEventListener('input', () => {
    if ($('preset').value !== 'custom') $('preset').value = 'custom';
  });
}

$('latency').onchange = () => {
  const secs = state && state.latencyDefaults && state.latencyDefaults[$('latency').value];
  if (secs) $('segmentSeconds').value = secs;
};

$('applyScreenshare').onclick = async () => {
  const preset = $('preset').value;
  const custom = preset === 'custom';
  const latency = $('latency').value;
  const seg = num($('segmentSeconds'), 0);
  const latencySeg = (state && state.latencyDefaults && state.latencyDefaults[latency]) || 0;
  const opts = {
    enabled: $('enabled').value === 'true',
    transport: $('transport').value,
    preset,
    latency,
    segmentSeconds: seg === latencySeg ? 0 : seg,
    width: custom ? num($('width'), 0) : 0,
    height: custom ? num($('height'), 0) : 0,
    fps: custom ? num($('fps'), 0) : 0,
    bitrateMbps: custom ? num($('bitrate'), 0) : 0,
    source: $('source').value,
    window: $('window').value.trim(),
    audioDevice: $('audioDevice').value
  };
  try {
    await post('/admin/screenshare', opts);
    setMsg('Screenshare applied', true);
    await load();
  } catch (e) { setMsg(e.message, false); }
};

$('stopScreenshare').onclick = async () => {
  try {
    await post('/admin/action', { action: 'stop-screenshare' });
    setMsg('Screenshare stopped', true);
    await load();
  } catch (e) { setMsg(e.message, false); }
};

$('shutdown').onclick = async () => {
  if (!confirm('Shut down avrp?')) return;
  try { await post('/admin/action', { action: 'shutdown' }); setMsg('Shutting down...', true); }
  catch (e) { setMsg(e.message, false); }
};

load().then(() => setMsg('', true)).catch(e => setMsg(e.message, false));
</script>
</body>
</html>`
