package overlay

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

	"gunter-overlay/internal/config"
)

type SavedImage struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Size       float64 `json:"size"`
	Rotation   float64 `json:"rotation"`
	User       string  `json:"user,omitempty"`
	Offset     float64 `json:"offset,omitempty"`
	SizeFactor float64 `json:"size_factor,omitempty"`
	BaseSize   float64 `json:"base_size,omitempty"`
	IsGIF      bool    `json:"is_gif,omitempty"`
	CenterX    float64 `json:"center_x,omitempty"`
	CenterY    float64 `json:"center_y,omitempty"`
	Centered   bool    `json:"centered,omitempty"`
	Order      int     `json:"order,omitempty"`
}

type CustomUser struct {
	Username  string `json:"username"`
	ImageFile string `json:"image_file"`
	Enabled   bool   `json:"enabled"`
}

type Server struct {
	cfg                   *config.Config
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
	gifMu                 sync.Mutex
	gifCache              map[string]cachedGIF
	onLog                 func(string)
	onClear               func()
	onCountChanged        func(int)
	onPreviewCountChanged func(int)
}

func New(cfg *config.Config) *Server {
	o := &Server{
		cfg:             cfg,
		sseClients:      make(map[chan []byte]bool),
		savedImagesFile: "data/saved_images.json",
		customUsersFile: "data/custom_users.json",
		gifCache:        make(map[string]cachedGIF),
	}
	o.loadCustomUsers()
	return o
}

func (o *Server) SetOnLog(fn func(string)) {
	o.onLog = fn
}

func (o *Server) SetOnClear(fn func()) {
	o.onClear = fn
}

func (o *Server) SetOnCountChanged(fn func(int)) {
	o.onCountChanged = fn
}

func (o *Server) SetOnPreviewCountChanged(fn func(int)) {
	o.onPreviewCountChanged = fn
}

func (o *Server) log(msg string) {
	if o.onLog != nil {
		o.onLog(msg)
	} else {
		log.Println(msg)
	}
}

