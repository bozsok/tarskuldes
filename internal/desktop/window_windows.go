//go:build windows

package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	ole32                   = windows.NewLazySystemDLL("ole32.dll")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procShowWindow          = user32.NewProc("ShowWindow")
	procUpdateWindow        = user32.NewProc("UpdateWindow")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procLoadIconW           = user32.NewProc("LoadIconW")
	procLoadCursorW         = user32.NewProc("LoadCursorW")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procAllowSetForeground  = user32.NewProc("AllowSetForegroundWindow")
	procIsIconic            = user32.NewProc("IsIconic")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procCoInitializeEx      = ole32.NewProc("CoInitializeEx")
	procCoUninitialize      = ole32.NewProc("CoUninitialize")
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsClipChildren     = 0x02000000
	csHRedraw          = 0x0002
	csVRedraw          = 0x0001
	idcArrow           = 32512
	smCXScreen         = 0
	smCYScreen         = 1
	swHide             = 0
	swShow             = 5
	swRestore          = 9
	asfwAny            = 0xFFFFFFFF

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmSetFocus      = 0x0007
	wmClose         = 0x0010
	wmAppShow       = 0x8001
	wmAppQuit       = 0x8002
	wmAppShowError  = 0x8003
	wmAppReload     = 0x8004

	coinitApartmentThreaded = 0x2
	// #EEF2F7 -> COLORREF 0x00BBGGRR = 0x00F7F2EE
	canvasColorRef = 0x00F7F2EE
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
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

// HostWindow a Társküldés beágyazott WebView2 asztali ablaka.
type HostWindow struct {
	url            string
	expectedOrigin string
	title          string
	fallbackOpen   func(string)

	mu              sync.Mutex
	hwnd            uintptr
	chromium        *edge.Chromium
	uiReady         bool
	wantShowOnReady bool
	quitting        bool
	fallbackMode    bool
	loadGen         uint64
	initDone        chan struct{}
}

var (
	activeWindowMu sync.RWMutex
	activeWindow   *HostWindow
	classOnce      sync.Once
)

// NewHostWindow létrehozza és elindítja a kezdetben rejtett WebView2 ablakot egy dedikált STA szálon.
// Ha showImmediately igaz, amint a felület elküldi az "ui-ready" jelzést, az ablak villódzás nélkül megjelenik.
func NewHostWindow(localURL, title string, showImmediately bool, fallbackOpen func(string)) *HostWindow {
	w := &HostWindow{
		url:             localURL,
		expectedOrigin:  strings.TrimRight(localURL, "/"),
		title:           title,
		fallbackOpen:    fallbackOpen,
		wantShowOnReady: showImmediately,
		initDone:        make(chan struct{}),
	}

	activeWindowMu.Lock()
	activeWindow = w
	activeWindowMu.Unlock()

	go w.runSTALoop()
	<-w.initDone
	return w
}

// Show megjeleníti és előtérbe hozza az ablakot (ha WebView2 nem elérhető, böngészős tartalékot használ).
func (w *HostWindow) Show() {
	w.mu.Lock()
	fb := w.fallbackMode
	ready := w.uiReady
	hwnd := w.hwnd
	if !ready && !fb {
		w.wantShowOnReady = true
		w.armLoadTimeoutLocked()
	}
	w.mu.Unlock()

	if fb {
		if w.fallbackOpen != nil {
			w.fallbackOpen(w.url)
		}
		return
	}

	if ready && hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppShow, 0, 0)
	}
}

func (w *HostWindow) armLoadTimeoutLocked() {
	w.loadGen++
	gen := w.loadGen
	go func() {
		time.Sleep(6 * time.Second)
		w.mu.Lock()
		stuck := w.loadGen == gen && !w.uiReady && w.wantShowOnReady && !w.quitting && !w.fallbackMode
		h := w.hwnd
		w.mu.Unlock()
		if stuck && h != 0 {
			_, _, _ = procPostMessageW.Call(h, wmAppShowError, 0, 0)
		}
	}()
}

// Close végleg bezárja a beágyazott ablakot és leállítja az STA üzenetciklust.
func (w *HostWindow) Close() {
	w.mu.Lock()
	w.quitting = true
	hwnd := w.hwnd
	w.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppQuit, 0, 0)
	}
}

