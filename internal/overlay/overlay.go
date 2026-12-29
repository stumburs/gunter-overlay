package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type SavedImage struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Size     float64 `json:"size"`
	Rotation float64 `json:"rotation"`
	User     string  `json:"user,omitempty"`
}

type CustomUser struct {
	Username  string `json:"username"`
	ImageFile string `json:"image_file"`
	Enabled   bool   `json:"enabled"`
}

type OverlayServer struct {
	cfg                   *Config
	savedImages           []SavedImage
	savedImagesMu         sync.Mutex
	previewImages         []SavedImage
	previewImagesMu       sync.Mutex
	customUsers           []CustomUser
	customUsersMu         sync.RWMutex
	startMu               sync.Mutex
	started               bool
	runningPort           int
	httpServer            *http.Server
	sseMu                 sync.Mutex
	sseClients            map[chan []byte]bool
	savedImagesFile       string
	customUsersFile       string
	onLog                 func(string)
	onClear               func()
	onCountChanged        func(int)
	onPreviewCountChanged func(int)
}

func NewOverlayServer(cfg *Config) *OverlayServer {
	o := &OverlayServer{
		cfg:             cfg,
		sseClients:      make(map[chan []byte]bool),
		savedImagesFile: "data/saved_images.json",
		customUsersFile: "data/custom_users.json",
	}
	o.loadCustomUsers()
	return o
}

func (o *OverlayServer) SetOnLog(fn func(string)) {
	o.onLog = fn
}

func (o *OverlayServer) SetOnClear(fn func()) {
	o.onClear = fn
}

func (o *OverlayServer) SetOnCountChanged(fn func(int)) {
	o.onCountChanged = fn
}

func (o *OverlayServer) SetOnPreviewCountChanged(fn func(int)) {
	o.onPreviewCountChanged = fn
}

func (o *OverlayServer) log(msg string) {
	if o.onLog != nil {
		o.onLog(msg)
	} else {
		log.Println(msg)
	}
}

func (o *OverlayServer) loadCustomUsers() {
	data, err := os.ReadFile(o.customUsersFile)
	if err != nil {
		return
	}
	var users []CustomUser
	if err := json.Unmarshal(data, &users); err != nil {
		o.log(fmt.Sprintf("Failed to parse custom users: %v", err))
		return
	}
	o.customUsersMu.Lock()
	o.customUsers = users
	o.customUsersMu.Unlock()
}

