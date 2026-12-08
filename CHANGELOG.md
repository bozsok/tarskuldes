# Változásnapló (CHANGELOG)

A projekt minden lényeges változását ebben a fájlban dokumentáljuk.

## [2.0.4] – 2026-12-08

### Módosítva (Windows)
- **Alapértelmezett port módosítása `4000`-re:** A `Tarskuldes.exe` ezentúl alapértelmezettként a `4000`-es porton indul (`3000` helyett), hogy ne ütközzön más, alapértelmezettként a `3000`-es portot használó fejlesztői alkalmazásokkal. A `--port` kapcsoló továbbra is támogatott.

## [2.0.3] – 2026-12-06

### Javítva (Windows)
- **Egyidejű indítás versenyhelyzetének megszüntetése (`ActivationGate`):** A névvel ellátott Windows Event közvetlenül a mutex megszerzése után létrejön, még a szerver- és WebView2-inicializálás előtt. A túl korán érkező aktiválási jelzést megőrzi az ablak elkészültéig, a második példány pedig rövid újrapróbálkozással (`SignalActivation`) várja meg az esemény megjelenését.
- **Teljes körű böngészős tartalék aszinkron WebView2-hibákhoz (`safe_embed_windows.go`):**
  - Ha sem az `%AppData%`, sem a `%TEMP%` alatt nincs írható profilmappa, a program közvetlenül böngészős tartalékra vált a WebView2 inicializálása nélkül.
  - A WebView2 környezet és vezérlő aszinkron COM-inicializálását hibavisszaadással kezeljük (`safeEmbedChromium`), így a `go-webview2` belső `log.Fatalf` hívásai helyett minden inicializálási hiba esetén tisztán böngészős tartalékra vált az alkalmazás.
- **Szabályos COM-kezelő élettartam és `IUnknown` megvalósítás (`safe_embed_windows.go`):** A `QueryInterface` ellenőrzi a kért IID-t (`IID_IUnknown`, illetve a WebView2 callback IID-k) és visszaadja az interfészmutatót (`S_OK` / `E_NOINTERFACE` / `E_POINTER`), az `AddRef` és `Release` pedig atomi referenciaszámlálót vezet (`runtime.Pinner` és élő hivatkozás-nyilvántartás mellett), így a callbackek időtúllépés után is érvényesek maradnak a natív kód utolsó `Release` hívásáig.
- **Inicializálási lezárás versenyhelyzetének javítása (`safeEmbedState.finish`):** A `finish()` ugyanazon zárolás alatt először rögzíti az `err` mezőt, csak utána állítja be a `done` jelzőt, és végül ébreszti fel az STA szálat.

### Módosítva (Web / Felület)
- **Társított (megjegyzett) eszközök leírása és elrendezése (`index.html`, `style.css`):** A *Beállítások* fülön pontosítottuk, hogy a lista csak a böngészős csatlakozásra érvényes (a P2P-protokollos kapcsolatokra nem), valamint egysoros fejlécelrendezéssel rögzítettük a jobb oldalon az *Összes visszavonása* gombot, elkerülve a kártya magasodását és a felesleges függőleges görgetősávot.

## [2.0.2] – 2026-12-06

### Javítva (Windows)
- **Portfüggetlen ablakaktiválás Windows Eventtel:** A második példány immár névvel ellátott Windows Eventtel (`StartActivationListener` / `SignalActivation`) aktiválja a futó példány ablakát, így foglalt 3000-es port (pl. 3001-re lépés) esetén is pontosan a futó példány jelenik meg.
- **Újrainduló betöltési időkorlát:** A 6 másodperces biztonsági időkorlát generáció-számlálóval minden megnyitási kísérletnél (`--silent` utáni `Show()` esetén is) és az *Újrapróbálkozás* gombnál is újraindul.
- **Biztonságosabb WebView2 Runtime és profil-előellenőrzés:** A WebView2 inicializálása előtt ellenőrizzük az Evergreen WebView2 Runtime jelenlétét a Registry-ben és a profil-mappa írhatóságát (`%AppData%` → `%TEMP%` tartalékkal), elkerülve a könyvtár belső végzetes hibáit és biztosítva a böngészős tartalékra váltást.

## [2.0.1] – 2026-12-06