func (w *HostWindow) runSTALoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procCoInitializeEx.Call(0, coinitApartmentThreaded)
	defer procCoUninitialize.Call()

	// Előzetes ellenőrzés: ha nincs telepítve Evergreen WebView2 Runtime vagy nincs írható profilmappa,
	// azonnal böngészős tartalékra váltunk a WebView2 inicializálása nélkül
	if !isWebView2RuntimeInstalled() {
		w.activateFallback()
		return
	}
	dataPath := resolveWritableWebViewDataPath()
	if dataPath == "" {
		w.activateFallback()
		return
	}

	// 1. pont: háttérszín beállítása még a WebView2 inicializálása előtt (#EEF2F7)
	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "FFEEF2F7")

	hwnd, err := w.createNativeWindow()
	if err != nil {
		w.activateFallback()
		return
	}

	w.mu.Lock()
	w.hwnd = hwnd
	w.mu.Unlock()

	chromium := edge.NewChromium()
	chromium.DataPath = dataPath

	chromium.MessageCallback = func(raw string) {
		w.handleWebMessage(raw)
	}

	if err := safeEmbedChromium(chromium, hwnd, dataPath); err != nil {
		_, _, _ = procDestroyWindow.Call(hwnd)
		w.mu.Lock()
		w.hwnd = 0
		w.mu.Unlock()
		w.activateFallback()
		return
	}

	// DefaultBackgroundColor beállítása a Controller2-n is (#EEF2F7)
	if ctrl := chromium.GetController(); ctrl != nil {
		if ctrl2 := ctrl.GetICoreWebView2Controller2(); ctrl2 != nil {
			_ = ctrl2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{
				A: 255,
				R: 0xEE,
				G: 0xF2,
				B: 0xF7,
			})
		}
	}

	w.mu.Lock()
	w.chromium = chromium
	w.mu.Unlock()

	_ = chromium.Show()
	resizeChromium(hwnd, chromium)
	chromium.Navigate(w.url)

	// Kész az inicializálás, a főszál folytathatja
	w.mu.Lock()
	if w.wantShowOnReady && !w.uiReady {
		w.armLoadTimeoutLocked()
	}
	w.mu.Unlock()
	close(w.initDone)

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (w *HostWindow) activateFallback() {
	w.mu.Lock()
	w.fallbackMode = true
	shouldOpen := w.wantShowOnReady
	w.mu.Unlock()

	close(w.initDone)

	if shouldOpen && w.fallbackOpen != nil {
		w.fallbackOpen(w.url)
	}
}

func (w *HostWindow) handleWebMessage(raw string) {
	var msgObj struct {
		Type   string `json:"type"`
		Origin string `json:"origin"`
	}
	if err := json.Unmarshal([]byte(raw), &msgObj); err != nil {
		return
	}

	// Csak a tényleges helyi alkalmazáscímről fogadjuk el a jelzést
	if msgObj.Origin != "" && !strings.EqualFold(strings.TrimRight(msgObj.Origin, "/"), w.expectedOrigin) {
		return
	}

	switch msgObj.Type {
	case "ui-ready":
		w.mu.Lock()
		w.uiReady = true
		shouldShow := w.wantShowOnReady && !w.quitting
		hwnd := w.hwnd
		w.mu.Unlock()
		if shouldShow && hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmAppShow, 0, 0)
		}
	case "retry-load":
		w.mu.Lock()
		hwnd := w.hwnd
		w.mu.Unlock()
		if hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmAppReload, 0, 0)
		}
	}
}

func (w *HostWindow) createNativeWindow() (uintptr, error) {
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className, err := windows.UTF16PtrFromString("TarskuldesHostWindowClass")
	if err != nil {
		return 0, err
	}

	var regErr error
	classOnce.Do(func() {
		icon, _, _ := procLoadIconW.Call(hInstance, uintptr(1))
		cursor, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))
		bgBrush, _, _ := procCreateSolidBrush.Call(uintptr(canvasColorRef))

		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         csHRedraw | csVRedraw,
			lpfnWndProc:   syscall.NewCallback(hostWndProc),
			hInstance:     hInstance,
			hIcon:         icon,
			hIconSm:       icon,
			hCursor:       cursor,
			hbrBackground: bgBrush,
			lpszClassName: className,
		}
		atom, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			regErr = callErr
		}
	})
	if regErr != nil {
		return 0, regErr
	}

	width := int32(1180)
	height := int32(760)
	screenW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	x := (int32(screenW) - width) / 2
	y := (int32(screenH) - height) / 2
	if x < 40 {
		x = 40
	}
	if y < 40 {
		y = 40
	}

	titlePtr, err := windows.UTF16PtrFromString(w.title)
	if err != nil {
		return 0, err
	}

	// Kezdetben REJTETT ablak (nincs WS_VISIBLE)
	hwnd, _, callErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsOverlappedWindow|wsClipChildren),
		uintptr(x),
		uintptr(y),
		uintptr(width),
		uintptr(height),
		0,
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return 0, callErr
	}
	return hwnd, nil
}

