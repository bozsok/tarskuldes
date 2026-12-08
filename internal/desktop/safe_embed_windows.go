//go:build windows

package desktop

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	wmNull          = 0x0000
	comSOK          = uintptr(0x00000000)
	comENoInterface = uintptr(0x80004002)
	comEPointer     = uintptr(0x80004003)
)

var (
	iidIUnknown = windows.GUID{
		Data1: 0x00000000,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	iidEnvCompletedHandler = windows.GUID{
		Data1: 0x4E8A3389,
		Data2: 0xC9D8,
		Data3: 0x4BD2,
		Data4: [8]byte{0xB6, 0xB5, 0x12, 0x4F, 0xEE, 0x6C, 0xC1, 0x4D},
	}
	iidCtrlCompletedHandler = windows.GUID{
		Data1: 0x6C4819F3,
		Data2: 0xC9B7,
		Data3: 0x4260,
		Data4: [8]byte{0x81, 0x27, 0xC9, 0xF5, 0xBD, 0xE7, 0xF6, 0x8C},
	}

	liveComHandlersMu sync.Mutex
	liveComHandlers   = make(map[uintptr]any)
)

var procGetClientRect = user32.NewProc("GetClientRect")

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type comEnvVtbl struct {
	QueryInterface               uintptr
	AddRef                       uintptr
	Release                      uintptr
	CreateCoreWebView2Controller uintptr
}

type comEnv struct {
	vtbl *comEnvVtbl
}

type comCtrlVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	GetIsVisible   uintptr
	PutIsVisible   uintptr
	GetBounds      uintptr
	PutBounds      uintptr
}

type comCtrl struct {
	vtbl *comCtrlVtbl
}

type comHandlerVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	Invoke         uintptr
}

type safeEmbedState struct {
	hwnd        uintptr
	chromium    *edge.Chromium
	ctrlHandler *safeCtrlHandler

	done atomic.Bool
	mu   sync.Mutex
	err  error
}

func (s *safeEmbedState) finish(err error) {
	s.mu.Lock()
	if s.done.Load() {
		s.mu.Unlock()
		return
	}
	s.err = err
	s.done.Store(true)
	hwnd := s.hwnd
	s.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)
	}
}

type comHandlerHeader struct {
	vtbl   *comHandlerVtbl
	iid    windows.GUID
	refs   atomic.Int32
	pinner runtime.Pinner
	self   uintptr
}

func (h *comHandlerHeader) pin(owner any) {
	h.refs.Store(1)
	h.self = uintptr(unsafe.Pointer(h))
	h.pinner.Pin(owner)
	liveComHandlersMu.Lock()
	liveComHandlers[h.self] = owner
	liveComHandlersMu.Unlock()
}

func (h *comHandlerHeader) addRef() uintptr {
	return uintptr(h.refs.Add(1))
}

func (h *comHandlerHeader) release() uintptr {
	n := h.refs.Add(-1)
	if n == 0 {
		liveComHandlersMu.Lock()
		delete(liveComHandlers, h.self)
		liveComHandlersMu.Unlock()
		h.pinner.Unpin()
		return 0
	}
	if n < 0 {
		return 0
	}
	return uintptr(n)
}

func (h *comHandlerHeader) queryInterface(riid *windows.GUID, ppvObject *uintptr) uintptr {
	if ppvObject == nil {
		return comEPointer
	}
	*ppvObject = 0
	if riid == nil {
		return comENoInterface
	}
	if *riid == iidIUnknown || *riid == h.iid {
		*ppvObject = uintptr(unsafe.Pointer(h))
		h.addRef()
		return comSOK
	}
	return comENoInterface
}

type safeEnvHandler struct {
	comHandlerHeader
	state *safeEmbedState
}

type safeCtrlHandler struct {
	comHandlerHeader
	state *safeEmbedState
}

var (
	safeHandlerVtblOnce sync.Once
	safeEnvVtbl         comHandlerVtbl
	safeCtrlVtbl        comHandlerVtbl
)