### Javítva (Windows)
- **WebView2 `ui-ready` kézbesítés rejtett ablakban:** A Chromium rejtett (`SW_HIDE`) ablakban szünetelteti a `requestAnimationFrame` hívásokat, ezért az `ui-ready` jelzés korábban nem érkezett meg. A jelzést `setTimeout(..., 0)`-ra cseréltük, és a WebView2 vezérlő láthatóságát (`Show` + `Resize`) inicializáláskor is beállítjuk, így az ablak első indításkor azonnal, teljesen felépült tartalommal jelenik meg.

## [2.0.0] – 2026-12-06

### Hozzáadva / Átalakítva (Windows)
- **Natív, beágyazott WebView2 asztali ablak (`internal/desktop/window_windows.go`):** A `Tarskuldes.exe` többé nem indítgat külső `chrome.exe --app` ablakokat, hanem saját, dedikált STA szálon futó, kezdetben rejtett Windows WebView2 ablakot kezel.
- **Teljesen villódzásmentes indulás és újranyitás:**
  - A natív Windows ablak ecsete (`#EEF2F7`), a `WEBVIEW2_DEFAULT_BACKGROUND_COLOR=FFEEF2F7` környezeti változó és a `Controller2.PutDefaultBackgroundColor` is azonos palaszürke háttérszínnel indul.
  - Az ablak csak az `app.js` első sikeres `/api/state` + `renderAll()` után küldött `ui-ready` jelzésre jelenik meg (csak a tényleges `http://localhost:<port>` forrásról elfogadva, 6 mp biztonsági hiba-tartalékkal).
- **Azonnali elrejtés és visszahozás:** Az `X` bezáró gomb csak elrejti (`SW_HIDE`) az ablakot az óra mellé, így a tálcamenü *Társküldés megnyitása* pontja és az asztali ikon (2. példány jelzése a `/api/window/show` végponton) is 0 ms alatt, villódzás nélkül ugyanazt a felépített ablakot hozza előre.
- **Evergreen WebView2 fallback:** Ha egy gépen hiányozna a WebView2 Runtime vagy az inicializálás sikertelen, a program automatikusan visszavált a böngészős megnyitásra.

## [1.8.2] – 2026-12-06

### Javítva (Windows / Web)
- **Villanásmentes, azonnali felületmegjelenés:** A Go szerver már a HTML kiküldésekor láthatóvá teszi a hitelesített fő felületet (vagy nem hitelesített távoli kliensnél a PIN belépőt), és a kliens egyetlen `/api/state` lekéréssel indul, így megszűnt az ablak megnyitásakor látható üres palaszürke villanás.

## [1.8.1] – 2026-12-06

### Javítva (Windows)
- **Egypéldányos működés (*Single Instance*):** Névvel ellátott Windows Mutex (`AcquireSingleInstance`) megakadályozza több párhuzamos `Tarskuldes.exe` példány elindulását. Ha a program már fut a tálcán, az ismételt elindítás nem nyit új portot és új tálcaikont, hanem egyszerűen megnyitja (vagy előtérbe hozza) a már futó Társküldés ablakát.

## [1.8.0] – 2026-12-02

### Hozzáadva / Fejlesztve (Android)
- **Kézi IP-cím hozzáadása (`+ IP` gomb):** Eduroam és UDP-blokkolt hálózatokhoz kézzel is felvehető a cél PC IP-címe (opcionális névvel).
- **Képernyő ébrentartása aktív átvitel közben:** Nagy fájlok és mappák küldése/fogadása alatt a telefon kijelzője nem zár le, így a Wi-Fi kapcsolat nem alszik el.
- **Beérkezett fájlok közvetlen megnyitása:** A *Fogadás* fülön a beérkezett fájlokra koppintva közvetlenül megnyithatók a telefon alapértelmezett alkalmazásában.
- **Optimalizált, aláírt Release APK (R8):** Kisebb méretű, gyorsabban induló, saját aláíró kulccsal ellátott `Tarskuldes.apk`.

## [1.7.1] – 2026-12-02

### Javítva (Android)
- **Android 15 állapotsor és navigációs sáv kezelése:** Beépítettük az `enableEdgeToEdge` világos rendszer-sáv stílust (sötét ikonok a fehér fejléc fölött) valamint a `statusBarsPadding()` és `navigationBarsPadding()` margókat, így az óra, a Wi-Fi és az akkumulátor jelzései tisztán láthatók.
- **Képernyőforgatás megszakítás nélkül:** Az `AndroidManifest.xml` `configChanges` beállításával elforgatáskor a rendszer nem indítja újra a felderítést és a szervert — a megtalált eszközök és az aktív átvitelek megszakítás nélkül megmaradnak.

