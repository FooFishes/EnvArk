//go:build windows

package session

import (
	"context"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Supported is true: Windows reports lock, unlock and log-off.
const Supported = true

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procUnregisterClassW     = user32.NewProc("UnregisterClassW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procWTSRegisterSession   = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procWTSUnRegisterSession = wtsapi32.NewProc("WTSUnRegisterSessionNotification")
)

const (
	wmDestroy            = 0x0002
	wmClose              = 0x0010
	wmQueryEndSession    = 0x0011
	wmEndSession         = 0x0016
	wmWTSSessionChange   = 0x02B1
	wtsConsoleDisconnect = 0x2
	wtsRemoteDisconnect  = 0x4
	wtsSessionLogoff     = 0x6
	wtsSessionLock       = 0x7
	wtsSessionUnlock     = 0x8
	notifyForThisSession = 0
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type msg struct {
	Hwnd    windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
	Private uint32
}

// Watch calls fn for each session event until ctx is done. fn runs on the
// window's thread: an Ending event is handled before Windows ends the
// session, so fn must finish quickly.
func Watch(ctx context.Context, fn func(Event)) error {
	errc := make(chan error, 1)
	hwndc := make(chan windows.HWND, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		errc <- loop(fn, hwndc)
	}()
	select {
	case err := <-errc:
		return err
	case hwnd := <-hwndc:
		select {
		case <-ctx.Done():
			procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
			return <-errc
		case err := <-errc:
			return err
		}
	}
}

// loop creates a hidden window, registers it for session notifications and
// pumps its messages. A top-level window, rather than a message-only one,
// also receives the log-off broadcast.
func loop(fn func(Event), hwndc chan<- windows.HWND) error {
	var inst windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &inst); err != nil {
		return err
	}
	className, _ := windows.UTF16PtrFromString(fmt.Sprintf("EnvArkSessionWatcher%d", windows.GetCurrentProcessId()))
	proc := windows.NewCallback(func(hwnd windows.HWND, m uint32, wparam, lparam uintptr) uintptr {
		switch m {
		case wmWTSSessionChange:
			switch wparam {
			case wtsSessionLock, wtsConsoleDisconnect, wtsRemoteDisconnect:
				fn(Locked)
			case wtsSessionUnlock:
				fn(Unlocked)
			case wtsSessionLogoff:
				fn(Ending)
			}
			return 0
		case wmQueryEndSession:
			fn(Ending)
			return 1 // let the session end
		case wmEndSession:
			if wparam != 0 {
				fn(Ending)
			}
			return 0
		case wmClose:
			procDestroyWindow.Call(uintptr(hwnd))
			return 0
		case wmDestroy:
			procWTSUnRegisterSession.Call(uintptr(hwnd))
			procPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(m), wparam, lparam)
		return r
	})
	wc := wndClassEx{WndProc: proc, Instance: inst, ClassName: className}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %w", err)
	}
	defer procUnregisterClassW.Call(uintptr(unsafe.Pointer(className)), uintptr(inst))

	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx: %w", err)
	}
	if r, _, err := procWTSRegisterSession.Call(hwnd, notifyForThisSession); r == 0 {
		procDestroyWindow.Call(hwnd)
		return fmt.Errorf("WTSRegisterSessionNotification: %w", err)
	}
	hwndc <- windows.HWND(hwnd)

	var m msg
	for {
		r, _, err := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(r) {
		case -1:
			return fmt.Errorf("GetMessage: %w", err)
		case 0:
			return nil // WM_QUIT
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