func (o *OverlayServer) saveCustomUsers(users []CustomUser) error {
	if err := os.MkdirAll("data", 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(o.customUsersFile, data, 0644)
}

func (o *OverlayServer) CustomUsers() []CustomUser {
	o.customUsersMu.RLock()
	defer o.customUsersMu.RUnlock()
	users := make([]CustomUser, len(o.customUsers))
	copy(users, o.customUsers)
	return users
}

func (o *OverlayServer) updateCustomUsers(mutate func([]CustomUser) ([]CustomUser, error)) error {
	o.customUsersMu.Lock()
	updated, err := mutate(append([]CustomUser(nil), o.customUsers...))
	if err != nil {
		o.customUsersMu.Unlock()
		return err
	}
	if err := o.saveCustomUsers(updated); err != nil {
		o.customUsersMu.Unlock()
		return err
	}
	o.customUsers = updated
	o.customUsersMu.Unlock()

	o.redrawSavedImages()
	return nil
}

func (o *OverlayServer) AddCustomUser(user CustomUser) error {
	user.Username = strings.TrimSpace(user.Username)
	user.ImageFile = strings.TrimSpace(user.ImageFile)
	if user.Username == "" {
		return fmt.Errorf("username is required")
	}
	if user.ImageFile == "" {
		return fmt.Errorf("image file is required")
	}
	return o.updateCustomUsers(func(users []CustomUser) ([]CustomUser, error) {
		for _, existing := range users {
			if strings.EqualFold(existing.Username, user.Username) {
				return nil, fmt.Errorf("a custom image for %q already exists", existing.Username)
			}
		}
		return append(users, user), nil
	})
}

func (o *OverlayServer) SetCustomUserEnabled(username string, enabled bool) error {
	return o.updateCustomUsers(func(users []CustomUser) ([]CustomUser, error) {
		for i := range users {
			if strings.EqualFold(users[i].Username, username) {
				users[i].Enabled = enabled
				return users, nil
			}
		}
		return nil, fmt.Errorf("custom user %q not found", username)
	})
}

func (o *OverlayServer) RemoveCustomUser(username string) error {
	return o.updateCustomUsers(func(users []CustomUser) ([]CustomUser, error) {
		filtered := make([]CustomUser, 0, len(users))
		found := false
		for _, user := range users {
			if strings.EqualFold(user.Username, username) {
				found = true
				continue
			}
			filtered = append(filtered, user)
		}
		if !found {
			return nil, fmt.Errorf("custom user %q not found", username)
		}
		return filtered, nil
	})
}

// imageFileForUser returns the enabled custom image for a user, or the default
// image when there is no enabled override or its file is unavailable.
func (o *OverlayServer) imageFileForUser(username string) string {
	if username != "" {
		o.customUsersMu.RLock()
		defer o.customUsersMu.RUnlock()
		for _, user := range o.customUsers {
			if !user.Enabled || !strings.EqualFold(user.Username, username) || user.ImageFile == "" {
				continue
			}
			if info, err := os.Stat(user.ImageFile); err == nil && !info.IsDir() {
				return user.ImageFile
			}
		}
	}
	return o.cfg.ImageFile
}

func (o *OverlayServer) redrawSavedImages() {
	o.savedImagesMu.Lock()
	images := make([]SavedImage, len(o.savedImages))
	copy(images, o.savedImages)
	o.savedImagesMu.Unlock()

	o.broadcastSSE(map[string]interface{}{
		"type":   "saved-redraw",
		"images": images,
		"rev":    time.Now().UnixNano(),
	})
}

func (o *OverlayServer) loadSavedImages() {
	os.MkdirAll("data", 0644)
	data, err := os.ReadFile(o.savedImagesFile)
	if err != nil {
		os.WriteFile(o.savedImagesFile, []byte("[]"), 0644)
		return
	}
	o.savedImagesMu.Lock()
	defer o.savedImagesMu.Unlock()
	json.Unmarshal(data, &o.savedImages)
}

func (o *OverlayServer) appendSavedImage(img SavedImage) {
	o.savedImagesMu.Lock()
	o.savedImages = append(o.savedImages, img)
	data, _ := json.MarshalIndent(o.savedImages, "", "  ")
	o.savedImagesMu.Unlock()
	os.WriteFile(o.savedImagesFile, data, 0644)

	fileData, err := os.ReadFile(o.savedImagesFile)
	if err == nil {
		var images []SavedImage
		if json.Unmarshal(fileData, &images) == nil {
			if o.onCountChanged != nil {
				o.onCountChanged(len(images))
			}
			return
		}
	}
	if o.onCountChanged != nil {
		o.onCountChanged(o.SavedImageCount())
	}
}

func (o *OverlayServer) ClearSavedImages() {
	o.savedImagesMu.Lock()
	o.savedImages = nil
	o.savedImagesMu.Unlock()
	os.WriteFile(o.savedImagesFile, []byte("[]"), 0644)
	if o.onCountChanged != nil {
		o.onCountChanged(0)
	}
}

func (o *OverlayServer) SavedImageCount() int {
	o.savedImagesMu.Lock()
	defer o.savedImagesMu.Unlock()
	return len(o.savedImages)
}

func (o *OverlayServer) computeImageData() SavedImage {
	vw := float64(o.cfg.OverlayWidth)
	vh := float64(o.cfg.OverlayHeight)
	if vw == 0 {
		vw = 1920
	}
	if vh == 0 {
		vh = 1080
	}

	varSizeMin := o.cfg.SizeVariationMin
	varSizeMax := o.cfg.SizeVariationMax
	if varSizeMin == 0 && varSizeMax == 0 {
		varSizeMin = 0.7
		varSizeMax = 1.3
	} else if varSizeMin == 0 {
		varSizeMin = 0.25
	} else if varSizeMax == 0 {
		varSizeMax = 3.0
	}

	edge := rand.Intn(4)
	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}
	baseSize := math.Min(vw, vh) * 0.10 * scale
	sizeVariation := varSizeMin + rand.Float64()*(varSizeMax-varSizeMin)
	size := baseSize * sizeVariation

	var x, y, rotation float64

	switch edge {
	case 0: // Top edge — top of image faces down (center)
		x = rand.Float64() * (vw - size)
		y = 0
		rotation = 180
	case 1: // Right edge — top of image faces left (center)
		x = vw - size
		y = rand.Float64() * (vh - size)
		rotation = -90
	case 2: // Bottom edge — top of image faces up (center)
		x = rand.Float64() * (vw - size)
		y = vh - size
		rotation = 0
	case 3: // Left edge — top of image faces right (center)
		x = 0
		y = rand.Float64() * (vh - size)
		rotation = 90
	}

	return SavedImage{X: x, Y: y, Size: size, Rotation: rotation}
}