func hostWndProc(hwnd uintptr, msgID uint32, wParam, lParam uintptr) uintptr {
	activeWindowMu.RLock()
	w := activeWindow
	activeWindowMu.RUnlock()

	switch msgID {
	case wmSize:
		if w != nil {
			w.mu.Lock()
			c := w.chromium
			w.mu.Unlock()
			if c != nil {
				resizeChromium(hwnd, c)
			}
		}
		return 0

	case wmSetFocus:
		if w != nil {
			w.mu.Lock()
			c := w.chromium
			w.mu.Unlock()
			if c != nil {
				c.Focus()
			}
		}
		return 0

	case wmClose:
		// Az X gomb a tálcára rejti az ablakot, nem zárja be a programot
		if w != nil {
			w.mu.Lock()
			quitting := w.quitting
			w.mu.Unlock()
			if !quitting {
				_, _, _ = procShowWindow.Call(hwnd, swHide)
				return 0
			}
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmAppShow:
		if w != nil {
			w.mu.Lock()
			c := w.chromium
			w.mu.Unlock()
			if c != nil {
				_ = c.Show()
				resizeChromium(hwnd, c)
			}
		}
		if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
			_, _, _ = procShowWindow.Call(hwnd, swRestore)
		} else {
			_, _, _ = procShowWindow.Call(hwnd, swShow)
		}
		_, _, _ = procUpdateWindow.Call(hwnd)
		_, _, _ = procAllowSetForeground.Call(uintptr(asfwAny))
		_, _, _ = procSetForegroundWindow.Call(hwnd)
		if w != nil {
			w.mu.Lock()
			c := w.chromium
			w.mu.Unlock()
			if c != nil {
				c.Focus()
			}
		}
		return 0

	case wmAppShowError:
		if w != nil {
			w.mu.Lock()
			c := w.chromium
			ready := w.uiReady
			w.mu.Unlock()
			if !ready && c != nil {
				c.NavigateToString(errorFallbackHTML(w.url))
				_ = c.Show()
				resizeChromium(hwnd, c)
				_, _, _ = procShowWindow.Call(hwnd, swShow)
				_, _, _ = procUpdateWindow.Call(hwnd)
				_, _, _ = procSetForegroundWindow.Call(hwnd)
			}
		}
		return 0

	case wmAppReload:
		if w != nil {
			w.mu.Lock()
			c := w.chromium
			w.uiReady = false
			w.wantShowOnReady = true
			w.armLoadTimeoutLocked()
			w.mu.Unlock()
			if c != nil {
				c.Navigate(w.url)
			}
		}
		return 0

	case wmAppQuit:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msgID), wParam, lParam)
	return ret
}

func errorFallbackHTML(targetURL string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="hu"><head><meta charset="UTF-8"><style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#EEF2F7;font-family:"Segoe UI",sans-serif;color:#0F172A;}
.card{background:#FFF;border:1px solid #CBD5E1;border-radius:12px;padding:24px;max-width:400px;text-align:center;}
h2{margin:0 0 8px;font-size:17px;}
p{margin:0 0 16px;font-size:13px;color:#475569;}
button{background:#006A60;color:#FFF;border:none;border-radius:8px;padding:9px 18px;font-size:13px;font-weight:600;cursor:pointer;}
button:hover{background:#00574F;}
</style></head><body><div class="card">
<h2>A felület betöltése sikertelen</h2>
<p>Nem sikerült betölteni a helyi felületet (%s).</p>
<button onclick="if(window.chrome&&window.chrome.webview){window.chrome.webview.postMessage(JSON.stringify({type:'retry-load'}))}else{window.location.href='%s'}">Újrapróbálkozás</button>
</div></body></html>`, targetURL, targetURL)
}

// isWebView2RuntimeInstalled a Microsoft hivatalos Evergreen WebView2 Runtime registry-kulcsát ellenőrzi.
func isWebView2RuntimeInstalled() bool {
	const guid = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	checks := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + guid},
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + guid},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\EdgeUpdate\Clients\` + guid},
	}
	for _, c := range checks {
		k, err := registry.OpenKey(c.root, c.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		pv, _, err := k.GetStringValue("pv")
		_ = k.Close()
		pv = strings.TrimSpace(pv)
		if err == nil && pv != "" && pv != "0.0.0.0" {
			return true
		}
	}
	return false
}

// resolveWritableWebViewDataPath garantáltan írható profil-mappát ad a WebView2 számára.
func resolveWritableWebViewDataPath() string {
	candidates := []string{}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		candidates = append(candidates, filepath.Join(cfgDir, "Tarskuldes", "WebView2"))
	}
	candidates = append(candidates, filepath.Join(os.TempDir(), "Tarskuldes-WebView2"))

	for _, dir := range candidates {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		probe := filepath.Join(dir, ".write-probe")
		if err := os.WriteFile(probe, []byte("ok"), 0o644); err == nil {
			_ = os.Remove(probe)
			return dir
		}
	}
	return ""
}