func (o *Server) loadCustomUsers() {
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

func (o *Server) saveCustomUsers(users []CustomUser) error {
	if err := os.MkdirAll("data", 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(o.customUsersFile, data, 0644)
}

func (o *Server) CustomUsers() []CustomUser {
	o.customUsersMu.RLock()
	defer o.customUsersMu.RUnlock()
	users := make([]CustomUser, len(o.customUsers))
	copy(users, o.customUsers)
	return users
}

func (o *Server) updateCustomUsers(mutate func([]CustomUser) ([]CustomUser, error)) error {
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

func (o *Server) AddCustomUser(user CustomUser) error {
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

func (o *Server) SetCustomUserEnabled(username string, enabled bool) error {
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

func (o *Server) RemoveCustomUser(username string) error {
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
func (o *Server) imageFileForUser(username string) string {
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

func isGIFFile(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".gif")
}

func (o *Server) redrawSavedImages() {
	o.savedImagesMu.Lock()
	for i := range o.savedImages {
		o.savedImages[i].IsGIF = isGIFFile(o.imageFileForUser(o.savedImages[i].User))
	}
	images := make([]SavedImage, len(o.savedImages))
	copy(images, o.savedImages)
	o.savedImagesMu.Unlock()

	o.broadcastSSE(map[string]interface{}{
		"type":   "saved-redraw",
		"images": images,
		"rev":    time.Now().UnixNano(),
	})
}

func (o *Server) loadSavedImages() {
	os.MkdirAll("data", 0644)
	data, err := os.ReadFile(o.savedImagesFile)
	if err != nil {
		os.WriteFile(o.savedImagesFile, []byte("[]"), 0644)
		return
	}
	o.savedImagesMu.Lock()
	defer o.savedImagesMu.Unlock()
	json.Unmarshal(data, &o.savedImages)
	backfillImageMetadata(o.savedImages)
	for i := range o.savedImages {
		o.savedImages[i].IsGIF = isGIFFile(o.imageFileForUser(o.savedImages[i].User))
	}
}

func backfillImageMetadata(images []SavedImage) {
	for i := range images {
		if images[i].Order <= 0 {
			images[i].Order = i + 1
		}
	}
}

func (o *Server) addSavedImage(userName string) SavedImage {
	o.savedImagesMu.Lock()
	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}
	img := o.computeImageDataForExisting(o.savedImages, scale)
	img.User = userName
	img.IsGIF = isGIFFile(o.imageFileForUser(userName))
	o.savedImages = append(o.savedImages, img)
	data, _ := json.MarshalIndent(o.savedImages, "", "  ")
	count := len(o.savedImages)
	o.savedImagesMu.Unlock()

	_ = os.WriteFile(o.savedImagesFile, data, 0644)
	if o.onCountChanged != nil {
		o.onCountChanged(count)
	}
	return img
}

func (o *Server) ClearSavedImages() {
	o.savedImagesMu.Lock()
	o.savedImages = nil
	o.savedImagesMu.Unlock()
	os.WriteFile(o.savedImagesFile, []byte("[]"), 0644)
	if o.onCountChanged != nil {
		o.onCountChanged(0)
	}
}

func (o *Server) SavedImageCount() int {
	o.savedImagesMu.Lock()
	defer o.savedImagesMu.Unlock()
	return len(o.savedImages)
}

func (o *Server) overlayDimensions() (float64, float64) {
	vw := float64(o.cfg.OverlayWidth)
	vh := float64(o.cfg.OverlayHeight)
	if vw == 0 {
		vw = 1920
	}
	if vh == 0 {
		vh = 1080
	}
	return vw, vh
}

func (o *Server) sizeVariationRange() (float64, float64) {
	varSizeMin := o.cfg.SizeVariationMin
	varSizeMax := o.cfg.SizeVariationMax
	if varSizeMin == 0 && varSizeMax == 0 {
		return 0.7, 1.3
	}
	if varSizeMin == 0 {
		varSizeMin = 0.25
	}
	if varSizeMax == 0 {
		varSizeMax = 3.0
	}
	return varSizeMin, varSizeMax
}

const (
	maxOverlapFraction   = 0.55
	unifiedSizeSlope     = 0.20
	unifiedSizeMaxFactor = 1.80
	unifiedLateralWeight = 0.90
	unifiedSearchRadius  = 4.0
	visibleImageExtent   = 0.55
	minVisibleOverlap    = 0.28
	minVisibleOutside    = 0.12
	minSupportArea       = 0.65
	minStackSizeFactor   = 1.03
	maxStackSizeFactor   = 1.07
)

func randomVariation(minVariation, maxVariation float64) float64 {
	return minVariation + rand.Float64()*(maxVariation-minVariation)
}

func clamp(value, minValue, maxValue float64) float64 {
	if maxValue < minValue {
		return minValue
	}
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func edgeFromRotation(rotation float64) int {
	switch rotation {
	case 180:
		return 0
	case -90:
		return 1
	case 0:
		return 2
	case 90:
		return 3
	default:
		return 2
	}
}

func rotationForEdge(edge int) float64 {
	switch edge {
	case 0:
		return 180
	case 1:
		return -90
	case 3:
		return 90
	default:
		return 0
	}
}

func positionOnEdge(edge int, center, size, vw, vh float64) (float64, float64) {
	switch edge {
	case 0: // Top edge Ã¢â‚¬â€ top of image faces down (center)
		return center - size/2, 0
	case 1: // Right edge Ã¢â‚¬â€ top of image faces left (center)
		return vw - size, center - size/2
	case 2: // Bottom edge Ã¢â‚¬â€ top of image faces up (center)
		return center - size/2, vh - size
	default: // Left edge Ã¢â‚¬â€ top of image faces right (center)
		return 0, center - size/2
	}
}

func randomEdge(vw, vh float64) int {
	total := 2 * (vw + vh)
	r := rand.Float64() * total
	switch {
	case r < vw:
		return 0
	case r < vw+vh:
		return 1
	case r < 2*vw+vh:
		return 2
	default:
		return 3
	}
}

func randomPlacement(vw, vh, baseSize, minVariation, maxVariation float64) SavedImage {
	edge := randomEdge(vw, vh)
	size := baseSize * randomVariation(minVariation, maxVariation)
	edgeLen := vw
	if edge == 1 || edge == 3 {
		edgeLen = vh
	}
	center := edgeLen / 2
	if edgeLen > size {
		center = size/2 + rand.Float64()*(edgeLen-size)
	}
	x, y := positionOnEdge(edge, center, size, vw, vh)
	return SavedImage{X: x, Y: y, Size: size, Rotation: rotationForEdge(edge)}
}

type imageRect struct {
	left, top, right, bottom float64
}

func imageBounds(img SavedImage, vw, vh float64) imageRect {
	size := img.Size
	if img.Centered {
		radians := img.Rotation * math.Pi / 180
		half := size / 2 * (math.Abs(math.Cos(radians)) + math.Abs(math.Sin(radians)))
		return imageRect{
			left:   img.CenterX - half,
			top:    img.CenterY - half,
			right:  img.CenterX + half,
			bottom: img.CenterY + half,
		}
	}
	switch edgeFromRotation(img.Rotation) {
	case 0: // Top edge (rotation 180)
		top := img.Offset
		return imageRect{left: img.X, top: top, right: img.X + size, bottom: top + size}
	case 1: // Right edge (rotation -90)
		left := vw - size - img.Offset
		return imageRect{left: left, top: img.Y, right: left + size, bottom: img.Y + size}
	case 2: // Bottom edge (rotation 0)
		top := vh - size - img.Offset
		return imageRect{left: img.X, top: top, right: img.X + size, bottom: top + size}
	default: // Left edge (rotation 90)
		left := img.Offset
		return imageRect{left: left, top: img.Y, right: left + size, bottom: img.Y + size}
	}
}

func overlapArea(a, b imageRect) float64 {
	width := math.Min(a.right, b.right) - math.Max(a.left, b.left)
	height := math.Min(a.bottom, b.bottom) - math.Max(a.top, b.top)
	if width <= 0 || height <= 0 {
		return 0
	}
	return width * height
}

// overlapsTooMuch reports whether any existing image covers more than the
// allowed fraction of the candidate image's area.
func overlapsTooMuch(candidate SavedImage, existing []SavedImage, vw, vh float64) bool {
	bounds := imageBounds(candidate, vw, vh)
	area := math.Max(0, bounds.right-bounds.left) * math.Max(0, bounds.bottom-bounds.top)
	if area <= 0 {
		return true
	}
	maxOverlap := area * maxOverlapFraction
	for _, other := range existing {
		if overlapArea(bounds, imageBounds(other, vw, vh)) > maxOverlap+1e-9 {
			return true
		}
	}
	return false
}

func isSupporting(candidate, other SavedImage, vw, vh float64) bool {
	if candidate.Offset <= 1e-6 || other.Offset >= candidate.Offset {
		return false
	}
	supportEnd := other.Offset + other.Size*visibleImageExtent
	overlap := supportEnd - candidate.Offset
	if overlap < candidate.Size*minVisibleOverlap {
		return false
	}
	candidateEnd := candidate.Offset + candidate.Size*visibleImageExtent
	visibleOutside := candidateEnd - supportEnd
	if visibleOutside < candidate.Size*minVisibleOutside {
		return false
	}
	bounds := imageBounds(candidate, vw, vh)
	otherBounds := imageBounds(other, vw, vh)
	area := math.Max(0, bounds.right-bounds.left) * math.Max(0, bounds.bottom-bounds.top)
	if area <= 0 {
		return false
	}
	return overlapArea(bounds, otherBounds) >= area*minSupportArea
}

func candidateOverlapAllowed(candidate, other SavedImage, edge int, vw, vh float64) bool {
	bounds := imageBounds(candidate, vw, vh)
	otherBounds := imageBounds(other, vw, vh)
	area := math.Max(0, bounds.right-bounds.left) * math.Max(0, bounds.bottom-bounds.top)
	if area <= 0 {
		return false
	}
	overlap := overlapArea(bounds, otherBounds)
	if overlap <= area*maxOverlapFraction+1e-9 {
		return true
	}
	return isSupporting(candidate, other, vw, vh)
}

func unifiedSizeFalloff(baseUnit, offset float64) float64 {
	if baseUnit <= 0 {
		return 1
	}
	factor := 1 + unifiedSizeSlope*(offset/baseUnit)
	if factor < 1 {
		factor = 1
	}
	if factor > unifiedSizeMaxFactor {
		factor = unifiedSizeMaxFactor
	}
	return factor
}

func unifiedImageSize(baseUnit, sizeFactor, offset float64) float64 {
	return baseUnit * sizeFactor * unifiedSizeFalloff(baseUnit, offset)
}

func supportedByExisting(candidate SavedImage, existing []SavedImage, vw, vh float64) bool {
	if candidate.Offset <= 1e-6 {
		return true
	}
	for _, other := range existing {
		if isSupporting(candidate, other, vw, vh) {
			return true
		}
	}
	return false
}

func centeredPosition(edge int, along, offset, size, vw, vh float64) (float64, float64) {
	switch edge {
	case 0: // Top
		return along, offset + size/2
	case 1: // Right
		return vw - offset - size/2, along
	case 2: // Bottom
		return along, vh - offset - size/2
	default: // Left
		return offset + size/2, along
	}
}

func placementEdgeAndAnchor(index int, vw, vh float64) (int, float64) {
	total := 2 * (vw + vh)
	position := math.Mod(float64(index+1)*0.6180339887498949, 1.0)
	distance := position * total
	switch {
	case distance < vw:
		return 0, distance
	case distance < vw+vh:
		return 1, distance - vw
	case distance < 2*vw+vh:
		return 2, distance - vw - vh
	default:
		return 3, distance - 2*vw - vh
	}
}

type placementEngine struct {
	width, height float64
	perimeter     float64
	cell          float64
	depth         float64
	cols, rows    int
	covered       [][]bool
	rotations     [][]float64
	front         []int
}

func newPlacementEngine(width, height float64) *placementEngine {
	perimeter := 2 * (width + height)
	dimScale := math.Min(width/1920, height/1080)
	if dimScale <= 0 {
		dimScale = 1
	}
	desiredCell := 8 * dimScale
	cols := int(math.Round(perimeter / desiredCell))
	if cols < 1 {
		cols = 1
	}
	cell := perimeter / float64(cols)
	depth := 130 * dimScale
	rows := int(math.Ceil(depth / cell))
	if rows < 1 {
		rows = 1
	}
	covered := make([][]bool, cols)
	rotations := make([][]float64, cols)
	for i := range covered {
		covered[i] = make([]bool, rows)
		rotations[i] = make([]float64, rows)
	}
	return &placementEngine{
		width:     width,
		height:    height,
		perimeter: perimeter,
		cell:      cell,
		depth:     depth,
		cols:      cols,
		rows:      rows,
		covered:   covered,
		rotations: rotations,
		front:     make([]int, cols),
	}
}

func (e *placementEngine) cover(p, tip, size, rotation float64) {
	headH := 0.45 * size
	reach := int(math.Ceil((0.4 * size) / e.cell))
	mid := int(math.Round(p/e.cell - 0.5))
	for i := -reach; i <= reach; i++ {
		col := ((mid+i)%e.cols + e.cols) % e.cols
		u := math.Abs((float64(mid+i)+0.5)*e.cell - p)
		for row := 0; row < e.rows; row++ {
			t := (tip - (float64(row)+0.5)*e.cell) / headH
			if t >= 0 && t <= 1 && u <= 0.4*size*math.Sqrt(t) {
				e.covered[col][row] = true
				e.rotations[col][row] = rotation
			}
		}
		for e.front[col] < e.rows && e.covered[col][e.front[col]] {
			e.front[col]++
		}
	}
}

func (e *placementEngine) addExisting(images []SavedImage) {
	for _, img := range images {
		if !img.Centered {
			continue
		}
		p, depth, ok := e.imagePerimeterPosition(img)
		if !ok {
			continue
		}
		e.cover(p, depth, img.Size, img.Rotation)
	}
}

func (e *placementEngine) imagePerimeterPosition(img SavedImage) (float64, float64, bool) {
	rotation := math.Mod(img.Rotation, 360)
	if rotation < 0 {
		rotation += 360
	}
	var p, depth float64
	switch {
	case rotation < 45 || rotation >= 315: // Bottom edge
		p = 2*e.width + e.height - img.CenterX
		depth = e.height - img.CenterY
	case rotation < 135: // Left edge
		p = e.perimeter - img.CenterY
		depth = img.CenterX
	case rotation < 225: // Top edge
		p = img.CenterX
		depth = img.CenterY
	default: // Right edge
		p = e.width + img.CenterY
		depth = e.width - img.CenterX
	}
	p = math.Mod(p, e.perimeter)
	if p < 0 {
		p += e.perimeter
	}
	if depth < 0 {
		depth = 0
	}
	return p, depth, true
}

func (e *placementEngine) onEdge(p, d float64) (float64, float64, float64) {
	if p < e.width {
		return p, d, 0
	}
	p -= e.width
	if p < e.height {
		return e.width - d, p, math.Pi / 2
	}
	p -= e.height
	if p < e.width {
		return e.width - p, e.height - d, math.Pi
	}
	p -= e.width
	return d, e.height - p, -math.Pi / 2
}

func (e *placementEngine) cornerTilt(p float64) float64 {
	cornerRange := math.Min(e.width, e.height) * 0.12
	if cornerRange <= 0 {
		return 0
	}
	const maxTilt = 10 * math.Pi / 180
	var q, edgeLen float64
	switch {
	case p < e.width:
		q, edgeLen = p, e.width
	case p < e.width+e.height:
		q, edgeLen = p-e.width, e.height
	case p < 2*e.width+e.height:
		q, edgeLen = p-e.width-e.height, e.width
	default:
		q, edgeLen = p-2*e.width-e.height, e.height
	}
	if q < cornerRange {
		return -maxTilt * (1 - q/cornerRange)
	}
	if edgeLen-q < cornerRange {
		return maxTilt * (1 - (edgeLen-q)/cornerRange)
	}
	return 0
}

func (e *placementEngine) place(sizeScale float64) (SavedImage, bool) {
	open := make([]int, 0, e.cols)
	for c := 0; c < e.cols; c++ {
		if e.front[c] < e.rows {
			open = append(open, c)
		}
	}
	if len(open) == 0 {
		return SavedImage{}, false
	}

	col := open[rand.Intn(len(open))]
	other := open[rand.Intn(len(open))]
	if e.front[other] < e.front[col] {
		col = other
	}

	rawSize := 80 + rand.Float64()*40
	if rand.Float64() < 0.25 {
		rawSize = 140 + rand.Float64()*60
	}
	size := rawSize * sizeScale
	p := (float64(col) + 0.5) * e.cell

	under := e.rows
	half := int(math.Round((0.2 * size) / e.cell))
	for i := -half; i <= half; i++ {
		c := ((col+i)%e.cols + e.cols) % e.cols
		if e.front[c] < under {
			under = e.front[c]
		}
	}

	headH := 0.45 * size
	tip := math.Max(headH, float64(under)*e.cell+headH*(0.62+0.26*rand.Float64()))
	centerX, centerY, _ := e.onEdge(p, tip)

	inherited := false
	rotation := 0.0
	if under > 0 {
		supportRow := under - 1
		if supportRow >= 0 && supportRow < e.rows && e.covered[col][supportRow] {
			rotation = e.rotations[col][supportRow]
			inherited = true
		}
	}
	if !inherited {
		_, _, angle := e.onEdge(p, tip)
		angle += math.Pi + e.cornerTilt(p) + (rand.Float64()*2-1)*0.1
		rotation = math.Mod(angle*180/math.Pi, 360)
		if rotation < 0 {
			rotation += 360
		}
	}
	e.cover(p, tip, size, rotation)
	return SavedImage{
		Size:     size,
		Rotation: rotation,
		BaseSize: rawSize,
		CenterX:  centerX,
		CenterY:  centerY,
		Centered: true,
	}, true
}

func (o *Server) placementSizeScale(vw, vh, scale float64) float64 {
	if scale <= 0 {
		scale = 1
	}
	minVar, maxVar := o.sizeVariationRange()
	averageVariation := (minVar + maxVar) / 2
	dimScale := math.Min(vw/1920, vh/1080)
	if dimScale <= 0 {
		dimScale = 1
	}
	return scale * 1.3 * dimScale * averageVariation
}

func placeImage(existing []SavedImage, vw, vh, sizeScale float64) (SavedImage, bool) {
	engine := newPlacementEngine(vw, vh)
	engine.addExisting(existing)
	return engine.place(sizeScale)
}

func (o *Server) computeImageDataForExisting(existing []SavedImage, scale float64) SavedImage {
	if scale <= 0 {
		scale = 1.0
	}
	vw, vh := o.overlayDimensions()
	minVar, maxVar := o.sizeVariationRange()
	baseUnit := math.Min(vw, vh) * 0.10 * scale

	nextOrder := 1
	for _, img := range existing {
		if img.Order >= nextOrder {
			nextOrder = img.Order + 1
		}
	}

	var img SavedImage
	if o.cfg.ClusteringEnabled {
		sizeScale := o.placementSizeScale(vw, vh, scale)
		if placed, ok := placeImage(existing, vw, vh, sizeScale); ok {
			img = placed
		} else {
			img = randomPlacement(vw, vh, baseUnit, minVar, maxVar)
		}
	} else {
		img = randomPlacement(vw, vh, baseUnit, minVar, maxVar)
	}
	img.Order = nextOrder
	return img
}

func (o *Server) computeImageData() SavedImage {
	o.savedImagesMu.Lock()
	existing := make([]SavedImage, len(o.savedImages))
	copy(existing, o.savedImages)
	o.savedImagesMu.Unlock()

	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}
	return o.computeImageDataForExisting(existing, scale)
}

func (o *Server) BroadcastRedeem(userName string) {
	img := o.addSavedImage(userName)
	o.broadcastSSE(map[string]interface{}{
		"type":  "redeem",
		"user":  userName,
		"image": img,
		"rev":   time.Now().UnixNano(),
	})
}

// AddManualImage spawns a new image using the same random placement, size,
// and rotation logic as a Twitch redeem.
func (o *Server) AddManualImage() {
	o.BroadcastRedeem("")
}

// RemoveLatestSavedImage removes the most recently added image, whether it was
// spawned manually or by a channel point redeem.
func (o *Server) RemoveLatestSavedImage() bool {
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

func (o *Server) resizeImages(images []SavedImage, scale float64) {
	if len(images) == 0 {
		return
	}
	if scale <= 0 {
		scale = 1.0
	}
	vw, vh := o.overlayDimensions()
	minVariation, maxVariation := o.sizeVariationRange()
	baseSize := math.Min(vw, vh) * 0.10 * scale

	for i := range images {
		img := &images[i]
		oldSize := img.Size

		if img.Centered {
			if img.BaseSize > 0 {
				img.Size = img.BaseSize * o.placementSizeScale(vw, vh, scale)
				continue
			}
			sizeFactor := img.SizeFactor
			if sizeFactor <= 0 {
				sizeFactor = randomVariation(minVariation, maxVariation)
				img.SizeFactor = sizeFactor
			}
			img.Size = unifiedImageSize(baseSize, sizeFactor, img.Offset)
			continue
		}

		size := baseSize * randomVariation(minVariation, maxVariation)
		img.Size = size

		edge := edgeFromRotation(img.Rotation)
		edgeLen := vw
		if edge == 1 || edge == 3 {
			edgeLen = vh
		}
		var center float64
		if edge == 1 || edge == 3 {
			center = img.Y + oldSize/2
		} else {
			center = img.X + oldSize/2
		}
		if edgeLen > size {
			center = clamp(center, size/2, edgeLen-size/2)
		} else {
			center = edgeLen / 2
		}
		if edge == 1 || edge == 3 {
			img.Y = center - size/2
		} else {
			img.X = center - size/2
		}
	}
}

func (o *Server) SetPreviewCount(targetCount int, scale float64) {
	o.previewImagesMu.Lock()
	current := len(o.previewImages)

	if targetCount > current {
		for i := current; i < targetCount; i++ {
			img := o.computeImageDataForExisting(o.previewImages, scale)
			img.IsGIF = isGIFFile(o.imageFileForUser(""))
			o.previewImages = append(o.previewImages, img)
			o.previewImagesMu.Unlock()
			o.broadcastSSE(map[string]interface{}{
				"type":  "preview-add",
				"image": img,
				"rev":   time.Now().UnixNano(),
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
				"rev":    time.Now().UnixNano(),
			})
		}
	}

	count := len(o.previewImages)
	o.previewImagesMu.Unlock()

	if o.onPreviewCountChanged != nil {
		o.onPreviewCountChanged(count)
	}
}

func (o *Server) RecalculatePreviewSizes() {
	o.previewImagesMu.Lock()
	if len(o.previewImages) == 0 {
		o.previewImagesMu.Unlock()
		return
	}

	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}
	o.resizeImages(o.previewImages, scale)

	images := make([]SavedImage, len(o.previewImages))
	copy(images, o.previewImages)
	o.previewImagesMu.Unlock()

	o.broadcastSSE(map[string]interface{}{
		"type":   "preview-redraw",
		"images": images,
		"rev":    time.Now().UnixNano(),
	})
}

// BroadcastImageChanged redraws all currently displayed images so a changed
// default image file is picked up immediately instead of using a cached copy.
func (o *Server) BroadcastImageChanged() {
	o.savedImagesMu.Lock()
	for i := range o.savedImages {
		o.savedImages[i].IsGIF = isGIFFile(o.imageFileForUser(o.savedImages[i].User))
	}
	saved := make([]SavedImage, len(o.savedImages))
	copy(saved, o.savedImages)
	o.savedImagesMu.Unlock()
	if len(saved) > 0 {
		o.broadcastSSE(map[string]interface{}{
			"type":   "saved-redraw",
			"images": saved,
			"rev":    time.Now().UnixNano(),
		})
	}

	o.previewImagesMu.Lock()
	isGif := isGIFFile(o.imageFileForUser(""))
	for i := range o.previewImages {
		o.previewImages[i].IsGIF = isGif
	}
	preview := make([]SavedImage, len(o.previewImages))
	copy(preview, o.previewImages)
	o.previewImagesMu.Unlock()
	if len(preview) > 0 {
		o.broadcastSSE(map[string]interface{}{
			"type":   "preview-redraw",
			"images": preview,
			"rev":    time.Now().UnixNano(),
		})
	}
}

func (o *Server) RecalculateSavedSizes() {
	o.savedImagesMu.Lock()
	if len(o.savedImages) == 0 {
		o.savedImagesMu.Unlock()
		return
	}

	scale := o.cfg.PreviewScale
	if scale == 0 {
		scale = 1.0
	}
	o.resizeImages(o.savedImages, scale)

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

func (o *Server) BroadcastClear() {
	o.broadcastSSE(map[string]interface{}{
		"type": "clear",
	})
	if o.onClear != nil {
		o.onClear()
	}
}

func (o *Server) BroadcastPreviewMode(enabled bool) {
	o.broadcastSSE(map[string]interface{}{
		"type":    "preview-mode",
		"enabled": enabled,
	})
}

func (o *Server) Start() {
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
	mux.HandleFunc("/gif-info", o.serveGIFInfo)
	mux.HandleFunc("/gif-sheet", o.serveGIFSheet)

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

func (o *Server) serveOverlay(w http.ResponseWriter, r *http.Request) {
	width := o.cfg.OverlayWidth
	height := o.cfg.OverlayHeight

	if width == 0 {
		width = 1920
	}
	if height == 0 {
		height = 1080
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	fmt.Fprintf(w, overlayHTML, width, height)
}

func (o *Server) serveImage(w http.ResponseWriter, r *http.Request) {
	imageFile := o.imageFileForUser(r.URL.Query().Get("user"))

	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	http.ServeFile(w, r, imageFile)
}

func (o *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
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

func (o *Server) broadcastSSE(msg interface{}) {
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
        const gifAssets = new Map();
        const gifInstances = new Map();

        function getGIFAsset(parent, user, rev) {
            const key = parent.id + '|' + (user || '');
            let asset = gifAssets.get(key);
            if (asset) {
                return asset;
            }
            asset = {
                ready: false,
                failed: false,
                sheet: null,
                frames: [],
                duration: 0,
                width: 0,
                height: 0,
                listeners: []
            };
            let infoURL = '/gif-info';
            if (user) {
                infoURL += '?user=' + encodeURIComponent(user);
            }
            fetch(infoURL)
                .then(function(resp) {
                    if (!resp.ok) {
                        throw new Error('gif info failed');
                    }
                    return resp.json();
                })
                .then(function(info) {
                    return new Promise(function(resolve, reject) {
                        const sheet = new Image();
                        sheet.onload = function() {
                            resolve({ sheet: sheet, info: info });
                        };
                        sheet.onerror = reject;
                        let sheetURL = '/gif-sheet';
                        const params = [];
                        if (user) {
                            params.push('user=' + encodeURIComponent(user));
                        }
                        if (rev) {
                            params.push('v=' + encodeURIComponent(rev));
                        }
                        if (params.length) {
                            sheetURL += '?' + params.join('&');
                        }
                        sheet.src = sheetURL;
                    });
                })
                .then(function(result) {
                    asset.sheet = result.sheet;
                    asset.frames = result.info.frames || [];
                    asset.duration = result.info.duration || 1;
                    asset.width = result.info.width;
                    asset.height = result.info.height;
                    asset.ready = true;
                    const listeners = asset.listeners;
                    asset.listeners = [];
                    listeners.forEach(function(fn) { fn(null); });
                })
                .catch(function() {
                    asset.failed = true;
                    const listeners = asset.listeners;
                    asset.listeners = [];
                    listeners.forEach(function(fn) { fn(new Error('gif load failed')); });
                });
            gifAssets.set(key, asset);
            return asset;
        }

        function clearGIFAssetsFor(parent) {
            const prefix = parent.id + '|';
            Array.from(gifAssets.keys()).forEach(function(key) {
                if (key.indexOf(prefix) === 0) {
                    gifAssets.delete(key);
                }
            });
        }

        function currentGIFFrame(asset, now) {
            if (!asset.duration || !asset.frames.length) {
                return null;
            }
            let t = now %% asset.duration;
            if (t < 0) {
                t += asset.duration;
            }
            let acc = 0;
            for (let i = 0; i < asset.frames.length; i++) {
                acc += asset.frames[i].delay;
                if (t < acc) {
                    return asset.frames[i];
                }
            }
            return asset.frames[asset.frames.length - 1];
        }

        let lastGIFDraw = 0;
        function renderGIFFrames(now) {
            if (!now || now - lastGIFDraw >= 30) {
                lastGIFDraw = now || 0;
                gifInstances.forEach(function(inst) {
                    const asset = inst.asset;
                    if (!asset.ready || !asset.sheet) {
                        return;
                    }
                    const frame = currentGIFFrame(asset, now || performance.now());
                    if (!frame) {
                        return;
                    }
                    inst.ctx.clearRect(0, 0, inst.canvas.width, inst.canvas.height);
                    inst.ctx.drawImage(
                        asset.sheet,
                        frame.x, frame.y, frame.w, frame.h,
                        0, 0, inst.canvas.width, inst.canvas.height
                    );
                });
            }
            requestAnimationFrame(renderGIFFrames);
        }
        requestAnimationFrame(renderGIFFrames);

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
            if (data.centered) {
                const cx = Number(data.center_x) || 0;
                const cy = Number(data.center_y) || 0;
                el.style.left = (cx - dims.w / 2) + 'px';
                el.style.top = (cy - dims.h / 2) + 'px';
                el.style.transform = 'rotate(' + data.rotation + 'deg)';
                return;
            }
            const offset = Number(data.offset) || 0;
            if (data.rotation === 0) {
                el.style.left = data.x + 'px';
                el.style.bottom = offset + 'px';
            } else if (data.rotation === 180) {
                el.style.left = data.x + 'px';
                el.style.top = offset + 'px';
            } else if (data.rotation === -90) {
                el.style.left = (vw - (dims.w + dims.h) / 2 - offset) + 'px';
                el.style.top = (data.y + (dims.w - dims.h) / 2) + 'px';
            } else if (data.rotation === 90) {
                el.style.left = ((dims.h - dims.w) / 2 + offset) + 'px';
                el.style.top = (data.y + (dims.w - dims.h) / 2) + 'px';
            }
            el.style.transform = 'rotate(' + data.rotation + 'deg)';
        }

        function applyFade(el, fade) {
            if (fade) {
                el.style.opacity = '0';
                el.style.transition = 'opacity 0.3s ease-out';
                requestAnimationFrame(function() { el.style.opacity = '1'; });
            } else {
                el.style.opacity = '1';
            }
        }

        function applyZIndex(el, data) {
            let zIndex = Math.round(10000 - data.size);
            const order = Number(data.order) || 0;
            if (order > 0) {
                // Newer images sit below older images everywhere, including in hills.
                zIndex = 100000 - order;
            }
            el.style.zIndex = zIndex;
        }

        function addImageInstance(parent, data, fade, rev, url) {
            const img = document.createElement('img');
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
            applyFade(img, fade);
            applyZIndex(img, data);
            parent.appendChild(img);
        }

        function addInstance(parent, data, fade, rev) {
            const url = imageURL(data.user, rev);
            if (!data.is_gif) {
                addImageInstance(parent, data, fade, rev, url);
                return;
            }

            const canvas = document.createElement('canvas');
            canvas.className = 'floating-image';
            canvas.style.pointerEvents = 'none';
            canvas.style.userSelect = 'none';

            const asset = getGIFAsset(parent, data.user, rev);
            function layoutGIF() {
                const aspect = asset.height > 0 ? asset.width / asset.height : 1;
                const dims = getDisplaySize(data.size, aspect);
                canvas.width = Math.max(1, Math.round(dims.w));
                canvas.height = Math.max(1, Math.round(dims.h));
                canvas.style.width = dims.w + 'px';
                canvas.style.height = dims.h + 'px';
                positionElement(canvas, data, dims);
            }
            layoutGIF();

            const ctx = canvas.getContext('2d');
            gifInstances.set(canvas, { canvas: canvas, ctx: ctx, asset: asset, data: data });
            if (!asset.ready) {
                asset.listeners.push(function(err) {
                    if (err) {
                        if (canvas.parentNode) {
                            canvas.parentNode.removeChild(canvas);
                        }
                        gifInstances.delete(canvas);
                        addImageInstance(parent, data, fade, rev, url);
                        return;
                    }
                    if (canvas.isConnected) {
                        layoutGIF();
                    }
                });
            }

            applyFade(canvas, fade);
            applyZIndex(canvas, data);
            parent.appendChild(canvas);
        }

        function clearContainer(target) {
            while (target.firstChild) {
                const child = target.firstChild;
                if (gifInstances.has(child)) {
                    gifInstances.delete(child);
                }
                target.removeChild(child);
            }
        }

        eventSource.onmessage = (event) => {
            const msg = JSON.parse(event.data);
            if (msg.type === 'load') {
                clearContainer(container);
                clearGIFAssetsFor(container);
                aspectCache.clear();
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(container, data, false, rev));
            } else if (msg.type === 'redeem') {
                addInstance(container, msg.image, true, msg.rev || '');
            } else if (msg.type === 'clear') {
                clearContainer(container);
                clearGIFAssetsFor(container);
            } else if (msg.type === 'saved-redraw') {
                clearContainer(container);
                clearGIFAssetsFor(container);
                aspectCache.clear();
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(container, data, false, rev));
            } else if (msg.type === 'preview-add') {
                addInstance(previewContainer, msg.image, true, msg.rev || '');
            } else if (msg.type === 'preview-clear') {
                clearContainer(previewContainer);
                clearGIFAssetsFor(previewContainer);
            } else if (msg.type === 'preview-load') {
                clearContainer(previewContainer);
                clearGIFAssetsFor(previewContainer);
                aspectCache.clear();
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(previewContainer, data, false, rev));
            } else if (msg.type === 'preview-redraw') {
                clearContainer(previewContainer);
                clearGIFAssetsFor(previewContainer);
                aspectCache.clear();
                const rev = msg.rev || '';
                msg.images.forEach(data => addInstance(previewContainer, data, false, rev));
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