func (o *OverlayServer) BroadcastRedeem(userName string) {
	img := o.computeImageData()
	img.User = userName
	o.appendSavedImage(img)
	o.broadcastSSE(map[string]interface{}{
		"type":  "redeem",
		"user":  userName,
		"image": img,
		"rev":   time.Now().UnixNano(),
	})
}

// AddManualImage spawns a new image using the same random placement, size,
// and rotation logic as a Twitch redeem.
func (o *OverlayServer) AddManualImage() {
	o.BroadcastRedeem("")
}

// RemoveLatestSavedImage removes the most recently added image, whether it was
// spawned manually or by a channel point redeem.
func (o *OverlayServer) RemoveLatestSavedImage() bool {
	o.savedImagesMu.Lock()
	if len(o.savedImages) == 0 {
		o.savedImagesMu.Unlock()
		return false
	}
	o.savedImages = o.savedImages[:len(o.savedImages)-1]
	data, _ := json.MarshalIndent(o.savedImages, "", "  ")
	count := len(o.savedImages)
	o.savedImagesMu.Unlock()

	_ = os.WriteFile(o.savedImagesFile, data, 0644)
	if o.onCountChanged != nil {
		o.onCountChanged(count)
	}
	o.redrawSavedImages()
	return true
}

func (o *OverlayServer) computePreviewImageData(scale float64) SavedImage {
	vw := float64(o.cfg.OverlayWidth)
	vh := float64(o.cfg.OverlayHeight)
	if vw == 0 {
		vw = 1920
	}
	if vh == 0 {
		vh = 1080
	}

	varSizeMin := o.cfg.SizeVariationMin
	varSizeMax := o.cfg.SizeVariationMax
	if varSizeMin == 0 && varSizeMax == 0 {
		varSizeMin = 0.7
		varSizeMax = 1.3
	} else if varSizeMin == 0 {
		varSizeMin = 0.25
	} else if varSizeMax == 0 {
		varSizeMax = 3.0
	}

	edge := rand.Intn(4)
	baseSize := math.Min(vw, vh) * 0.10 * scale
	sizeVariation := varSizeMin + rand.Float64()*(varSizeMax-varSizeMin)
	size := baseSize * sizeVariation

	var x, y, rotation float64

	switch edge {
	case 0: // Top edge — top of image faces down (center)
		x = rand.Float64() * (vw - size)
		y = 0
		rotation = 180
	case 1: // Right edge — top of image faces left (center)
		x = vw - size
		y = rand.Float64() * (vh - size)
		rotation = -90
	case 2: // Bottom edge — top of image faces up (center)
		x = rand.Float64() * (vw - size)
		y = vh - size
		rotation = 0
	case 3: // Left edge — top of image faces right (center)
		x = 0
		y = rand.Float64() * (vh - size)
		rotation = 90
	}

	return SavedImage{X: x, Y: y, Size: size, Rotation: rotation}
}

