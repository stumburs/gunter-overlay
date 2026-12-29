//go:build windows

package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1
	iconResourceVersion     = 0x00030000
	gwOwner                 = 4
)

var (
	ole32  = syscall.NewLazyDLL("ole32.dll")
	user32 = syscall.NewLazyDLL("user32.dll")

	procCoInitializeEx           = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance         = ole32.NewProc("CoCreateInstance")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsWindow                 = user32.NewProc("IsWindow")
	procGetWindow                = user32.NewProc("GetWindow")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
)

var (
	clsidTaskbarList = windows.GUID{
		Data1: 0x56FDF344,
		Data2: 0xFD6D,
		Data3: 0x11D0,
		Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90},
	}
	iidTaskbarList3 = windows.GUID{
		Data1: 0xEA1AFB91,
		Data2: 0x9E28,
		Data3: 0x4B86,
		Data4: [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF},
	}
)

var (
	taskbarMu     sync.Mutex
	taskbarObject uintptr
	comInitOnce   sync.Once
	taskbarHwnd   uintptr
	taskbarIcons  [3]uintptr
)

type windowSearch struct {
	pid       uint32
	preferred uintptr
	fallback  uintptr
}

var pendingWindowSearch windowSearch

var enumWindowsCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	search := &pendingWindowSearch

	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != search.pid {
		return 1
	}

	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		return 1
	}
	if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
		return 1
	}

	if windowTitle(hwnd) == "Gunter Overlay" {
		search.preferred = hwnd
		return 0
	}
	if search.fallback == 0 {
		search.fallback = hwnd
	}
	return 1
})

func windowTitle(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func comCall(obj uintptr, method uintptr, args ...uintptr) uintptr {
	// obj is the COM interface pointer; at that address is the vtable pointer.
	interfacePtr := *(*unsafe.Pointer)(unsafe.Pointer(&obj))
	vtablePtr := *(*unsafe.Pointer)(interfacePtr)
	fn := *(*uintptr)(unsafe.Add(vtablePtr, method*unsafe.Sizeof(uintptr(0))))
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, obj)
	callArgs = append(callArgs, args...)
	r, _, _ := syscall.SyscallN(fn, callArgs...)
	return r
}

func hresultFailed(hr uintptr) bool {
	return int32(uint32(hr)) < 0
}

func ensureTaskbarObject() bool {
	if taskbarObject != 0 {
		return true
	}

	comInitOnce.Do(func() {
		procCoInitializeEx.Call(0, coinitApartmentThreaded)
	})

	var obj uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidTaskbarList)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidTaskbarList3)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if hresultFailed(hr) || obj == 0 {
		return false
	}

	if hr = comCall(obj, 3); hresultFailed(hr) { // ITaskbarList::HrInit
		comCall(obj, 2) // IUnknown::Release
		return false
	}
	taskbarObject = obj
	return true
}

func findAppWindow() uintptr {
	if taskbarHwnd != 0 {
		if ok, _, _ := procIsWindow.Call(taskbarHwnd); ok != 0 {
			return taskbarHwnd
		}
		taskbarHwnd = 0
	}

	pendingWindowSearch = windowSearch{pid: uint32(os.Getpid())}
	procEnumWindows.Call(enumWindowsCallback, 0)
	if pendingWindowSearch.preferred != 0 {
		taskbarHwnd = pendingWindowSearch.preferred
	} else {
		taskbarHwnd = pendingWindowSearch.fallback
	}
	return taskbarHwnd
}

func taskbarBadgeIcon(level statusLevel) uintptr {
	if level < statusRed || level > statusGreen {
		level = statusRed
	}
	if taskbarIcons[level] != 0 {
		return taskbarIcons[level]
	}

	data, err := badgePNG(statusColors[level])
	if err != nil || len(data) == 0 {
		return 0
	}

	icon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)),
		1,
		iconResourceVersion,
		0,
		0,
		0,
	)
	if icon == 0 {
		return 0
	}
	taskbarIcons[level] = icon
	return icon
}

func badgePNG(fill color.NRGBA) ([]byte, error) {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx := float64(size-1) / 2
	cy := float64(size-1) / 2

	drawCircle := func(radius float64, c color.NRGBA) {
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				dx := float64(x) - cx
				dy := float64(y) - cy
				dist := math.Hypot(dx, dy)
				if dist > radius {
					continue
				}
				coverage := 1.0
				if dist > radius-1 {
					coverage = radius - dist
				}
				a := uint8(math.Round(float64(c.A) * coverage))
				// Source-over blend onto the existing pixel.
				dst := img.NRGBAAt(x, y)
				sa := float64(a) / 255
				da := float64(dst.A) / 255
				outA := sa + da*(1-sa)
				if outA == 0 {
					continue
				}
				blend := func(src, dst uint8) uint8 {
					v := (float64(src)*sa + float64(dst)*da*(1-sa)) / outA
					if v > 255 {
						v = 255
					}
					return uint8(math.Round(v))
				}
				img.SetNRGBA(x, y, color.NRGBA{
					R: blend(c.R, dst.R),
					G: blend(c.G, dst.G),
					B: blend(c.B, dst.B),
					A: uint8(math.Round(outA * 255)),
				})
			}
		}
	}

	drawCircle(14, color.NRGBA{R: 0x20, G: 0x20, B: 0x20, A: 0xFF})
	drawCircle(11.5, fill)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func setTaskbarBadge(level statusLevel) {
	taskbarMu.Lock()
	defer taskbarMu.Unlock()

	if !ensureTaskbarObject() {
		return
	}
	hwnd := findAppWindow()
	if hwnd == 0 {
		return
	}
	icon := taskbarBadgeIcon(level)
	if icon == 0 {
		return
	}

	desc, err := syscall.UTF16PtrFromString(statusBadgeDescription(level))
	if err != nil {
		return
	}
	// ITaskbarList3::SetOverlayIcon (vtable index 18)
	comCall(taskbarObject, 18, hwnd, icon, uintptr(unsafe.Pointer(desc)))
}