## [1.7.0] – 2026-12-02

### Hozzáadva
- **Natív Android alkalmazás (`Tarskuldes.apk`, `android/` almappa):**
  - Teljes értékű, önálló Kotlin + Jetpack Compose alkalmazás `#006A60` Fluent Slate Mica stílussal és **Küldés / Fogadás / Beállítások** fülekkel.
  - 100%-ban kompatibilis a `Tarskuldes.exe` UDP 33030 felderítésével és HTTP P2P protokolljával: QR-kód és PIN nélkül, automatikusan látják egymást a PC-k és a telefonok.
  - Kétirányú streamelt fájl-, mappa- és szövegküldés valós idejű folyamatjelzővel (%, MB/s), megszakítással, automatikus *Fogadás* fülre váltással és 4× felvillanó kiemeléssel.
  - Közvetlen mentés a telefon `Letöltések / Társküldés` mappájába (`MediaStore.Downloads`), *Gyors mentés* vagy dedikált jóváhagyó modal ablakkal.
  - Eszközök helyi átnevezése (alias) és Android **Megosztás → Társküldés** rendszerintegráció.

## [1.6.1] – 2026-12-02

### Módosítva
- **Letisztult felső fejléc:** Eltávolítottuk a duplikált „Társküldés” ikont és feliratot a felső navigációs sáv bal oldaláról (a Társnézet mintájára), így ott csak az aktív átvitel jelvény jelenik meg.

## [1.6.0] – 2026-12-02

### Hozzáadva
- **Élő fogadási folyamatjelző a vevő gépén:** Beérkező fájl- vagy mappaküldés elindulásakor a fogadó számítógépen automatikusan a *Fogadás* fülre vált a felület, és valós időben mutatja a beérkező átvitel állapotát (feladó, aktuális fájlnév, %, MB/s, beérkezett/összméret).
- **Újonnan beérkezett fájlok kiemelése (4× villogtatás):** A küldés befejezésekor a *Fogadás* fül marad aktív, és az újonnan beérkezett fájl(ok) sora négyszer finoman felvillan türkizzöld kiemeléssel.

## [1.5.3] – 2026-12-02

### Javítva
- **Hiba- és visszajelző dobozok sortörése:** A `.hint-banner` és `.danger-banner` dobozok `overflow-wrap: anywhere` szabályt kaptak, így a hosszú fájlnevek vagy hibaüzenetek sem lóghatnak ki belőlük.
- **Letisztult hálózati hibaüzenet:** A PC–PC küldés megszakadásakor a hibaüzenetből kikerült a belső technikai URL és token, csak a valódi, rövid hibaok jelenik meg.

## [1.5.2] – 2026-12-02

### Javítva
- **Hosszú fájlnevek csonkolása (`...`) vízszintes görgetés nélkül:** A `.home-grid` (`minmax(0, 58fr) minmax(0, 42fr)`) és a `.progress-name` (`min-width: 0; flex: 1; text-overflow: ellipsis;`) javításával a hosszú fájl- és mappaútvonalak többé nem tolják el a jobb oldali *Csatlakozás* kártyát és nem hoznak létre vízszintes görgetősávot; egérrel rámutatva a teljes név továbbra is elolvasható.

## [1.5.1] – 2026-12-02

### Javítva
- **Valós idejű folyamatjelző és megszakítás mappaküldéshez is:** A PC-n a *Mappa választása* gombbal indított (szerver oldali) mappaküldés és megosztás közben is megjelenik a valós idejű folyamatjelző csík (%, MB/s, aktuális fájlnév, bájt/összméret) és a működő **Megszakítás** gomb.

## [1.5.0] – 2026-12-02