func (o *OverlayServer) SetPreviewCount(targetCount int, scale float64) {
	o.previewImagesMu.Lock()
	current := len(o.previewImages)

	if targetCount > current {
		for i := current; i < targetCount; i++ {
			img := o.computePreviewImageData(scale)
			o.previewImages = append(o.previewImages, img)
			o.previewImagesMu.Unlock()
			o.broadcastSSE(map[string]interface{}{
				"type":  "preview-add",
				"image": img,
			})
			o.previewImagesMu.Lock()
		}
	} else if targetCount < current {
		o.previewImages = o.previewImages[:targetCount]
		o.broadcastSSE(map[string]interface{}{
			"type": "preview-clear",
		})
		if targetCount > 0 {
			o.broadcastSSE(map[string]interface{}{
				"type":   "preview-load",
				"images": o.previewImages,
			})
		}
	}

	count := len(o.previewImages)
	o.previewImagesMu.Unlock()

	if o.onPreviewCountChanged != nil {
		o.onPreviewCountChanged(count)
	}
}

func (o *OverlayServer) RecalculatePreviewSizes() {
	o.previewImagesMu.Lock()
	if len(o.previewImages) == 0 {
		o.previewImagesMu.Unlock()
		return
	}

	vw := float64(o.cfg.OverlayWidth)
	vh := float64(o.cfg.OverlayHeight)
	if vw == 0 {
		vw = 1920
	}
	if vh == 0 {
		vh = 1080
	}

	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}

	varSizeMin := o.cfg.SizeVariationMin
	varSizeMax := o.cfg.SizeVariationMax
	if varSizeMin == 0 && varSizeMax == 0 {
		varSizeMin = 0.7
		varSizeMax = 1.3
	} else if varSizeMin == 0 {
		varSizeMin = 0.25
	} else if varSizeMax == 0 {
		varSizeMax = 3.0
	}

	baseSize := math.Min(vw, vh) * 0.10 * scale

	for i := range o.previewImages {
		sizeVariation := varSizeMin + rand.Float64()*(varSizeMax-varSizeMin)
		o.previewImages[i].Size = baseSize * sizeVariation
	}

	images := make([]SavedImage, len(o.previewImages))
	copy(images, o.previewImages)
	o.previewImagesMu.Unlock()

	o.broadcastSSE(map[string]interface{}{
		"type":   "preview-redraw",
		"images": images,
	})
}

func (o *OverlayServer) RecalculateSavedSizes() {
	o.savedImagesMu.Lock()
	if len(o.savedImages) == 0 {
		o.savedImagesMu.Unlock()
		return
	}

	vw := float64(o.cfg.OverlayWidth)
	vh := float64(o.cfg.OverlayHeight)
	if vw == 0 {
		vw = 1920
	}
	if vh == 0 {
		vh = 1080
	}

	varSizeMin := o.cfg.SizeVariationMin
	varSizeMax := o.cfg.SizeVariationMax
	if varSizeMin == 0 && varSizeMax == 0 {
		varSizeMin = 0.7
		varSizeMax = 1.3
	} else if varSizeMin == 0 {
		varSizeMin = 0.25
	} else if varSizeMax == 0 {
		varSizeMax = 3.0
	}

	baseSize := math.Min(vw, vh) * 0.10

	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}

	for i := range o.savedImages {
		sizeVariation := varSizeMin + rand.Float64()*(varSizeMax-varSizeMin)
		o.savedImages[i].Size = baseSize * scale * sizeVariation
	}

	data, _ := json.MarshalIndent(o.savedImages, "", "  ")
	images := make([]SavedImage, len(o.savedImages))
	copy(images, o.savedImages)
	o.savedImagesMu.Unlock()

	os.WriteFile(o.savedImagesFile, data, 0644)

	if o.onCountChanged != nil {
		o.onCountChanged(len(images))
	}

	o.broadcastSSE(map[string]interface{}{
		"type":   "saved-redraw",
		"images": images,
		"rev":    time.Now().UnixNano(),
	})
}

func (o *OverlayServer) BroadcastClear() {
	o.broadcastSSE(map[string]interface{}{
		"type": "clear",
	})
	if o.onClear != nil {
		o.onClear()
	}
}

func (o *OverlayServer) BroadcastPreviewMode(enabled bool) {
	o.broadcastSSE(map[string]interface{}{
		"type":    "preview-mode",
		"enabled": enabled,
	})
}

