package overlay

import (
	"bytes"
	"image/png"
	"math"
	"testing"

	"gunter-overlay/internal/config"
)

func newTestServer() *Server {
	cfg := &config.Config{
		OverlayWidth:      1920,
		OverlayHeight:     1080,
		SizeVariationMin:  0.7,
		SizeVariationMax:  1.3,
		ClusteringEnabled: true,
	}
	return New(cfg)
}

func TestClusteringDisabledUsesRandomPlacement(t *testing.T) {
	o := newTestServer()
	o.cfg.ClusteringEnabled = false

	var images []SavedImage
	for i := 0; i < 100; i++ {
		img := o.computeImageDataForExisting(images, 1)
		if img.Centered || img.Order != i+1 {
			t.Fatalf("expected legacy random placement with order %d, got %+v", i+1, img)
		}
		images = append(images, img)
	}
}

func TestEnginePlacementsUseBorderCoverageRules(t *testing.T) {
	o := newTestServer()
	vw, vh := o.overlayDimensions()
	sizeScale := o.placementSizeScale(vw, vh, 1)

	var images []SavedImage
	edgeCounts := map[int]int{}
	for i := 0; i < 200; i++ {
		img := o.computeImageDataForExisting(images, 1)
		if !img.Centered || img.Order != i+1 {
			t.Fatalf("expected centered image with order %d, got %+v", i+1, img)
		}
		if img.BaseSize < 80 || img.BaseSize > 200 {
			t.Fatalf("base size out of range: %.2f", img.BaseSize)
		}
		if math.Abs(img.Size-img.BaseSize*sizeScale) > 1e-6 {
			t.Fatalf("size %.2f does not match base %.2f * scale %.2f", img.Size, img.BaseSize, sizeScale)
		}
		rotation := math.Mod(img.Rotation, 360)
		if rotation < 0 {
			rotation += 360
		}
		nearestEdge := int(math.Round(rotation/90)) % 4
		nominal := float64(nearestEdge * 90)
		diff := math.Abs(rotation - nominal)
		if diff > 180 {
			diff = 360 - diff
		}
		if diff > 16 {
			t.Fatalf("rotation %.1f is too far from an edge orientation", img.Rotation)
		}
		edgeCounts[nearestEdge]++
		images = append(images, img)
	}
	for edge := 0; edge < 4; edge++ {
		if edgeCounts[edge] == 0 {
			t.Fatalf("expected images on all four edges, got %v", edgeCounts)
		}
	}
}

func TestCornerTiltFadesFromCorner(t *testing.T) {
	e := newPlacementEngine(1920, 1080)
	maxTilt := 10 * math.Pi / 180
	if got := e.cornerTilt(0); math.Abs(got+maxTilt) > 1e-6 {
		t.Fatalf("tilt at top-left start = %.4f, want %.4f", got, -maxTilt)
	}
	if got := e.cornerTilt(1920 / 2); math.Abs(got) > 1e-6 {
		t.Fatalf("tilt at top middle = %.4f, want 0", got)
	}
	if got := e.cornerTilt(1920 - 1); got <= 0 || got >= maxTilt {
		t.Fatalf("tilt near top-right end = %.4f, want between 0 and %.4f", got, maxTilt)
	}
}

func TestStackedImageInheritsSupportRotation(t *testing.T) {
	e := newPlacementEngine(1920, 1080)
	for col := 0; col < e.cols; col++ {
		e.covered[col][0] = true
		e.rotations[col][0] = 37.5
		e.front[col] = 1
	}
	img, ok := e.place(1.3)
	if !ok {
		t.Fatal("expected placement")
	}
	if math.Abs(img.Rotation-37.5) > 1e-6 {
		t.Fatalf("stacked rotation = %.2f, want 37.5", img.Rotation)
	}
}

func TestEngineStopsWhenBorderIsFull(t *testing.T) {
	engine := newPlacementEngine(1920, 1080)
	placed := 0
	for i := 0; i < 3000; i++ {
		if _, ok := engine.place(1.3); !ok {
			break
		}
		placed++
	}
	if placed == 0 {
		t.Fatal("expected at least one placement")
	}
	for c := 0; c < engine.cols; c++ {
		if engine.front[c] < engine.rows {
			t.Fatalf("column %d still open after engine reported full", c)
		}
	}
}

func TestUnifiedResizeKeepsSizeRelation(t *testing.T) {
	o := newTestServer()

	var images []SavedImage
	for i := 0; i < 60; i++ {
		images = append(images, o.computeImageDataForExisting(images, 1))
	}
	o.resizeImages(images, 1.5)

	sizeScale := o.placementSizeScale(1920, 1080, 1.5)
	for i, img := range images {
		expected := img.BaseSize * sizeScale
		if math.Abs(img.Size-expected) > 1e-6 {
			t.Fatalf("image %d resize size = %.2f, want %.2f", i, img.Size, expected)
		}
	}
}

func TestGIFSpriteSheetGeneration(t *testing.T) {
	o := newTestServer()
	o.cfg.ImageFile = "../../assets/GunterLurking-4x.gif"
	data, err := o.gifDataForUser("")
	if err != nil {
		t.Fatalf("gifDataForUser failed: %v", err)
	}
	if data.info.Width <= 0 || data.info.Height <= 0 || len(data.info.Frames) == 0 {
		t.Fatalf("invalid gif info: %+v", data.info)
	}
	if data.info.Duration <= 0 {
		t.Fatalf("invalid gif duration: %d", data.info.Duration)
	}
	sheet, err := png.Decode(bytes.NewReader(data.sheet))
	if err != nil {
		t.Fatalf("invalid sheet png: %v", err)
	}
	if got, want := sheet.Bounds().Dx(), data.info.Width*len(data.info.Frames); got != want {
		t.Fatalf("sheet width = %d, want %d", got, want)
	}
	if got, want := sheet.Bounds().Dy(), data.info.Height; got != want {
		t.Fatalf("sheet height = %d, want %d", got, want)
	}
}

func TestRandomPlacementStaysWithinOverlay(t *testing.T) {
	o := newTestServer()
	o.cfg.ClusteringEnabled = false

	for i := 0; i < 200; i++ {
		img := o.computeImageDataForExisting(nil, 1)
		if img.Size <= 0 {
			t.Fatalf("non-positive size: %+v", img)
		}
		if img.X < -0.001 || img.X > 1920-img.Size+0.001 || img.Y < -0.001 || img.Y > 1080-img.Size+0.001 {
			t.Fatalf("image outside overlay: %+v", img)
		}
		if math.IsNaN(img.X) || math.IsNaN(img.Y) || math.IsNaN(img.Size) {
			t.Fatalf("invalid placement: %+v", img)
		}
	}
}
