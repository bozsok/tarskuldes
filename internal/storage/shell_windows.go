//go:build windows

package storage

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procAllowSetForeground  = user32.NewProc("AllowSetForegroundWindow")
	procEnumWindows         = user32.NewProc("EnumWindows")
	procGetClassNameW       = user32.NewProc("GetClassNameW")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procIsIconic            = user32.NewProc("IsIconic")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procSwitchToThisWindow  = user32.NewProc("SwitchToThisWindow")
	procKeybdEvent          = user32.NewProc("keybd_event")
	procFlashWindowEx       = user32.NewProc("FlashWindowEx")
	procPostMessageW        = user32.NewProc("PostMessageW")
)

const (
	asfwAny         = 0xFFFFFFFF
	swRestore       = 9
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpShowWindow   = 0x0040
	vkMenu          = 0x12
	keyEventExtKey  = 0x0001
	keyEventKeyUp   = 0x0002
	flashwStop      = 0x00000000
	wmClose         = 0x0010
)

type flashwInfo struct {
	cbSize    uint32
	hwnd      uintptr
	dwFlags   uint32
	uCount    uint32
	dwTimeout uint32
}

var (
	hwndTopMost   = ^uintptr(0) // -1
	hwndNoTopMost = ^uintptr(1) // -2
)

func hideCmdWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

func openFolderNative(dir string) error {
	_, _, _ = procAllowSetForeground.Call(uintptr(asfwAny))

	// Feljegyezzük a már nyitott Fájlkezelő ablakokat, hogy az újat biztosan felismerjük
	existing := listExplorerWindows()

	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return err
	}

	folderName := strings.ToLower(filepath.Base(dir))
	go func() {
		for i := 0; i < 10; i++ {
			time.Sleep(150 * time.Millisecond)
			if hwnd := findTargetExplorerWindow(existing, folderName); hwnd != 0 {
				bringToFront(hwnd)
				return
			}
		}
	}()

	return nil
}