func (o *OverlayServer) Start() {
	for {
		o.startMu.Lock()
		port := o.cfg.Port
		if port == 0 {
			port = 8080
		}
		if o.started {
			if o.runningPort == port {
				o.startMu.Unlock()
				return
			}
			old := o.httpServer
			o.httpServer = nil
			o.started = false
			o.startMu.Unlock()
			if old != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = old.Shutdown(ctx)
				cancel()
			}
			continue
		}
		o.started = true
		o.runningPort = port
		o.startMu.Unlock()
		break
	}

	o.loadSavedImages()
	if o.onCountChanged != nil {
		o.onCountChanged(o.SavedImageCount())
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", o.serveOverlay)
	mux.HandleFunc("/events", o.handleSSE)
	mux.HandleFunc("/image", o.serveImage)

	port := o.cfg.Port
	if port == 0 {
		port = 8080
	}

	o.log(fmt.Sprintf("OBS Browser Source URL: http://localhost:%d/", port))
	srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: mux}
	o.startMu.Lock()
	o.httpServer = srv
	o.startMu.Unlock()

	err := srv.ListenAndServe()
	o.startMu.Lock()
	if o.httpServer == srv {
		o.httpServer = nil
		o.started = false
	}
	o.startMu.Unlock()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		o.log(fmt.Sprintf("HTTP server error: %v", err))
	}
}

func (o *OverlayServer) serveOverlay(w http.ResponseWriter, r *http.Request) {
	width := o.cfg.OverlayWidth
	height := o.cfg.OverlayHeight

	if width == 0 {
		width = 1920
	}
	if height == 0 {
		height = 1080
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, overlayHTML, width, height)
}

func (o *OverlayServer) serveImage(w http.ResponseWriter, r *http.Request) {
	imageFile := o.imageFileForUser(r.URL.Query().Get("user"))

	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	http.ServeFile(w, r, imageFile)
}

func (o *OverlayServer) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	msgCh := make(chan []byte, 64)

	o.sseMu.Lock()
	o.sseClients[msgCh] = true
	o.sseMu.Unlock()

	defer func() {
		o.sseMu.Lock()
		delete(o.sseClients, msgCh)
		o.sseMu.Unlock()
	}()

	fmt.Fprintf(w, "data: {\"type\":\"connected\"}\n\n")
	flusher.Flush()

	o.savedImagesMu.Lock()
	if len(o.savedImages) > 0 {
		loadMsg, _ := json.Marshal(map[string]interface{}{
			"type":   "load",
			"images": o.savedImages,
			"rev":    time.Now().UnixNano(),
		})
		fmt.Fprintf(w, "data: %s\n\n", loadMsg)
		flusher.Flush()
	}
	o.savedImagesMu.Unlock()

	o.previewImagesMu.Lock()
	if len(o.previewImages) > 0 {
		previewLoadMsg, _ := json.Marshal(map[string]interface{}{
			"type":   "preview-load",
			"images": o.previewImages,
			"rev":    time.Now().UnixNano(),
		})
		fmt.Fprintf(w, "data: %s\n\n", previewLoadMsg)
		flusher.Flush()
	}
	o.previewImagesMu.Unlock()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-msgCh:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-time.After(30 * time.Second):
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func (o *OverlayServer) broadcastSSE(msg interface{}) {
	data, _ := json.Marshal(msg)
	o.sseMu.Lock()
	defer o.sseMu.Unlock()
	for ch := range o.sseClients {
		select {
		case ch <- data:
		default:
		}
	}
}

