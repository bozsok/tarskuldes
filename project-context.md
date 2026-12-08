# Társküldés – Projektkontextus

## Cél
Könnyű, telepítés nélkül futtatható, helyi hálózati fájl-, mappa- és szövegküldő program (LocalSend-alternatíva) **PC–PC** és **Android–PC** közötti gyors adatátvitelhez, otthoni és iskolai (Eduroam / USB Wi-Fi / mobil hotspot) környezetben is.

## Architektúra
- **Backend:** Go (`go 1.27+`), szabványos `net/http` + `embed.FS` + `github.com/skip2/go-qrcode`.
- **Frontend:** Tiszta, beágyazott `HTML + CSS + JS` (`internal/server/web/`), a **Társnézet** program **Fluent Slate Mica** stílusrendszerével (`#EEF2F7` háttér, `#FFFFFF` kártyák, `#F4F7FB` belső blokkok, `#006A60` türkizzöld kiemelés, `!important` nélkül), 3 fő füllel (**Fogadás / Küldés / Beállítások** + *Beállításokból* nyitható **Napló**).
- **Kivitel:** Egyetlen önálló, telepítés nélküli `Tarskuldes.exe` fájl.
- **Alapértelmezett port:** `4000` (szükség esetén `--port` kapcsolóval módosítható, foglaltság esetén automatikusan a következő szabad portra lép).

## Fájlstruktúra
- `main.go` – Belépési pont, HTTP szerver indítása, egypéldányos Windows Mutex + `ActivationGate` Windows Event, Windows tálcaikon (`fyne.io/systray`), beágyazott WebView2 ablak és `--silent` mód.
- `internal/desktop/window_windows.go`, `internal/desktop/safe_embed_windows.go` – Natív, kezdetben rejtett Windows WebView2 ablak (`#EEF2F7` háttér, `ui-ready` szinkronizáció, `X` → elrejtés), hibavisszaadó és referenciaszámlált COM-beágyazás, teljes körű böngészős tartalék.
- `internal/autostart/autostart_windows.go` – Windows Registry alapú automatikus indítás (`HKCU\...\Run`).
- `internal/config/config.go` – Beállítások szálbiztos kezelése (`%AppData%\Tarskuldes\config.json`).
- `internal/network/network.go` – Helyi IPv4 hálózati adapterek (Wi-Fi / Ethernet / virtuális) listázása és sorrendezése.
- `internal/discovery/discovery.go` – Automatikus PC–PC UDP hálózati felderítés (33030-as port).
- `internal/storage/storage.go`, `internal/storage/shell_windows.go` – Útvonal-tisztítás (path traversal védelem), duplikátumok automatikus sorszámozása, streamelt fájlmentés, natív Windows mappaválasztó, Intéző megnyitása, egypéldányos Mutex és `ActivationGate` Windows Event.
- `internal/server/server.go`, `internal/server/p2p.go` – HTTP API, PIN/QR-token alapú és tartós eszköz-hitelesítés, PC–PC közvetlen P2P proxy/fogadás, SSE valós idejű szinkronizáció, jóváhagyási sor, streamelt feltöltés és ZIP-letöltés, napló.
- `internal/server/web/` – Beágyazott webes felület (`index.html`, `style.css`, `app.js`).
- `android/` – Natív Kotlin + Jetpack Compose Android projekt (`Tarskuldes.apk`), amely ugyanazt az UDP 33030 felderítést és HTTP `/api/p2p/*` protokollt használja.

## Fordítás
```powershell
go build -ldflags="-H=windowsgui -s -w" -o Tarskuldes.exe .
```