func listExplorerWindows() map[uintptr]struct{} {
	res := make(map[uintptr]struct{})
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		if isExplorerWindow(hwnd) {
			res[hwnd] = struct{}{}
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return res
}

func findTargetExplorerWindow(existing map[uintptr]struct{}, folderNameLower string) uintptr {
	var newlyOpened uintptr
	var titleMatch uintptr

	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		if !isExplorerWindow(hwnd) {
			return 1
		}
		if _, wasOpen := existing[hwnd]; !wasOpen {
			newlyOpened = hwnd
			return 0
		}
		title := strings.ToLower(getWindowTitle(hwnd))
		if matchesFolderTitle(title, folderNameLower) {
			titleMatch = hwnd
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)

	if newlyOpened != 0 {
		return newlyOpened
	}
	return titleMatch
}

func isExplorerWindow(hwnd uintptr) bool {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return false
	}
	var clsBuf [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	if n == 0 {
		return false
	}
	return windows.UTF16ToString(clsBuf[:n]) == "CabinetWClass"
}

func getWindowTitle(hwnd uintptr) string {
	var titleBuf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(titleBuf[:n])
}

func matchesFolderTitle(titleLower, folderNameLower string) bool {
	if folderNameLower == "" {
		return false
	}
	if strings.Contains(titleLower, folderNameLower) {
		return true
	}
	if folderNameLower == "downloads" && strings.Contains(titleLower, "letöltések") {
		return true
	}
	return false
}

func bringToFront(hwnd uintptr) {
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procAllowSetForeground.Call(uintptr(asfwAny))

	// Rövid Alt bemeneti jel a Windows Foreground Lock feloldásához (valódi aktív fókusz)
	_, _, _ = procKeybdEvent.Call(vkMenu, 0, keyEventExtKey, 0)
	_, _, _ = procKeybdEvent.Call(vkMenu, 0, keyEventExtKey|keyEventKeyUp, 0)

	flags := uintptr(swpNoMove | swpNoSize | swpShowWindow)
	_, _, _ = procSetWindowPos.Call(hwnd, hwndTopMost, 0, 0, 0, 0, flags)
	_, _, _ = procSetWindowPos.Call(hwnd, hwndNoTopMost, 0, 0, 0, 0, flags)
	_, _, _ = procSwitchToThisWindow.Call(hwnd, 1)
	_, _, _ = procSetForegroundWindow.Call(hwnd)

	// Esetleges sárga tálcavillogás azonnali leállítása
	fi := flashwInfo{
		cbSize:  uint32(unsafe.Sizeof(flashwInfo{})),
		hwnd:    hwnd,
		dwFlags: flashwStop,
	}
	_, _, _ = procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

// OpenAppWindow önálló, címsor nélküli alkalmazásablakban (Chrome/Edge --app mód) nyitja meg a felületet.
// Ha már nyitva van a Társküldés alkalmazásablak, egyszerűen előtérbe hozza.
func OpenAppWindow(targetURL, exactTitle string) error {
	if existing := findExactTitleWindow(exactTitle); existing != 0 {
		bringToFront(existing)
		return nil
	}

	if browser := findChromiumBrowser(); browser != "" {
		cmd := exec.Command(browser, "--app="+targetURL, "--window-size=1180,760")
		return cmd.Start()
	}

	return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
}

// CloseAppWindow bezárja a pontosan exactTitle című önálló alkalmazásablakot (a többi böngészőfület nem bántja).
func CloseAppWindow(exactTitle string) {
	if hwnd := findExactTitleWindow(exactTitle); hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func findExactTitleWindow(exactTitle string) uintptr {
	var found uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		if getWindowTitle(hwnd) == exactTitle {
			found = hwnd
			return 0
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return found
}

func findChromiumBrowser() string {
	localApp := os.Getenv("LOCALAPPDATA")
	progFiles := os.Getenv("ProgramFiles")
	progFiles86 := os.Getenv("ProgramFiles(x86)")

	candidates := []string{
		filepath.Join(progFiles, "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(progFiles86, "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(localApp, "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(progFiles86, "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(progFiles, "Microsoft", "Edge", "Application", "msedge.exe"),
	}
	for _, p := range candidates {
		if p != "" {
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				return p
			}
		}
	}
	return ""
}

// AcquireSingleInstance névvel ellátott Windows Mutex segítségével biztosítja,
// hogy csak egyetlen példány fusson egyszerre.
func AcquireSingleInstance(mutexName string) (func(), bool) {
	namePtr, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return func() {}, false
	}
	h, err := windows.CreateMutex(nil, false, namePtr)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return func() {}, true
	}
	if err != nil || h == 0 {
		return func() {}, false
	}
	return func() {
		_ = windows.CloseHandle(h)
	}, false
}

// ActivationGate névvel ellátott Windows Event segítségével fogadja a második példány
// aktiválási jelzéseit. Ha a jelzés még az ablak elkészülte előtt érkezik, megőrzi
// és a kezelő bekötésekor azonnal végrehajtja.
type ActivationGate struct {
	mu      sync.Mutex
	handler func()
	pending bool
	stopEvt windows.Handle
	closed  bool
}

// NewActivationGate azonnal létrehozza a névvel ellátott Windows Eventet és elindítja a figyelőt.
func NewActivationGate(eventName string) *ActivationGate {
	g := &ActivationGate{}
	namePtr, err := windows.UTF16PtrFromString(eventName)
	if err != nil {
		return g
	}
	actEvt, err := windows.CreateEvent(nil, 0, 0, namePtr)
	if err != nil || actEvt == 0 {
		return g
	}
	stopEvt, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil || stopEvt == 0 {
		_ = windows.CloseHandle(actEvt)
		return g
	}
	g.stopEvt = stopEvt

	go func() {
		defer windows.CloseHandle(actEvt)
		defer windows.CloseHandle(stopEvt)
		handles := []windows.Handle{actEvt, stopEvt}
		for {
			res, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil || res == windows.WAIT_OBJECT_0+1 {
				return
			}
			if res == windows.WAIT_OBJECT_0 {
				g.mu.Lock()
				fn := g.handler
				if fn == nil {
					g.pending = true
				}
				g.mu.Unlock()
				if fn != nil {
					fn()
				}
			}
		}
	}()

	return g
}

// SetHandler beköti az aktiválási függvényt; ha korábban már érkezett jelzés, azonnal meghívja.
func (g *ActivationGate) SetHandler(onActivate func()) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.handler = onActivate
	fireNow := g.pending && onActivate != nil
	if fireNow {
		g.pending = false
	}
	g.mu.Unlock()

	if fireNow {
		onActivate()
	}
}

// Close leállítja az eseményfigyelőt.
func (g *ActivationGate) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.closed || g.stopEvt == 0 {
		g.mu.Unlock()
		return
	}
	g.closed = true
	evt := g.stopEvt
	g.mu.Unlock()
	_ = windows.SetEvent(evt)
}

// SignalActivation jelzi a már futó példánynak a névvel ellátott Windows Eventen keresztül,
// hogy hozza előtérbe az ablakát. Rövid újrapróbálkozással kezeli a szinte egyidejű indítást.
func SignalActivation(eventName string) bool {
	namePtr, err := windows.UTF16PtrFromString(eventName)
	if err != nil {
		return false
	}
	for i := 0; i < 10; i++ {
		h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, namePtr)
		if err == nil && h != 0 {
			setErr := windows.SetEvent(h)
			_ = windows.CloseHandle(h)
			return setErr == nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}