const overlayHTML = `<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <title>Gunter Overlay</title>
    <style>
        * { margin: 0; padding: 0; box-sizing: border-box; }
        body { 
            width: %dpx; 
            height: %dpx; 
            overflow: hidden; 
            background: transparent; 
            position: relative;
        }
        .floating-image {
            position: absolute;
            pointer-events: none;
            user-select: none;
            image-rendering: auto;
        }
        .hidden { display: none; }
    </style>
</head>
<body>
    <div id="container"></div>
    <div id="preview-container"></div>

    <script>
        const container = document.getElementById('container');
        const previewContainer = document.getElementById('preview-container');
        const eventSource = new EventSource('/events');
        let previewCounter = 0;
        const aspectCache = new Map();

        function imageURL(user, rev) {
            let url = '/image';
            if (user) {
                url += '?user=' + encodeURIComponent(user);
            }
            if (rev) {
                url += (url.indexOf('?') === -1 ? '?' : '&') + 'v=' + encodeURIComponent(rev);
            }
            return url;
        }

        function getDisplaySize(requestedSize, aspect) {
            if (!aspect || aspect <= 0) {
                aspect = 1;
            }
            if (aspect >= 1) {
                return { w: requestedSize, h: requestedSize / aspect };
            }
            return { w: requestedSize * aspect, h: requestedSize };
        }

        function positionElement(el, data, dims) {
            const vw = document.body.clientWidth;
            if (data.rotation === 0) {
                el.style.left = data.x + 'px';
                el.style.bottom = '0px';
            } else if (data.rotation === 180) {
                el.style.left = data.x + 'px';
                el.style.top = '0px';
            } else if (data.rotation === -90) {
                el.style.left = (vw - (dims.w + dims.h) / 2) + 'px';
                el.style.top = (data.y + (dims.w - dims.h) / 2) + 'px';
            } else if (data.rotation === 90) {
                el.style.left = ((dims.h - dims.w) / 2) + 'px';
                el.style.top = (data.y + (dims.w - dims.h) / 2) + 'px';
            }
            el.style.transform = 'rotate(' + data.rotation + 'deg)';
        }

        function addInstance(parent, data, fade, rev) {
            const img = document.createElement('img');
            const url = imageURL(data.user, rev);
            img.className = 'floating-image';
            img.style.pointerEvents = 'none';
            img.style.userSelect = 'none';

            function layout(aspect) {
                const dims = getDisplaySize(data.size, aspect);
                img.style.width = dims.w + 'px';
                img.style.height = dims.h + 'px';
                positionElement(img, data, dims);
            }

            layout(aspectCache.get(url) || 1);
            img.onload = function() {
                if (img.naturalWidth > 0 && img.naturalHeight > 0) {
                    const aspect = img.naturalWidth / img.naturalHeight;
                    aspectCache.set(url, aspect);
                    layout(aspect);
                }
            };
            img.src = url;

            if (fade) {
                img.style.opacity = '0';
                img.style.transition = 'opacity 0.3s ease-out';
                requestAnimationFrame(function() { img.style.opacity = '1'; });
            } else {
                img.style.opacity = '1';
            }

            img.style.zIndex = Math.round(10000 - data.size);
            parent.appendChild(img);
        }

        function clearContainer(target) {
            while (target.firstChild) {
                target.removeChild(target.firstChild);
            }
        }

        eventSource.onmessage = (event) => {
            const msg = JSON.parse(event.data);
            if (msg.type === 'load') {
                clearContainer(container);
                aspectCache.clear();
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(container, data, false, rev));
            } else if (msg.type === 'redeem') {
                addInstance(container, msg.image, true, msg.rev || '');
            } else if (msg.type === 'clear') {
                clearContainer(container);
            } else if (msg.type === 'saved-redraw') {
                clearContainer(container);
                aspectCache.clear();
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(container, data, false, rev));
            } else if (msg.type === 'preview-add') {
                addInstance(previewContainer, msg.image, true);
            } else if (msg.type === 'preview-clear') {
                clearContainer(previewContainer);
            } else if (msg.type === 'preview-load') {
                clearContainer(previewContainer);
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(previewContainer, data, false, rev));
            } else if (msg.type === 'preview-redraw') {
                clearContainer(previewContainer);
                msg.images.forEach(data => addInstance(previewContainer, data, false));
            } else if (msg.type === 'preview-mode') {
                if (msg.enabled) {
                    container.classList.add('hidden');
                    previewContainer.classList.remove('hidden');
                } else {
                    container.classList.remove('hidden');
                    previewContainer.classList.add('hidden');
                }
            }
        };
    </script>
</body>
</html>`
