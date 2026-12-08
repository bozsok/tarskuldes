package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"fyne.io/systray"

	"tarskuldes/internal/config"
	"tarskuldes/internal/desktop"
	"tarskuldes/internal/server"
	"tarskuldes/internal/storage"
)

//go:embed assets/tarskuldes.ico
var trayIconActiveBytes []byte

//go:embed assets/tarskuldes-idle.ico
var trayIconIdleBytes []byte

func main() {
	portFlag := flag.Int("port", 4000, "A helyi szerver portja (alapértelmezett: 4000)")
	noBrowser := flag.Bool("no-browser", false, "Ne nyissa meg automatikusan az ablakot")
	silent := flag.Bool("silent", false, "Csendes indítás a tálcán, ablakmegnyitás nélkül")
	flag.Parse()

	mutexName := fmt.Sprintf(`Local\Tarskuldes_SingleInstance_%d`, *portFlag)
	eventName := fmt.Sprintf(`Local\Tarskuldes_Activate_%d`, *portFlag)
	releaseInstance, alreadyRunning := storage.AcquireSingleInstance(mutexName)
	if alreadyRunning {
		if !*noBrowser && !*silent {
			if !storage.SignalActivation(eventName) {
				activateRunningInstance(*portFlag)
			}
		}
		return
	}
	defer releaseInstance()

	activationGate := storage.NewActivationGate(eventName)
	defer activationGate.Close()

	cfg := config.NewManager(*portFlag)

	listener, actualPort, err := listenWithFallback(*portFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Nem sikerült elindítani a szervert: %v\n", err)
		os.Exit(1)
	}

	srv, err := server.New(cfg, actualPort)
	if err != nil {
		_ = listener.Close()
		fmt.Fprintf(os.Stderr, "Szerver inicializálási hiba: %v\n", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 30 * time.Second,
	}

	localURL := fmt.Sprintf("http://localhost:%d", actualPort)

	go func() {
		if err := httpServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "Szerver hiba: %v\n", err)
		}
	}()

	// Saját, kezdetben rejtett WebView2 ablak (fallback böngészővel, ha WebView2 nem elérhető)
	showOnStart := !*noBrowser && !*silent
	hostWin := desktop.NewHostWindow(localURL, "Társküldés", showOnStart, func(u string) {
		_ = storage.OpenAppWindow(u, "Társküldés")
	})
	srv.SetShowWindowCallback(hostWin.Show)
	activationGate.SetHandler(hostWin.Show)

	// OS jelzés (Ctrl+C / SIGTERM) figyelése tiszta leállításhoz
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		systray.Quit()
	}()

	onReady := func() {
		systray.SetIcon(trayIconIdleBytes)
		systray.SetTitle("Társküldés")
		systray.SetTooltip(fmt.Sprintf("Társküldés v%s – Várakozás kapcsolatra (%d-es port)", server.AppVersion, actualPort))

		srv.SetConnectionCallback(func(active bool, count int) {
			if active {
				systray.SetIcon(trayIconActiveBytes)
				systray.SetTooltip(fmt.Sprintf("Társküldés v%s – Aktív kapcsolat (%d eszköz)", server.AppVersion, count))
			} else {
				systray.SetIcon(trayIconIdleBytes)
				systray.SetTooltip(fmt.Sprintf("Társküldés v%s – Várakozás kapcsolatra (%d-es port)", server.AppVersion, actualPort))
			}
		})

		mOpen := systray.AddMenuItem("Társküldés megnyitása", "A Társküldés ablakának megnyitása")
		mFolder := systray.AddMenuItem("Mentési mappa megnyitása", "A beérkezett fájlok mappájának megnyitása")
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("Kilépés", "A Társküldés leállítása")

		go func() {
			for {
				select {
				case <-mOpen.ClickedCh:
					hostWin.Show()
				case <-mFolder.ClickedCh:
					_ = storage.OpenInExplorer(cfg.Get().SaveDir)
				case <-mQuit.ClickedCh:
					hostWin.Close()
					srv.BroadcastShutdown()
					storage.CloseAppWindow("Társküldés")
					srv.Cleanup()
					_ = httpServer.Close()
					systray.Quit()
					return
				}
			}
		}()
	}

	onExit := func() {
		hostWin.Close()
		srv.BroadcastShutdown()
		storage.CloseAppWindow("Társküldés")
		srv.Cleanup()
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
		_ = httpServer.Close()
	}

	systray.Run(onReady, onExit)
}

func activateRunningInstance(port int) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/api/window/show", port), "application/json", nil)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return
		}
	}
	_ = storage.OpenAppWindow(fmt.Sprintf("http://localhost:%d", port), "Társküldés")
}

func listenWithFallback(preferred int) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", preferred))
	if err == nil {
		return ln, preferred, nil
	}
	for p := preferred + 1; p <= preferred+20; p++ {
		ln, err = net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", p))
		if err == nil {
			return ln, p, nil
		}
	}
	return nil, 0, err
}