func initSafeHandlerVtbls() {
	safeHandlerVtblOnce.Do(func() {
		qi := syscall.NewCallback(func(this *comHandlerHeader, riid *windows.GUID, ppvObject *uintptr) uintptr {
			if this == nil {
				if ppvObject != nil {
					*ppvObject = 0
				}
				return comEPointer
			}
			return this.queryInterface(riid, ppvObject)
		})
		addRef := syscall.NewCallback(func(this *comHandlerHeader) uintptr {
			if this == nil {
				return 0
			}
			return this.addRef()
		})
		release := syscall.NewCallback(func(this *comHandlerHeader) uintptr {
			if this == nil {
				return 0
			}
			return this.release()
		})

		envInvoke := syscall.NewCallback(func(this *safeEnvHandler, res uintptr, env *comEnv) uintptr {
			if this == nil || this.state == nil || this.state.done.Load() {
				return 0
			}
			if int32(res) < 0 || env == nil {
				this.state.finish(fmt.Errorf("WebView2 környezet létrehozása sikertelen (HRESULT 0x%08x)", uint32(res)))
				return 0
			}
			_, _, _ = syscall.SyscallN(env.vtbl.AddRef, uintptr(unsafe.Pointer(env)))
			hr, _, _ := syscall.SyscallN(
				env.vtbl.CreateCoreWebView2Controller,
				uintptr(unsafe.Pointer(env)),
				this.state.hwnd,
				uintptr(unsafe.Pointer(this.state.ctrlHandler)),
			)
			if int32(hr) < 0 {
				_, _, _ = syscall.SyscallN(env.vtbl.Release, uintptr(unsafe.Pointer(env)))
				this.state.finish(fmt.Errorf("WebView2 vezérlő indítása sikertelen (HRESULT 0x%08x)", uint32(hr)))
			}
			return 0
		})

		ctrlInvoke := syscall.NewCallback(func(this *safeCtrlHandler, res uintptr, ctrl *edge.ICoreWebView2Controller) uintptr {
			if this == nil || this.state == nil || this.state.done.Load() {
				return 0
			}
			if int32(res) < 0 || ctrl == nil {
				this.state.finish(fmt.Errorf("WebView2 vezérlő létrehozása sikertelen (HRESULT 0x%08x)", uint32(res)))
				return 0
			}
			this.state.chromium.CreateCoreWebView2ControllerCompleted(res, ctrl)
			this.state.finish(nil)
			return 0
		})

		safeEnvVtbl = comHandlerVtbl{
			QueryInterface: qi,
			AddRef:         addRef,
			Release:        release,
			Invoke:         envInvoke,
		}
		safeCtrlVtbl = comHandlerVtbl{
			QueryInterface: qi,
			AddRef:         addRef,
			Release:        release,
			Invoke:         ctrlInvoke,
		}
	})
}

// safeEmbedChromium biztonságosan inicializálja a WebView2 vezérlőt:
// aszinkron COM-hibák esetén nem állítja le log.Fatalf-fal a folyamatot,
// hanem hibával tér vissza, így a böngészős tartalék megbízhatóan átveheti a megjelenítést.
func safeEmbedChromium(chromium *edge.Chromium, hwnd uintptr, dataPath string) error {
	if dataPath == "" {
		return fmt.Errorf("nincs írható WebView2 profilmappa")
	}
	if _, err := webviewloader.GetInstalledVersion(); err != nil {
		return fmt.Errorf("WebView2 Runtime nem elérhető: %w", err)
	}

	dataPathPtr, err := windows.UTF16PtrFromString(dataPath)
	if err != nil {
		return err
	}

	initSafeHandlerVtbls()

	state := &safeEmbedState{
		hwnd:     hwnd,
		chromium: chromium,
	}
	ctrlHandler := &safeCtrlHandler{
		comHandlerHeader: comHandlerHeader{
			vtbl: &safeCtrlVtbl,
			iid:  iidCtrlCompletedHandler,
		},
		state: state,
	}
	ctrlHandler.pin(ctrlHandler)
	defer ctrlHandler.release()
	state.ctrlHandler = ctrlHandler

	envHandler := &safeEnvHandler{
		comHandlerHeader: comHandlerHeader{
			vtbl: &safeEnvVtbl,
			iid:  iidEnvCompletedHandler,
		},
		state: state,
	}
	envHandler.pin(envHandler)
	defer envHandler.release()

	hr, err := webviewloader.CreateCoreWebView2EnvironmentWithOptions(
		nil,
		dataPathPtr,
		0,
		uintptr(unsafe.Pointer(envHandler)),
	)
	if err != nil {
		return fmt.Errorf("WebView2Loader hívás sikertelen: %w", err)
	}
	if int32(hr) < 0 {
		return fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions hiba (HRESULT 0x%08x)", uint32(hr))
	}

	// Biztonsági időkorlát arra az esetre, ha sérült runtime miatt a COM callback sosem érkezne meg
	timer := time.AfterFunc(10*time.Second, func() {
		state.finish(fmt.Errorf("WebView2 inicializálási időkorlát lejárt"))
	})
	defer timer.Stop()

	var m msg
	for !state.done.Load() {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			state.finish(fmt.Errorf("ablak üzenetciklusa megszakadt inicializálás közben"))
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	state.mu.Lock()
	initErr := state.err
	state.mu.Unlock()
	if initErr != nil {
		return initErr
	}

	if chromium.GetController() == nil {
		return fmt.Errorf("WebView2 vezérlő nem jött létre")
	}

	chromium.Init("window.external={invoke:s=>window.chrome.webview.postMessage(s)}")
	return nil
}

// resizeChromium a natív ablak aktuális ügyfélterületéhez igazítja a WebView2 vezérlő méretét.
func resizeChromium(hwnd uintptr, chromium *edge.Chromium) {
	if hwnd == 0 || chromium == nil {
		return
	}
	ctrl := chromium.GetController()
	if ctrl == nil {
		return
	}
	var r winRect
	_, _, _ = procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	c := (*comCtrl)(unsafe.Pointer(ctrl))
	_, _, _ = syscall.SyscallN(
		c.vtbl.PutBounds,
		uintptr(unsafe.Pointer(c)),
		uintptr(unsafe.Pointer(&r)),
	)
}
