# Társküldés

Könnyű, telepítés nélkül futtatható, helyi hálózati fájl-, mappa- és szövegküldő alkalmazás **PC–PC** és **Android–PC** közötti gyors adatátvitelhez. Nem használ külső szervert vagy felhőt — minden adat közvetlenül a helyi Wi-Fi vagy vezetékes hálózaton keresztül utazik.

## Főbb funkciók
- **Telepítés nélküli működés:** egyetlen önálló `Tarskuldes.exe` fájl a számítógépeken; Androidon kizárólag böngésző szükséges.
- **Automatikus PC–PC egymásra találás:** ha mindkét PC-n elindítod a `Tarskuldes.exe`-t, UDP-felderítéssel (33030-as port) automatikusan látják egymást, és közvetlenül, IP-cím és PIN-kód nélkül küldhetsz fájlokat, mappákat és szövegeket.
- **Kétirányú fájl- és mappaküldés:** húzd és ejtsd (*drag and drop*) támogatás, több fájl és teljes mappaszerkezet streamelt átvitele valós idejű folyamatjelzővel (%, MB/s) mind a küldő, mind a fogadó gépen (automatikus *Fogadás* fülre váltással és a frissen beérkezett fájlok vizuális kiemelésével).
- **ZIP-letöltés:** több megosztott fájl egyetlen kattintással letölthető `.zip` csomagban.
- **Szöveg- és linkküldés:** gyors, kétirányú vágólap-megosztás egykattintásos másolással.
- **Tartós eszköz-társítás, becenevek (alias) és parancsikon (PWA):** QR-kódos vagy PIN-kódos első belépés után a program 180 napra megjegyzi az eszközt; minden telefon, tablet és felismert PC szabadon átnevezhető saját becenévre (tartósan megőrizve).
- **Hálózati adapter választó:** otthoni Wi-Fi, iskolai Eduroam (USB-s Wi-Fi adapter) és mobil hotspot környezetben is könnyű váltás az IP-címek között.
- **Gyors mentés (*Quick Save*) vagy jóváhagyás:** választható automatikus mentés vagy küldés előtti elfogadás.
- **Mentési mappa és duplikátumvédelem:** alapértelmezetten a Windows `Letöltések` mappája (natív tallózóval módosítható); azonos fájlnév esetén automatikus sorszámozás (`fájl (1).pdf`).
- **Tálcán futás és Windows-zal indítás:** Fekete konzolablak nélkül, az óra melletti dinamikus (szürke/zöld) tálcaikonnal fut a háttérben; a *Beállítások* fülön opcionálisan bekapcsolható az automatikus indulás a Windows-zal (tálcára minimalizálva).
- **Dedikált modal ablakok és natív mappaválasztás:** PC-n a mappaküldés natív Windows mappaválasztóval és saját Társnézet-stílusú megerősítő modal ablakkal történik, a böngésző szabványos felugró figyelmeztetése nélkül.
- **Munkamenet-napló:** valós idejű eseménylista és `.log` exportálás a *Beállítások* fülről megnyitva.

## Használat
1. Indítsd el a `Tarskuldes.exe` fájlt a számítógépen (alapértelmezett port: `4000`). A program megjelenik a tálcán (óra mellett), és saját, beágyazott WebView2 ablakban nyitja meg a felületet (`http://localhost:4000`; WebView2 Runtime hiánya vagy inicializálási hiba esetén automatikusan böngészős alkalmazásablakra vált).
2. **Android–PC kapcsolat (natív app, QR-kód nélkül):** Telepítsd a telefonra a `Tarskuldes.apk` alkalmazást. Megnyitás után a telefon és a PC-k automatikusan megtalálják egymást a helyi Wi-Fi hálózaton, és két irányban (akár az Android *Megosztás → Társküldés* menüből is) küldhetsz fájlokat, mappákat és szövegeket.
3. **Android–PC kapcsolat (telepítés nélkül, böngészőből):** A **Küldés** fül jobb oldalán válaszd ki a megfelelő hálózati adaptert, majd olvasd be a QR-kódot a telefonod kamerájával. Android Chrome-ban a menü *Telepítés és parancsikon → Parancsikon létrehozása* pontjával saját ikont tehetsz ki a kezdőképernyőre a későbbi, egykattintásos belépéshez.
4. **PC–PC kapcsolat:** Indítsd el a `Tarskuldes.exe` fájlt mindkét számítógépen. Pár másodpercen belül automatikusan megjelennek egymásnál a **Küldés** fül tetején lévő *Cél eszköz* sávban — válaszd ki a másik gépet, és közvetlenül, IP-cím és PIN-kód nélkül küldhetsz fájlokat, mappákat vagy szövegeket.
5. **Háttérfutás és kilépés:** Az ablak bezárásakor (`X`) a Társküldés elrejti az ablakot és tovább fut a tálcán; a tálcamenü *Társküldés megnyitása* pontja vagy az asztali ikon újbóli elindítása azonnal, villódzás nélkül ugyanazt az ablakot hozza előre. Teljes leállításhoz kattints jobb gombbal a tálcaikonra, és válaszd a **Kilépés** menüpontot.

## Parancssori kapcsolók
- `--port 4000` – egyedi port megadása (foglaltság esetén automatikusan a következő szabad portra lép).
- `--silent` vagy `--no-browser` – csendes indítás a tálcán, böngészőnyitás nélkül.

## Hibaelhárítás – Windows Tűzfal
Ha a telefon vagy a másik számítógép látja a gépet a listában, de küldéskor időtúllépéssel (*„A célgép nem érhető el … after 8000ms”*) elutasítja a kapcsolatot, a Windows Defender Tűzfal blokkolja a bejövő `4000`-es TCP portot.

Engedélyezés **rendszergazdaként futtatott** PowerShell ablakból:
```powershell
New-NetFirewallRule -DisplayName "Társküldés (TCP 4000)" -Direction Inbound -Protocol TCP -LocalPort 4000 -Action Allow -Profile Private
```
*(Egyedi `--port` használata esetén a `-LocalPort` értékét a használt portszámra kell cserélni.)*

## Fordítás forráskódból
```powershell
go build -ldflags="-H=windowsgui -s -w" -o Tarskuldes.exe .
```
Az `.exe` ikonjának újragenerálása (ha az `assets/tarskuldes.ico` módosul):
```powershell
go run github.com/akavel/rsrc@latest -arch amd64 -ico assets/tarskuldes.ico -o rsrc_windows_amd64.syso
```