### Hozzáadva
- **Önálló asztali alkalmazásablak (`--app` mód):** A `Tarskuldes.exe` a böngészőfülek közé való nyitás helyett saját, címsor nélküli önálló ablakban (`1180×760`, Chrome/Edge `--app` mód) nyitja meg a felületet — ha az ablak már nyitva van, a tálcaikonból egyszerűen előtérbe hozza.
- **Automatikus ablakbezárás kilépéskor:** A tálcaikon *Kilépés* menüpontjára kattintva a program automatikusan bezárja az önálló Társküldés ablakot (a többi böngészőfüled érintetlen marad); ha külön böngészőfülben volt megnyitva, ott egy tiszta *„A Társküldés leállt”* képernyő jelenik meg.

## [1.4.4] – 2026-12-02

### Javítva
- **Valódi fókuszátadás és tálcavillogás megszüntetése:** A *Mappa megnyitása* gomb megnyomásakor a Fájlkezelő valódi aktív fókuszt kap a Windows 11 Foreground Lock feloldásával, és a `FlashWindowEx(FLASHW_STOP)` leállítja a sárga tálcavillogást.

## [1.4.3] – 2026-12-02

### Javítva
- **Fájlkezelő előtérbe hozása több nyitott ablak mellett is:** A *Mappa megnyitása* gomb felismeri az újonnan megnyílt (vagy a célmappát tartalmazó füles) Fájlkezelő ablakot, és `SetWindowPos` + `SwitchToThisWindow` segítségével a böngésző elé emeli.

## [1.4.2] – 2026-12-02

### Javítva
- **Rejtett PowerShell indítás a mappaválasztónál:** A *Mappa választása* és a *Tallózás…* gomb megnyomásakor többé nem ugrik fel üres PowerShell konzolablak (`CREATE_NO_WINDOW` + `HideWindow`), kizárólag a natív Windows mappaválasztó jelenik meg.
- **Fájlkezelő fókuszba hozása:** A *Mappa megnyitása* gombra kattintva a Windows Intéző natív `ShellExecute` + előtérbe hozás segítségével közvetlenül a böngésző elé ugrik, tálcai villogás nélkül.

## [1.4.1] – 2026-12-02

### Javítva
- **Azonnali PC–PC bontásérzékelés (kilépéskor):** A *Kilépés* gombra kattintva a `bye` UDP-csomag már a HTTP szerver bezárása *előtt* (az SSE 3 másodperces blokkolása nélkül) elindul, és nem csak broadcast címre, hanem közvetlen unicast IP-re is elküldi az összes ismert gépnek.

## [1.4.0] – 2026-12-02

### Hozzáadva
- **Tartós gépazonosító (`DeviceID`):** A `Tarskuldes.exe` egyszer generál és elment egy egyedi azonosítót a `config.json`-ba, így újraindítás és IP-váltás után is biztosan felismeri a többi számítógépet.
- **Eszközök átnevezése / becenév (alias) minden eszköztípushoz:**
  - A *Küldés* fül *Cél eszköz* sávjában minden felismert másik PC mellett egy `✎` gombbal adható helyi becenév (üresen hagyva visszaáll az eredeti gépnév).
  - A *Beállítások → Társított (megjegyzett) eszközök* listában minden telefon, tablet vagy böngésző átnevezhető (*Átnevezés* gomb).
  - A megadott becenevek tartósan mentődnek, és a *Cél eszköz* sávban, a *Beérkezett fájlok* listában, a jóváhagyási ablakban és a naplóban is ezek jelennek meg.

## [1.3.1] – 2026-12-02

### Javítva / Fejlesztve
- **Azonnali PC–PC bontásérzékelés:** Kilépéskor a program elköszönő (`bye`) UDP-csomagot küld a helyi hálózatra, így a másik számítógép a korábbi 12–16 másodperc helyett azonnal (~0,1 másodpercen belül) eltávolítja a kilépett gépet a *Cél eszköz* listából, és frissíti a tálcaikon színét.

## [1.3.0] – 2026-12-02

### Hozzáadva
- **Dedikált, Társnézet-stílusú modal ablakok:** Egységes, modern megerősítő és jóváhagyó modal ablak (`ESC` és háttérre kattintással is zárható) a böngésző szabványos felugró ablakai helyett.
- **Natív Windows mappaválasztás és szerver oldali mappaküldés (PC-n):** A *Mappa választása* gomb a fő számítógépen a natív Windows mappaválasztót nyitja meg, majd saját modal ablakban mutatja a fájlszámot és az összméretet — teljesen elkerülve a Chrome/Edge beépített *„Feltölt X fájlt erre a webhelyre?”* figyelmeztetését.
- **Automatikus jóváhagyó modal:** Kikapcsolt *Gyors mentés* esetén a beérkező küldések jóváhagyása bármelyik fülön azonnal megjelenik a dedikált modal ablakban is.
- **Megerősítő modal a törlés/ürítés műveletekhez:** Megosztott lista ürítése, összes társított eszköz visszavonása, naplónézet ürítése.

