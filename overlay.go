package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net/http"
	"os"
	"sync"
	"time"
)

type SavedImage struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Size     float64 `json:"size"`
	Rotation float64 `json:"rotation"`
}

type OverlayServer struct {
	cfg             *Config
	savedImages     []SavedImage
	savedImagesMu   sync.Mutex
	previewImages   []SavedImage
	previewImagesMu sync.Mutex
	sseMu           sync.Mutex
	sseClients      map[chan []byte]bool
	savedImagesFile string
	onLog           func(string)
	onClear         func()
	onCountChanged  func(int)
	onPreviewCountChanged func(int)
}

func NewOverlayServer(cfg *Config) *OverlayServer {
	return &OverlayServer{
		cfg:             cfg,
		sseClients:      make(map[chan []byte]bool),
		savedImagesFile: "data/saved_images.json",
	}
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
	o.appendSavedImage(img)
	o.broadcastSSE(map[string]interface{}{
		"type":  "redeem",
		"user":  userName,
		"image": img,
	})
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
	if err := http.ListenAndServe(fmt.Sprintf(":%d", port), mux); err != nil {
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
	imageFile := o.cfg.ImageFile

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
        let imageCounter = 0;
        let previewCounter = 0;

        const sourceImg = new Image();
        let sourceAspect = 1;
        sourceImg.onload = function() {
            sourceAspect = sourceImg.naturalWidth / sourceImg.naturalHeight;
        };
        sourceImg.src = '/image';

        function getDisplaySize(requestedSize) {
            if (sourceAspect >= 1) {
                return { w: requestedSize, h: requestedSize / sourceAspect };
            }
            return { w: requestedSize * sourceAspect, h: requestedSize };
        }

        function positionElement(el, data, h) {
            const vw = document.body.clientWidth;
            if (data.rotation === 0) {
                el.style.left = data.x + 'px';
                el.style.bottom = '0px';
            } else if (data.rotation === 180) {
                el.style.left = data.x + 'px';
                el.style.top = '0px';
            } else if (data.rotation === -90) {
                el.style.left = (vw - (h + data.size) / 2) + 'px';
                el.style.top = data.y + 'px';
            } else if (data.rotation === 90) {
                el.style.left = ((h - data.size) / 2) + 'px';
                el.style.top = data.y + 'px';
            }
            el.style.transform = 'rotate(' + data.rotation + 'deg)';
        }

        function addInstance(parent, data, fade) {
            const img = document.createElement('img');
            img.src = '/image';
            img.className = 'floating-image';
            img.style.pointerEvents = 'none';
            img.style.userSelect = 'none';

            const dims = getDisplaySize(data.size);
            img.style.width = dims.w + 'px';
            img.style.height = dims.h + 'px';

            if (fade) {
                img.style.opacity = '0';
                img.style.transition = 'opacity 0.3s ease-out';
                requestAnimationFrame(function() { img.style.opacity = '1'; });
            } else {
                img.style.opacity = '1';
            }

            positionElement(img, data, dims.h);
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
                msg.images.forEach(data => addInstance(container, data, false));
            } else if (msg.type === 'redeem') {
                addInstance(container, msg.image, true);
            } else if (msg.type === 'clear') {
                clearContainer(container);
            } else if (msg.type === 'saved-redraw') {
                clearContainer(container);
                msg.images.forEach(data => addInstance(container, data, false));
            } else if (msg.type === 'preview-add') {
                addInstance(previewContainer, msg.image, true);
            } else if (msg.type === 'preview-clear') {
                clearContainer(previewContainer);
            } else if (msg.type === 'preview-load') {
                msg.images.forEach(data => addInstance(previewContainer, data, false));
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
