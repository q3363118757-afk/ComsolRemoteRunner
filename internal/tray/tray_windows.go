//go:build windows

package tray

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmApp            = 0x8000
	wmTrayCallback   = wmApp + 1
	wmDestroy        = 0x0002
	wmCommand        = 0x0111
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	nimAdd           = 0x00000000
	nimModify        = 0x00000001
	nimDelete        = 0x00000002
	nifMessage       = 0x00000001
	nifIcon          = 0x00000002
	nifTip           = 0x00000004
	nifInfo          = 0x00000010
	niifInfo         = 0x00000001
	tpmBottomAlign   = 0x0020
	tpmLeftAlign     = 0x0000
	tpmRightButton   = 0x0002
	mfString         = 0x00000000
	mfSeparator      = 0x00000800
	idiApplication   = 32512
	menuShowID       = 1001
	menuQuitID       = 1002
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	shell32                 = windows.NewLazySystemDLL("shell32.dll")
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procLoadIconW           = user32.NewProc("LoadIconW")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     uintptr
}

// Manager runs a lightweight pure-Go Win32 system tray icon and native desktop notification host.
type Manager struct {
	mu      sync.Mutex
	hwnd    uintptr
	hIcon   uintptr
	onShow  func()
	onQuit  func()
	started bool
}

var (
	globalMu   sync.RWMutex
	globalTray *Manager
)

// Start launches the Win32 message-only tray window on its own locked OS thread.
func Start(tooltip string, onShow, onQuit func()) *Manager {
	m := &Manager{
		onShow: onShow,
		onQuit: onQuit,
	}
	globalMu.Lock()
	globalTray = m
	globalMu.Unlock()

	ready := make(chan struct{})
	go m.runLoop(tooltip, ready)
	<-ready
	return m
}

func (m *Manager) runLoop(tooltip string, ready chan struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	// Try loading embedded app icon (resource ID 3 is Wails default), fallback to standard IDI_APPLICATION
	hIcon, _, _ := procLoadIconW.Call(hInst, uintptr(3))
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, uintptr(idiApplication))
	}

	className, _ := syscall.UTF16PtrFromString("ComsolRemoteRunnerTrayClass")
	wndProc := syscall.NewCallback(trayWndProc)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   wndProc,
		hInstance:     hInst,
		hIcon:         hIcon,
		lpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)

	m.mu.Lock()
	m.hwnd = hwnd
	m.hIcon = hIcon
	m.started = hwnd != 0
	m.mu.Unlock()

	if hwnd != 0 {
		var nid notifyIconDataW
		nid.cbSize = uint32(unsafe.Sizeof(nid))
		nid.hWnd = hwnd
		nid.uID = 1
		nid.uFlags = nifMessage | nifIcon | nifTip
		nid.uCallbackMessage = wmTrayCallback
		nid.hIcon = hIcon
		copyUTF16(nid.szTip[:], tooltip)
		procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}

	close(ready)

	if hwnd == 0 {
		return
	}

	var message msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&message)))
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

// Notify displays a native Windows desktop balloon/toast notification via the tray icon.
func (m *Manager) Notify(title, message string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	hwnd := m.hwnd
	hIcon := m.hIcon
	m.mu.Unlock()
	if hwnd == 0 {
		return
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifInfo | nifIcon
	nid.hIcon = hIcon
	nid.dwInfoFlags = niifInfo
	copyUTF16(nid.szInfoTitle[:], title)
	copyUTF16(nid.szInfo[:], message)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// Stop removes the system tray icon and exits the tray message loop.
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	hwnd := m.hwnd
	m.hwnd = 0
	m.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}
}

func trayWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmTrayCallback:
		switch uint32(lParam) {
		case wmLButtonUp, wmLButtonDblClk:
			globalMu.RLock()
			t := globalTray
			globalMu.RUnlock()
			if t != nil && t.onShow != nil {
				go t.onShow()
			}
		case wmRButtonUp:
			showContextMenu(hwnd)
		}
		return 0
	case wmCommand:
		cmdID := uint32(wParam) & 0xFFFF
		globalMu.RLock()
		t := globalTray
		globalMu.RUnlock()
		if t != nil {
			switch cmdID {
			case menuShowID:
				if t.onShow != nil {
					go t.onShow()
				}
			case menuQuitID:
				if t.onQuit != nil {
					go t.onQuit()
				}
			}
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	showTxt, _ := syscall.UTF16PtrFromString("打开 ComsolRemoteRunner")
	quitTxt, _ := syscall.UTF16PtrFromString("退出程序")
	procAppendMenuW.Call(menu, mfString, menuShowID, uintptr(unsafe.Pointer(showTxt)))
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	procAppendMenuW.Call(menu, mfString, menuQuitID, uintptr(unsafe.Pointer(quitTxt)))

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	procTrackPopupMenu.Call(menu, tpmLeftAlign|tpmBottomAlign|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
}

func copyUTF16(dst []uint16, s string) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	maxLen := len(dst) - 1
	if len(u) > maxLen {
		u = u[:maxLen]
	}
	copy(dst, u)
	dst[len(u)] = 0
}