## [1.2.1] – 2026-12-02

### Hozzáadva
- **Dinamikus tálcaikon állapotjelzés:** A tálcaikon alapértelmezetten palaszürke (`#64748B`, `assets/tarskuldes-idle.ico`), és automatikusan türkizzöldre (`#006A60`) vált, amint csatlakozik egy távoli eszköz (telefon/böngésző) vagy megjelenik legalább egy másik online Társküldés PC a helyi hálózaton. A tooltip is valós időben mutatja a kapcsolódott eszközök számát.

## [1.2.0] – 2026-12-02

### Hozzáadva
- **Windows tálcaikon (óra mellett, fekete CMD ablak nélkül):** A `Tarskuldes.exe` grafikus háttérfolyamatként (`-H=windowsgui`) fut a saját `#006A60`-as ikonjával. A böngészőfül bezárása után a háttérben aktív marad; a tálcaikon menüjéből elérhető a *Megnyitás böngészőben*, a *Mentési mappa megnyitása* és a *Kilépés*.
- **Indítás a Windows-zal (tálcára minimalizálva):** A *Beállítások → Azonosítás és profil* kártyában be- és kikapcsolható az automatikus indulás (`--silent` kapcsolóval, rendszergazdai jog nélkül), mellette gyors *Tálcaikonok…* gombbal a Windows tálcabeállításaihoz.

## [1.1.0] – 2026-12-02

### Hozzáadva
- **Automatikus PC–PC hálózati felderítés (UDP 33030):** Ha mindkét számítógépen fut a `Tarskuldes.exe`, a gépek automatikusan felismerik egymást a helyi hálózaton IP-cím és port beírása nélkül.
- **Közvetlen PC–PC fájl-, mappa- és szövegküldés:** A *Küldés* fül tetején kiválasztható a cél számítógép (*Cél eszköz* sáv); a fájlok közvetlenül, PIN-kód nélkül streamelődnek a fogadó PC-re (a fogadó PC *Gyors mentés* vagy *Jóváhagyás* beállítása szerint).
- **Értesítő jelvény a Fogadás fülön:** Függőben lévő jóváhagyási kérelem esetén a felső *Fogadás* fülön megjelenik a kérelmek száma.

## [1.0.0] – 2026-12-02

### Hozzáadva
- Önálló, telepítés nélküli Go háttérszerver (`Tarskuldes.exe`, alapértelmezett 3000-es port) beágyazott HTML + CSS + JS webes felülettel.
- Kétirányú, streamelt fájl- és mappaküldés folyamatjelzővel (%, MB/s) és megszakítási lehetőséggel.
- Több megosztott fájl egyidejű letöltése `.zip` csomagban.
- Kétirányú szöveg- és linkküldés egykattintásos másolással.
- QR-kódos és 4 jegyű PIN-kódos hitelesítés, hálózati adapter választóval (Wi-Fi / Eduroam / LAN).
- Tartós eszköz-társítás (180 napos megjegyzett eszközök) és visszavonás a *Beállítások* fülön.
- PWA `manifest.json` és `#006A60`-as vektoros ikon a telefonos kezdőképernyő-parancsikonhoz.
- Beágyazott Windows `.ico` alkalmazásikon a `Tarskuldes.exe` fájlban (`assets/tarskuldes.ico`, `rsrc_windows_amd64.syso`).
- *Gyors mentés (Quick Save)* és jóváhagyáshoz kötött fogadási mód, automatikus duplikátumvédelemmel.
- Natív Windows mappaválasztó (*Tallózás…*) és *Mappa megnyitása Intézőben* funkció.
- Munkamenet-napló a *Beállítások* fülről megnyitva, `.log` letöltési lehetőséggel.
- Fluent Slate Mica megjelenés a Társnézet mintájára, `#006A60` türkizzöld kiemelő színnel, **Küldés / Fogadás / Beállítások** fülsorrenddel.
