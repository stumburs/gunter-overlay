package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/png"
	"net/http"
	"os"
	"time"
)

type gifFrameInfo struct {
	X     int `json:"x"`
	Y     int `json:"y"`
	W     int `json:"w"`
	H     int `json:"h"`
	Delay int `json:"delay"`
}

type gifInfo struct {
	Width    int            `json:"width"`
	Height   int            `json:"height"`
	Duration int            `json:"duration"`
	Frames   []gifFrameInfo `json:"frames"`
}

type cachedGIF struct {
	filePath string
	modTime  time.Time
	fileSize int64
	sheet    []byte
	info     gifInfo
}

func (o *Server) gifDataForUser(userName string) (cachedGIF, error) {
	filePath := o.imageFileForUser(userName)
	stat, err := os.Stat(filePath)
	if err != nil {
		return cachedGIF{}, err
	}

	o.gifMu.Lock()
	defer o.gifMu.Unlock()
	if cached, ok := o.gifCache[userName]; ok &&
		cached.filePath == filePath &&
		cached.modTime.Equal(stat.ModTime()) &&
		cached.fileSize == stat.Size() {
		return cached, nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return cachedGIF{}, err
	}
	defer f.Close()
	anim, err := gif.DecodeAll(f)
	if err != nil {
		return cachedGIF{}, err
	}
	if len(anim.Image) == 0 || anim.Config.Width <= 0 || anim.Config.Height <= 0 {
		return cachedGIF{}, fmt.Errorf("gif has no frames")
	}

	width, height := anim.Config.Width, anim.Config.Height
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	snapshots := make([]*image.RGBA, len(anim.Image))
	var saved *image.RGBA
	previousDisposal := byte(0)
	var previousRect image.Rectangle

	for i, frame := range anim.Image {
		if i > 0 {
			switch previousDisposal {
			case gif.DisposalBackground:
				draw.Draw(canvas, previousRect, image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				if saved != nil {
					copy(canvas.Pix, saved.Pix)
				}
			}
		}

		disposal := byte(0)
		if i < len(anim.Disposal) {
			disposal = anim.Disposal[i]
		}
		var backup *image.RGBA
		if disposal == gif.DisposalPrevious {
			backup = image.NewRGBA(canvas.Bounds())
			copy(backup.Pix, canvas.Pix)
		}

		frameBounds := frame.Bounds()
		draw.Draw(canvas, frameBounds, frame, frameBounds.Min, draw.Over)

		snapshot := image.NewRGBA(canvas.Bounds())
		copy(snapshot.Pix, canvas.Pix)
		snapshots[i] = snapshot

		saved = backup
		previousDisposal = disposal
		previousRect = frameBounds
	}

	sheet := image.NewRGBA(image.Rect(0, 0, width*len(snapshots), height))
	info := gifInfo{
		Width:  width,
		Height: height,
		Frames: make([]gifFrameInfo, 0, len(snapshots)),
	}
	for i, snapshot := range snapshots {
		x := i * width
		draw.Draw(sheet, image.Rect(x, 0, x+width, height), snapshot, image.Point{}, draw.Src)
		delay := 100
		if i < len(anim.Delay) {
			delay = anim.Delay[i] * 10
		}
		if delay <= 0 {
			delay = 100
		}
		info.Frames = append(info.Frames, gifFrameInfo{X: x, Y: 0, W: width, H: height, Delay: delay})
		info.Duration += delay
	}
	if info.Duration <= 0 {
		info.Duration = 100
	}

	var sheetBuffer bytes.Buffer
	if err := png.Encode(&sheetBuffer, sheet); err != nil {
		return cachedGIF{}, err
	}

	cached := cachedGIF{
		filePath: filePath,
		modTime:  stat.ModTime(),
		fileSize: stat.Size(),
		sheet:    sheetBuffer.Bytes(),
		info:     info,
	}
	o.gifCache[userName] = cached
	return cached, nil
}

func (o *Server) serveGIFInfo(w http.ResponseWriter, r *http.Request) {
	data, err := o.gifDataForUser(r.URL.Query().Get("user"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	_ = json.NewEncoder(w).Encode(data.info)
}

func (o *Server) serveGIFSheet(w http.ResponseWriter, r *http.Request) {
	data, err := o.gifDataForUser(r.URL.Query().Get("user"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	_, _ = w.Write(data.sheet)
}
