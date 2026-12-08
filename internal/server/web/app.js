(() => {
    "use strict";

    let appState = null;
    let selectedIP = "";
    let selectedPeerId = "";
    let eventSource = null;
    let activeXHR = null;
    let activeHostJobId = null;
    let uploadCancelled = false;
    let modalResolve = null;
    const promptedApprovalIds = new Set();
    let seenReceivedInitialized = false;
    const seenReceivedIds = new Set();
    const flashingReceivedIds = new Set();
    let wasIncomingActive = false;
    let desktopReadySent = false;

    const $ = (id) => document.getElementById(id);

    function notifyDesktopReady() {
        if (desktopReadySent) return;
        if (!window.chrome || !window.chrome.webview) return;
        desktopReadySent = true;
        // Rejtett WebView2 ablakban a requestAnimationFrame szünetel, ezért setTimeout(0)-t használunk
        setTimeout(() => {
            try {
                window.chrome.webview.postMessage(JSON.stringify({
                    type: "ui-ready",
                    origin: window.location.origin,
                }));
            } catch (_) {}
        }, 0);
    }

    // ==================== INICIALIZÁLÁS ====================

    async function init() {
        bindEvents();
        await checkAuthAndBoot();
    }

    async function checkAuthAndBoot() {
        try {
            // Közvetlen állapotlekérés (1 hálózati kör 2 helyett a villanásmentes, azonnali indulásért)
            const stateRes = await fetch("/api/state");
            if (stateRes.ok) {
                $("loginScreen").classList.add("hidden");
                $("appShell").classList.remove("hidden");
                appState = await stateRes.json();
                renderAll();
                notifyDesktopReady();
                connectSSE();
                return;
            }

            const res = await fetch("/api/auth/status");
            const data = await res.json();
            $("loginSubtitle").textContent = `${data.deviceName} – hitelesítés szükséges`;
            $("loginScreen").classList.remove("hidden");
            $("appShell").classList.add("hidden");
            notifyDesktopReady();
            $("pinInput").focus();
        } catch (err) {
            console.error("Indítási hiba:", err);
        }
    }

    function connectSSE() {
        if (eventSource) {
            eventSource.close();
        }
        eventSource = new EventSource("/api/events");
        eventSource.addEventListener("update", () => {
            refreshState();
        });
        eventSource.addEventListener("shutdown", () => {
            if (eventSource) {
                eventSource.close();
                eventSource = null;
            }
            window.close();
            setTimeout(() => {
                document.body.innerHTML = `
                    <div class="login-screen">
                        <div class="card login-card">
                            <div class="login-header">
                                <div class="icon-box icon-box-lg">
                                    <svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                                        <path d="M18.36 6.64a9 9 0 1 1-12.73 0"/>
                                        <line x1="12" y1="2" x2="12" y2="12"/>
                                    </svg>
                                </div>
                                <div>
                                    <h1 class="login-title">A Társküldés leállt</h1>
                                    <p class="login-subtitle">A helyi szerver bezárásra került.</p>
                                </div>
                            </div>
                            <div class="inset-box login-info">
                                Ez a böngészőfül biztonságosan bezárható.
                            </div>
                        </div>
                    </div>
                `;
            }, 150);
        });
        eventSource.onerror = () => {
            setTimeout(async () => {
                try {
                    const res = await fetch("/api/auth/status");
                    const auth = await res.json();
                    if (!auth.authenticated) {
                        eventSource.close();
                        checkAuthAndBoot();
                    }
                } catch (_) {}
            }, 2500);
        };
    }

    async function refreshState() {
        const res = await fetch("/api/state");
        if (res.status === 401) {
            checkAuthAndBoot();
            return;
        }
        if (!res.ok) return;

        appState = await res.json();
        renderAll();
    }

    function switchTab(tabName) {
        document.querySelectorAll(".nav-tab").forEach((b) => {
            const isSettingsChild = tabName === "logs" && b.dataset.tab === "settings";
            b.classList.toggle("active", b.dataset.tab === tabName || isSettingsChild);
        });
        document.querySelectorAll(".tab-view").forEach((v) => v.classList.add("hidden"));
        const target = $(`tab-${tabName}`);
        if (target) target.classList.remove("hidden");
    }

    // ==================== MEGJELENÍTÉS ====================

    function renderAll() {
        if (!appState) return;
        const isHost = Boolean(appState.isHost);

        // Szerepkör és fülek
        $("settingsTabBtn").classList.toggle("hidden", !isHost);
        $("clearLogsBtn").classList.toggle("hidden", !isHost);
        $("roleBadgeText").textContent = isHost ? "Fő számítógép" : "Csatlakozott eszköz";
        $("deviceNameBadge").textContent = appState.deviceName || "Számítógép";
        $("headerPortValue").textContent = `${appState.port}-es port`;
        $("footerDeviceText").textContent = appState.deviceName || "Társküldés";
        $("footerVersionText").textContent = `v${appState.version}`;

        // Biztonsági jelvény
        $("securityBadge").textContent = appState.requirePin ? "PIN VÉDETT" : "NYITOTT HÁLÓZAT";

        // Szerepkör-specifikus szövegek (Fogadás és Küldés)
        if (isHost) {
            $("receiveSubtitle").textContent = "Beérkező fájlok és szövegek fogadása a csatlakozott eszközökről.";
            $("receiveListHeading").textContent = "Beérkezett fájlok";
            $("receiveListDesc").textContent = "A fő számítógépre mentett legutóbbi fájlok.";
            $("openSaveDirBtn").classList.remove("hidden");

            $("sendSubtitle").textContent = "Fájlok, mappák és szövegek megosztása a csatlakozott eszközökre.";
            $("dropZoneTitle").textContent = "Húzd ide a megosztandó fájlokat vagy mappákat";
            $("sendListHeading").textContent = "Megosztásra kész fájlok";

            $("hostConnectPanel").classList.remove("hidden");
            $("remoteActionsBox").classList.add("hidden");
        } else {
            $("receiveSubtitle").textContent = `Fájlok letöltése innen: ${appState.deviceName}`;
            $("receiveListHeading").textContent = `Letölthető fájlok (${appState.deviceName})`;
            $("receiveListDesc").textContent = "A fő számítógépen megosztott fájlok egy kattintással letölthetők.";
            $("openSaveDirBtn").classList.add("hidden");

            $("sendSubtitle").textContent = `Fájlok, mappák és szövegek küldése ide: ${appState.deviceName}`;
            $("dropZoneTitle").textContent = "Húzd ide a küldendő fájlokat vagy mappákat";
            $("sendListHeading").textContent = "Elküldött fájlok ebben a munkamenetben";

            $("hostConnectPanel").classList.add("hidden");
            $("remoteActionsBox").classList.remove("hidden");
        }

        if (isHost) {
            renderHostNetworkPanel();
            renderPendingRequests();
            populateSettingsForm();
            renderTrustedDevices();
            renderPeersBar();
            renderIncomingProgress();
        } else {
            $("peerTargetBar").classList.add("hidden");
            $("receiveProgressBox").classList.add("hidden");
        }

        renderReceiveTab();
        renderSendTab();
        renderMessages();
        renderLogs();
    }

    function renderHostNetworkPanel() {
        const ifaces = appState.interfaces || [];
        const select = $("adapterSelect");
        const currentOptions = Array.from(select.options).map((o) => o.value).join(",");
        const newOptions = ifaces.map((i) => i.ip).join(",");

        if (currentOptions !== newOptions) {
            select.innerHTML = "";
            if (ifaces.length === 0) {
                const opt = document.createElement("option");
                opt.value = "127.0.0.1";
                opt.textContent = "Csak helyi gép (127.0.0.1)";
                select.appendChild(opt);
                selectedIP = "127.0.0.1";
            } else {
                ifaces.forEach((iface) => {
                    const opt = document.createElement("option");
                    opt.value = iface.ip;
                    const tag = iface.isWifi ? "Wi-Fi" : (iface.isVirtual ? "Virtuális" : "Hálózat");
                    opt.textContent = `${iface.name} (${tag}) – ${iface.ip}`;
                    select.appendChild(opt);
                });
                if (!selectedIP || !ifaces.some((i) => i.ip === selectedIP)) {
                    selectedIP = ifaces[0].ip;
                }
                select.value = selectedIP;
            }
        }

        $("activePinValue").textContent = appState.activePin || "----";
        updateQRAndUrl();
    }

    function updateQRAndUrl() {
        const ip = selectedIP || "127.0.0.1";
        const url = `http://${ip}:${appState.port}`;
        $("connectUrlText").textContent = url;

        const qrSrc = `/api/qrcode?ip=${encodeURIComponent(ip)}&t=${encodeURIComponent(appState.token || "")}`;
        const qrImg = $("qrImage");
        if (qrImg.dataset.src !== qrSrc) {
            qrImg.dataset.src = qrSrc;
            qrImg.src = qrSrc;
        }
    }

    function renderPendingRequests() {
        const container = $("pendingRequestsContainer");
        const list = appState.pendingRequests || [];
        const badge = $("receivePendingBadge");
        badge.textContent = String(list.length);
        badge.classList.toggle("hidden", list.length === 0);

        if (list.length === 0) {
            container.classList.add("hidden");
            container.innerHTML = "";
            return;
        }

        container.classList.remove("hidden");
        container.innerHTML = list.map((req) => {
            const filesHtml = (req.files || []).map((f) =>
                `<div>• ${escapeHtml(f.name)} <span class="muted-text">(${formatBytes(f.size)})</span></div>`
            ).join("");
            return `
                <div class="approval-card">
                    <h3 class="approval-title">Beérkező fájlküldés jóváhagyása</h3>
                    <div class="approval-meta">
                        Feladó: <strong>${escapeHtml(req.senderName)}</strong> (${escapeHtml(req.senderIp)}) –
                        ${(req.files || []).length} fájl, összesen ${formatBytes(req.totalSize)}
                    </div>
                    <div class="approval-files">${filesHtml}</div>
                    <div class="approval-actions">
                        <button type="button" class="btn btn-primary btn-sm" data-decide-id="${req.id}" data-approve="true">Elfogadás</button>
                        <button type="button" class="btn btn-danger btn-sm" data-decide-id="${req.id}" data-approve="false">Elutasítás</button>
                    </div>
                </div>
            `;
        }).join("");

        // Új beérkező kérelemhez automatikusan felugrik a dedikált modal ablak is
        const firstNew = list.find((r) => !promptedApprovalIds.has(r.id));
        if (firstNew && !modalResolve) {
            promptedApprovalIds.add(firstNew.id);
            promptIncomingApprovalModal(firstNew);
        }
    }

    async function promptIncomingApprovalModal(req) {
        const filesHtml = (req.files || []).slice(0, 15).map((f) =>
            `<div>• ${escapeHtml(f.name)} <span class="muted-text">(${formatBytes(f.size)})</span></div>`
        ).join("") + ((req.files || []).length > 15 ? `<div class="muted-text">… és még ${(req.files || []).length - 15} további fájl</div>` : "");

        const approved = await showModal({
            title: "Beérkező fájlküldés",
            message: `${req.senderName} (${req.senderIp}) ${(req.files || []).length} fájlt szeretne küldeni (${formatBytes(req.totalSize)}).`,
            detailsHtml: filesHtml,
            confirmText: "Elfogadás",
            cancelText: "Elutasítás",
        });

        await fetch("/api/transfer/decide", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ id: req.id, approve: approved }),
        });
        await refreshState();
    }

    function renderIncomingProgress() {
        const inc = appState.incoming;
        const box = $("receiveProgressBox");
        if (!inc || !inc.active) {
            box.classList.add("hidden");
            if (!activeXHR && !activeHostJobId) {
                $("liveTransferBadge").classList.add("hidden");
            }
            wasIncomingActive = false;
            return;
        }

        if (!wasIncomingActive) {
            wasIncomingActive = true;
            switchTab("receive");
        }

        box.classList.remove("hidden");
        $("liveTransferBadge").classList.remove("hidden");

        const total = inc.totalBytes || 0;
        const recv = inc.bytesRecv || 0;
        const pct = total > 0 ? Math.min(100, Math.round((recv / total) * 100)) : 0;
        const startedMs = inc.startedAt ? new Date(inc.startedAt).getTime() : Date.now();
        const elapsedSec = Math.max(0.2, (Date.now() - startedMs) / 1000);
        const speed = recv / elapsedSec;

        const label = inc.totalFiles > 1
            ? `${inc.fileIndex}/${inc.totalFiles}: ${inc.fileName}`
            : inc.fileName;
        $("receiveProgressName").textContent = label || "Fogadás…";
        $("receiveProgressName").title = label || "";
        $("receiveProgressBar").style.width = `${total > 0 ? pct : 100}%`;
        $("receiveProgressStats").textContent = total > 0
            ? `${pct}% · ${formatBytes(speed)}/s`
            : `${formatBytes(speed)}/s`;
        $("receiveProgressDetail").textContent = total > 0
            ? `Feladó: ${inc.sender} · ${formatBytes(recv)} / ${formatBytes(total)}`
            : `Feladó: ${inc.sender} · ${formatBytes(recv)}`;
    }

    function renderReceiveTab() {
        const isHost = Boolean(appState.isHost);
        const listEl = $("receivePrimaryList");

        if (isHost) {
            $("receiveZipBtn").classList.add("hidden");
            const list = appState.received || [];

            if (!seenReceivedInitialized) {
                list.forEach((f) => seenReceivedIds.add(f.id));
                seenReceivedInitialized = true;
            } else {
                let hasNew = false;
                list.forEach((f) => {
                    if (!seenReceivedIds.has(f.id)) {
                        seenReceivedIds.add(f.id);
                        flashingReceivedIds.add(f.id);
                        hasNew = true;
                        setTimeout(() => {
                            flashingReceivedIds.delete(f.id);
                        }, 3000);
                    }
                });
                if (hasNew) {
                    switchTab("receive");
                }
            }

            if (list.length === 0) {
                listEl.innerHTML = `<div class="empty-state">Még nem érkezett fájl. Olvasd be a QR-kódot a telefonoddal, és küldj fájlokat!</div>`;
                return;
            }
            listEl.innerHTML = list.map((f) => `
                <div class="file-row ${flashingReceivedIds.has(f.id) ? "file-row-flash" : ""}">
                    <div class="file-info">
                        <div class="file-name">${escapeHtml(f.relativePath || f.name)}</div>
                        <div class="file-meta tabular">${formatBytes(f.size)} · Feladó: ${escapeHtml(f.sender)} · ${formatTime(f.receivedAt)}</div>
                    </div>
                    <span class="status-pill status-pill-success">Mentve</span>
                </div>
            `).join("");
        } else {
            const list = appState.outbox || [];
            $("receiveZipBtn").classList.toggle("hidden", list.length < 2);
            if (list.length === 0) {
                listEl.innerHTML = `<div class="empty-state">Jelenleg nincs letölthető fájl megosztva a fő számítógépen.</div>`;
                return;
            }
            listEl.innerHTML = list.map((f) => `
                <div class="file-row">
                    <div class="file-info">
                        <div class="file-name">${escapeHtml(f.relativePath || f.name)}</div>
                        <div class="file-meta tabular">${formatBytes(f.size)} · ${formatTime(f.addedAt)}</div>
                    </div>
                    <div class="file-actions">
                        <a href="/api/outbox/download/${encodeURIComponent(f.id)}" class="btn btn-primary btn-xs">Letöltés</a>
                    </div>
                </div>
            `).join("");
        }
    }

    function renderSendTab() {
        const isHost = Boolean(appState.isHost);
        const listEl = $("sendSecondaryList");

        if (isHost) {
            const list = appState.outbox || [];
            $("sendListCount").textContent = String(list.length);
            $("sendZipBtn").classList.toggle("hidden", list.length < 2);
            $("clearOutboxBtn").classList.toggle("hidden", list.length === 0);

            if (list.length === 0) {
                listEl.innerHTML = `<div class="empty-state">Még nincs megosztott fájl. Húzz be fájlokat vagy mappákat fentebb!</div>`;
                return;
            }
            listEl.innerHTML = list.map((f) => `
                <div class="file-row">
                    <div class="file-info">
                        <div class="file-name">${escapeHtml(f.relativePath || f.name)}</div>
                        <div class="file-meta tabular">${formatBytes(f.size)} · ${formatTime(f.addedAt)}</div>
                    </div>
                    <div class="file-actions">
                        <a href="/api/outbox/download/${encodeURIComponent(f.id)}" class="btn btn-secondary btn-xs">Letöltés</a>
                        <button type="button" class="btn btn-secondary btn-xs" data-del-outbox="${f.id}">Eltávolítás</button>
                    </div>
                </div>
            `).join("");
        } else {
            const list = appState.received || [];
            $("sendListCount").textContent = String(list.length);
            $("sendZipBtn").classList.add("hidden");
            $("clearOutboxBtn").classList.add("hidden");

            if (list.length === 0) {
                listEl.innerHTML = `<div class="empty-state">Még nem küldtél fájlt ebben a munkamenetben.</div>`;
                return;
            }
            listEl.innerHTML = list.map((f) => `
                <div class="file-row">
                    <div class="file-info">
                        <div class="file-name">${escapeHtml(f.relativePath || f.name)}</div>
                        <div class="file-meta tabular">${formatBytes(f.size)} · ${formatTime(f.receivedAt)}</div>
                    </div>
                    <span class="status-pill status-pill-success">Elküldve</span>
                </div>
            `).join("");
        }
    }

    function renderMessages() {
        const list = appState.messages || [];
        $("receiveMessagesCard").classList.toggle("hidden", list.length === 0);
        $("clearSendMessagesBtn").classList.toggle("hidden", list.length === 0);

        const html = list.length === 0
            ? `<div class="empty-state">Még nincs elküldött szöveg vagy link.</div>`
            : list.map((m) => `
                <div class="file-row">
                    <div class="file-info">
                        <div class="message-text">${linkify(m.text)}</div>
                        <div class="file-meta tabular">${escapeHtml(m.sender)} · ${formatTime(m.createdAt)}</div>
                    </div>
                    <div class="file-actions">
                        <button type="button" class="btn btn-secondary btn-xs" data-copy-msg="${escapeAttr(m.text)}">Másolás</button>
                    </div>
                </div>
            `).join("");

        $("receiveMessagesList").innerHTML = html;
        $("sendMessagesList").innerHTML = html;
    }

    function renderLogs() {
        const list = appState.logs || [];
        $("logCountText").textContent = `${list.length} bejegyzés`;
        const el = $("logContainer");
        if (list.length === 0) {
            el.innerHTML = `<div class="muted-text">Nincs megjeleníthető naplóbejegyzés.</div>`;
            return;
        }

        el.innerHTML = list.map((l) => `
            <div class="log-line tabular">
                <span class="log-time">[${formatTimeFull(l.timestamp)}]</span>
                <span class="log-lvl-${escapeAttr(l.level)}">[${escapeHtml(l.level.toUpperCase())}]</span>
                <span>${escapeHtml(l.message)}</span>
            </div>
        `).join("");
    }

    function renderPeersBar() {
        const bar = $("peerTargetBar");
        bar.classList.remove("hidden");
        const peers = appState.peers || [];

        if (selectedPeerId && !peers.some((p) => p.id === selectedPeerId)) {
            selectedPeerId = "";
        }

        const chips = [
            `<button type="button" class="peer-chip ${selectedPeerId === "" ? "active" : ""}" data-peer-target="">
                <span>Telefon / Böngésző (megosztás)</span>
            </button>`,
        ];

        peers.forEach((p) => {
            const titleHint = p.hasAlias ? `Eredeti név: ${p.originalName}` : "Kattints a kiválasztáshoz";
            chips.push(`
                <span class="peer-chip-group">
                    <button type="button" class="peer-chip ${selectedPeerId === p.id ? "active" : ""}" data-peer-target="${escapeAttr(p.id)}" title="${escapeAttr(titleHint)}">
                        <span class="dot dot-success"></span>
                        <span>${escapeHtml(p.name)}</span>
                        <span class="peer-chip-ip">${escapeHtml(p.ip)}</span>
                    </button>
                    <button type="button" class="peer-rename-btn" data-rename-peer="${escapeAttr(p.id)}" title="Becenév (alias) megadása">✎</button>
                </span>
            `);
        });

        if (peers.length === 0) {
            chips.push(`<span class="peer-searching">Másik Társküldés PC keresése a helyi hálózaton…</span>`);
        }

        $("peerTargetList").innerHTML = chips.join("");

        const activePeer = peers.find((p) => p.id === selectedPeerId);
        if (activePeer) {
            $("dropZoneTitle").textContent = `Közvetlen küldés ide: ${activePeer.name}`;
        } else {
            $("dropZoneTitle").textContent = "Húzd ide a megosztandó fájlokat vagy mappákat";
        }
    }

    function renderTrustedDevices() {
        const list = appState.trustedDevices || [];
        $("clearTrustedBtn").classList.toggle("hidden", list.length === 0);
        const el = $("trustedDevicesList");
        if (list.length === 0) {
            el.innerHTML = `<div class="empty-state">Még nincs tartósan társított eszköz. Olvasd be egyszer a QR-kódot a telefonoddal, és automatikusan megjelenik itt.</div>`;
            return;
        }
        el.innerHTML = list.map((d) => `
            <div class="file-row">
                <div class="file-info">
                    <div class="file-name">${escapeHtml(d.name)}</div>
                    <div class="file-meta tabular">Utolsó IP: ${escapeHtml(d.lastIp)} · Utoljára aktív: ${formatDateTime(d.lastSeen)}</div>
                </div>
                <div class="file-actions">
                    <button type="button" class="btn btn-secondary btn-xs" data-rename-trusted="${d.id}">Átnevezés</button>
                    <button type="button" class="btn btn-secondary btn-xs btn-danger-outline" data-revoke-trusted="${d.id}">Visszavonás</button>
                </div>
            </div>
        `).join("");
    }

    let settingsInitialized = false;
    function populateSettingsForm() {
        if (settingsInitialized && document.activeElement && $("tab-settings").contains(document.activeElement)) {
            return;
        }
        $("saveDirInput").value = appState.saveDir || "";
        $("deviceNameInput").value = appState.deviceName || "";
        $("quickSaveCheckbox").checked = Boolean(appState.quickSave);
        $("requirePinCheckbox").checked = Boolean(appState.requirePin);
        $("customPinInput").value = appState.customPin || "";
        $("startWithWindowsCheckbox").checked = Boolean(appState.startWithWindows);
        settingsInitialized = true;
    }

    // ==================== FÁJL- ÉS MAPPAFELTÖLTÉS ====================

    async function handleSelectedFiles(fileList) {
        const items = Array.from(fileList || []).map((file) => ({
            file,
            relativePath: file.webkitRelativePath || file.name,
        }));
        if (items.length === 0) return;

        await dispatchOutgoingItems(items);
    }

    async function dispatchOutgoingItems(items) {
        if (appState && appState.isHost) {
            if (selectedPeerId) {
                const peer = (appState.peers || []).find((p) => p.id === selectedPeerId);
                if (peer) {
                    await sendFilesToPeer(peer, items);
                    return;
                }
            }
            await uploadBatch(items, "/api/outbox/upload", {});
        } else {
            await sendFilesToHost(items);
        }
    }

    async function sendFilesToPeer(peer, items) {
        const feedback = $("uploadFeedback");
        showFeedback(feedback, `Kapcsolódás ide: ${peer.name}…`);

        const reqRes = await fetch("/api/peers/request", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
                peerId: peer.id,
                files: items.map((i) => ({ name: i.relativePath, size: i.file.size })),
            }),
        });
        const reqData = await reqRes.json().catch(() => ({}));
        if (!reqRes.ok) {
            showFeedback(feedback, reqData.error || `Nem sikerült elérni a(z) ${peer.name} gépet.`);
            return;
        }

        let transferId = reqData.id;
        let uploadToken = reqData.uploadToken || "";

        if (reqData.status === "pending") {
            showFeedback(feedback, `Jóváhagyásra vár a(z) ${peer.name} gépen… Kérlek, fogadd el a másik PC-n!`);
            const decision = await waitForPeerApproval(peer.id, transferId);
            if (!decision || decision.status !== "approved") {
                showFeedback(feedback, `A(z) ${peer.name} gépen elutasították a küldést.`);
                return;
            }
            uploadToken = decision.uploadToken || "";
        }

        hideFeedback(feedback);
        await uploadBatch(items, "/api/peers/send-file", {
            peerId: peer.id,
            transferId,
            uploadToken,
        });
    }

    async function waitForPeerApproval(peerId, transferId) {
        for (let i = 0; i < 180; i++) {
            await new Promise((r) => setTimeout(r, 1000));
            const res = await fetch(`/api/peers/status?peerId=${encodeURIComponent(peerId)}&id=${encodeURIComponent(transferId)}`);
            if (!res.ok) return null;
            const data = await res.json();
            if (data.status === "approved" || data.status === "rejected") return data;
        }
        return null;
    }

    async function sendFilesToHost(items) {
        let transferId = "";
        const feedback = $("uploadFeedback");

        if (!appState.quickSave) {
            showFeedback(feedback, "Jóváhagyás kérése a fő számítógépen… Kérlek, fogadd el a PC-n!");
            const reqRes = await fetch("/api/transfer/request", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({
                    senderName: detectClientName(),
                    files: items.map((i) => ({ name: i.relativePath, size: i.file.size })),
                }),
            });
            const reqData = await reqRes.json();
            if (!reqRes.ok) {
                showFeedback(feedback, reqData.error || "A küldési kérelem sikertelen.");
                return;
            }
            transferId = reqData.id;

            if (reqData.status === "pending") {
                const approved = await waitForApproval(transferId);
                if (!approved) {
                    showFeedback(feedback, "A fő számítógépen elutasították a küldést.");
                    return;
                }
            }
        }

        hideFeedback(feedback);
        await uploadBatch(items, "/api/upload", { transferId });
    }

    async function waitForApproval(transferId) {
        for (let i = 0; i < 180; i++) {
            await new Promise((r) => setTimeout(r, 1000));
            const res = await fetch(`/api/transfer/status?id=${encodeURIComponent(transferId)}`);
            if (!res.ok) return false;
            const data = await res.json();
            if (data.status === "approved") return true;
            if (data.status === "rejected") return false;
        }
        return false;
    }

    async function uploadBatch(items, baseEndpoint, extraParams) {
        uploadCancelled = false;
        const totalBytes = items.reduce((sum, i) => sum + i.file.size, 0);
        let uploadedBeforeCurrent = 0;
        const startTime = Date.now();

        $("uploadProgressBox").classList.remove("hidden");
        $("liveTransferBadge").classList.remove("hidden");
        const feedback = $("uploadFeedback");
        hideFeedback(feedback);

        try {
            for (let idx = 0; idx < items.length; idx++) {
                if (uploadCancelled) break;
                const item = items[idx];

                const label = `${idx + 1}/${items.length}: ${item.relativePath}`;
                $("uploadFileName").textContent = label;
                $("uploadFileName").title = label;

                const params = new URLSearchParams();
                params.set("relativePath", item.relativePath);
                if (extraParams) {
                    Object.entries(extraParams).forEach(([k, v]) => {
                        if (v) params.set(k, v);
                    });
                }
                params.set("senderName", detectClientName());

                await uploadSingleFile(`${baseEndpoint}?${params.toString()}`, item.file, (loaded) => {
                    const currentTotal = uploadedBeforeCurrent + loaded;
                    const pct = totalBytes > 0 ? Math.min(100, Math.round((currentTotal / totalBytes) * 100)) : 100;
                    const elapsedSec = Math.max(0.2, (Date.now() - startTime) / 1000);
                    const speed = currentTotal / elapsedSec;

                    $("uploadBar").style.width = `${pct}%`;
                    $("uploadStats").textContent = `${pct}% · ${formatBytes(speed)}/s`;
                    $("uploadDetail").textContent = `${formatBytes(currentTotal)} / ${formatBytes(totalBytes)}`;
                });

                uploadedBeforeCurrent += item.file.size;
            }

            if (uploadCancelled) {
                showFeedback(feedback, "Az átvitel megszakítva.");
            } else {
                showFeedback(feedback, `Sikeresen elküldve: ${items.length} fájl (${formatBytes(totalBytes)}).`);
            }
        } catch (err) {
            if (!uploadCancelled) {
                showFeedback(feedback, `Átviteli hiba: ${err.message}`);
            }
        } finally {
            activeXHR = null;
            $("uploadProgressBox").classList.add("hidden");
            $("liveTransferBadge").classList.add("hidden");
            $("uploadBar").style.width = "0%";
            $("fileInput").value = "";
            $("folderInput").value = "";
            await refreshState();
        }
    }

    function uploadSingleFile(url, file, onProgress) {
        return new Promise((resolve, reject) => {
            const xhr = new XMLHttpRequest();
            activeXHR = xhr;
            xhr.open("POST", url, true);

            xhr.upload.onprogress = (ev) => {
                if (ev.lengthComputable) {
                    onProgress(ev.loaded);
                }
            };

            xhr.onload = () => {
                if (xhr.status >= 200 && xhr.status < 300) {
                    onProgress(file.size);
                    resolve();
                } else {
                    let msg = `HTTP ${xhr.status}`;
                    try {
                        const errJson = JSON.parse(xhr.responseText);
                        if (errJson.error) msg = errJson.error;
                    } catch (_) {}
                    reject(new Error(msg));
                }
            };

            xhr.onerror = () => reject(new Error("Megszakadt a hálózati kapcsolat."));
            xhr.onabort = () => reject(new Error("Megszakítva."));

            const formData = new FormData();
            formData.append("file", file, file.name);
            xhr.send(formData);
        });
    }

    async function collectDroppedItems(dataTransfer) {
        const result = [];
        const items = Array.from(dataTransfer.items || []);

        async function traverseEntry(entry, prefix) {
            if (entry.isFile) {
                await new Promise((resolve) => {
                    entry.file((file) => {
                        result.push({
                            file,
                            relativePath: prefix ? `${prefix}/${file.name}` : file.name,
                        });
                        resolve();
                    }, () => resolve());
                });
            } else if (entry.isDirectory) {
                const reader = entry.createReader();
                const dirPath = prefix ? `${prefix}/${entry.name}` : entry.name;
                while (true) {
                    const entries = await new Promise((resolve) => reader.readEntries(resolve, () => resolve([])));
                    if (!entries || entries.length === 0) break;
                    for (const child of entries) {
                        await traverseEntry(child, dirPath);
                    }
                }
            }
        }

        let usedEntries = false;
        for (const item of items) {
            if (typeof item.webkitGetAsEntry === "function") {
                const entry = item.webkitGetAsEntry();
                if (entry) {
                    usedEntries = true;
                    await traverseEntry(entry, "");
                }
            }
        }

        if (!usedEntries) {
            for (const file of Array.from(dataTransfer.files || [])) {
                result.push({ file, relativePath: file.name });
            }
        }
        return result;
    }

    // ==================== DEDIKÁLT MODAL ABLAK ====================

    let modalInputMode = false;

    function showModal({ title, message, detailsHtml = "", confirmText = "Rendben", cancelText = "Mégse", danger = false }) {
        return new Promise((resolve) => {
            modalInputMode = false;
            modalResolve = resolve;
            $("modalTitle").textContent = title || "Megerősítés";
            $("modalMessage").textContent = message || "";
            $("modalInputWrap").classList.add("hidden");

            const detailsEl = $("modalDetails");
            if (detailsHtml) {
                detailsEl.innerHTML = detailsHtml;
                detailsEl.classList.remove("hidden");
            } else {
                detailsEl.innerHTML = "";
                detailsEl.classList.add("hidden");
            }

            const confirmBtn = $("modalConfirmBtn");
            confirmBtn.textContent = confirmText;
            confirmBtn.className = danger ? "btn btn-danger" : "btn btn-primary";

            const cancelBtn = $("modalCancelBtn");
            cancelBtn.textContent = cancelText;
            cancelBtn.classList.toggle("hidden", !cancelText);

            $("modalIconBox").classList.toggle("icon-box-danger", danger);
            $("appModal").classList.remove("hidden");
            confirmBtn.focus();
        });
    }

    function showPromptModal({ title, message, value = "", placeholder = "", confirmText = "Mentés", cancelText = "Mégse" }) {
        return new Promise((resolve) => {
            modalInputMode = true;
            modalResolve = resolve;
            $("modalTitle").textContent = title || "Átnevezés";
            $("modalMessage").textContent = message || "";
            $("modalDetails").classList.add("hidden");
            $("modalDetails").innerHTML = "";

            const input = $("modalInput");
            input.value = value || "";
            input.placeholder = placeholder || "";
            $("modalInputWrap").classList.remove("hidden");

            const confirmBtn = $("modalConfirmBtn");
            confirmBtn.textContent = confirmText;
            confirmBtn.className = "btn btn-primary";

            const cancelBtn = $("modalCancelBtn");
            cancelBtn.textContent = cancelText;
            cancelBtn.classList.remove("hidden");

            $("modalIconBox").classList.remove("icon-box-danger");
            $("appModal").classList.remove("hidden");
            input.focus();
            input.select();
        });
    }

    function closeModal(confirmed) {
        if (!modalResolve) return;
        const fn = modalResolve;
        const isInput = modalInputMode;
        modalResolve = null;
        modalInputMode = false;
        $("appModal").classList.add("hidden");
        if (isInput) {
            fn(confirmed ? $("modalInput").value.trim() : null);
        } else {
            fn(Boolean(confirmed));
        }
    }

    async function handleHostPickFolder() {
        const btn = $("pickFolderBtn");
        const feedback = $("uploadFeedback");
        btn.disabled = true;
        btn.textContent = "Mappa választása…";
        try {
            const pickRes = await fetch("/api/host/pick-send-folder", { method: "POST" });
            const info = await pickRes.json();
            if (!pickRes.ok) {
                showFeedback(feedback, info.error || "A mappa kiválasztása sikertelen.");
                return;
            }
            if (info.cancelled) return;

            if (!info.fileCount || info.fileCount === 0) {
                await showModal({
                    title: "Üres mappa",
                    message: `A(z) „${info.folderName}” mappa nem tartalmaz küldhető fájlokat.`,
                    confirmText: "Rendben",
                    cancelText: "",
                });
                return;
            }

            const activePeer = selectedPeerId
                ? (appState.peers || []).find((p) => p.id === selectedPeerId)
                : null;
            const targetLabel = activePeer
                ? `a(z) ${activePeer.name} számítógépre`
                : "megosztásra (Telefon / Böngésző)";

            const sampleHtml = (info.sampleFiles || []).map((f) =>
                `<div>• ${escapeHtml(f.name)} <span class="muted-text">(${formatBytes(f.size)})</span></div>`
            ).join("") + (info.fileCount > (info.sampleFiles || []).length
                ? `<div class="muted-text">… és még ${info.fileCount - info.sampleFiles.length} további fájl</div>`
                : "");

            const confirmed = await showModal({
                title: "Mappa küldése",
                message: `Elküldöd a(z) „${info.folderName}” mappát (${info.fileCount} fájl, ${formatBytes(info.totalSize)}) ${targetLabel}?`,
                detailsHtml: sampleHtml,
                confirmText: activePeer ? "Küldés" : "Megosztás",
                cancelText: "Mégse",
            });
            if (!confirmed) return;

            $("liveTransferBadge").classList.remove("hidden");

            if (!activePeer) {
                hideFeedback(feedback);
                const res = await fetch("/api/host/send-folder-share", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ path: info.path }),
                });
                const data = await res.json().catch(() => ({}));
                if (!res.ok) {
                    showFeedback(feedback, data.error || "A mappa megosztása sikertelen.");
                } else {
                    await trackHostJob(data.jobId, `Mappa megosztva: ${info.folderName} (${info.fileCount} fájl, ${formatBytes(info.totalSize)}).`);
                }
                await refreshState();
                return;
            }

            showFeedback(feedback, `Kapcsolódás ide: ${activePeer.name}…`);
            const reqRes = await fetch("/api/host/send-folder-p2p-request", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ path: info.path, peerId: activePeer.id }),
            });
            const reqData = await reqRes.json().catch(() => ({}));
            if (!reqRes.ok) {
                showFeedback(feedback, reqData.error || `Nem sikerült elérni a(z) ${activePeer.name} gépet.`);
                return;
            }

            let uploadToken = reqData.uploadToken || "";
            if (reqData.status === "pending") {
                showFeedback(feedback, `Jóváhagyásra vár a(z) ${activePeer.name} gépen… Kérlek, fogadd el a másik PC-n!`);
                const decision = await waitForPeerApproval(activePeer.id, reqData.id);
                if (!decision || decision.status !== "approved") {
                    showFeedback(feedback, `A(z) ${activePeer.name} gépen elutasították a mappa fogadását.`);
                    return;
                }
                uploadToken = decision.uploadToken || "";
            }

            hideFeedback(feedback);
            const execRes = await fetch("/api/host/send-folder-p2p-exec", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({
                    path: info.path,
                    peerId: activePeer.id,
                    transferId: reqData.id,
                    uploadToken,
                }),
            });
            const execData = await execRes.json().catch(() => ({}));
            if (!execRes.ok) {
                showFeedback(feedback, execData.error || "Hiba a mappa küldése közben.");
            } else {
                await trackHostJob(execData.jobId, `Sikeresen elküldve a(z) ${activePeer.name} gépre: ${info.folderName} (${info.fileCount} fájl, ${formatBytes(info.totalSize)}).`);
            }
            await refreshState();
        } finally {
            activeHostJobId = null;
            $("uploadProgressBox").classList.add("hidden");
            $("liveTransferBadge").classList.add("hidden");
            $("uploadBar").style.width = "0%";
            btn.disabled = false;
            btn.textContent = "Mappa választása";
        }
    }

    async function trackHostJob(jobId, successMessage) {
        activeHostJobId = jobId;
        const feedback = $("uploadFeedback");
        const startTime = Date.now();
        $("uploadProgressBox").classList.remove("hidden");
        $("uploadBar").style.width = "0%";
        $("uploadStats").textContent = "0%";
        $("uploadFileName").textContent = "Mappa küldésének indítása…";
        $("uploadDetail").textContent = "Előkészítés…";

        while (true) {
            await new Promise((r) => setTimeout(r, 200));
            const res = await fetch(`/api/host/job-status?id=${encodeURIComponent(jobId)}`);
            if (!res.ok) {
                showFeedback(feedback, "Megszakadt a haladás követése.");
                return;
            }
            const st = await res.json();
            const pct = st.totalBytes > 0 ? Math.min(100, Math.round((st.bytesSent / st.totalBytes) * 100)) : 100;
            const elapsedSec = Math.max(0.2, (Date.now() - startTime) / 1000);
            const speed = st.bytesSent / elapsedSec;

            if (st.currentFile) {
                const label = `${st.fileIndex}/${st.totalFiles}: ${st.currentFile}`;
                $("uploadFileName").textContent = label;
                $("uploadFileName").title = label;
            }
            $("uploadBar").style.width = `${pct}%`;
            $("uploadStats").textContent = `${pct}% · ${formatBytes(speed)}/s`;
            $("uploadDetail").textContent = `${formatBytes(st.bytesSent)} / ${formatBytes(st.totalBytes)}`;

            if (st.done) {
                if (st.cancelled) {
                    showFeedback(feedback, "A mappa küldése megszakítva.");
                } else if (st.error) {
                    showFeedback(feedback, `Átviteli hiba: ${st.error}`);
                } else {
                    showFeedback(feedback, successMessage);
                }
                return;
            }
        }
    }

    // ==================== ESEMÉNYKEZELŐK ====================

    function bindEvents() {
        // Fő navigációs fülek
        document.querySelectorAll(".nav-tab").forEach((btn) => {
            btn.addEventListener("click", () => switchTab(btn.dataset.tab));
        });

        // Napló megnyitása / vissza a Beállításokhoz
        $("openLogsBtn").addEventListener("click", () => switchTab("logs"));
        $("backToSettingsBtn").addEventListener("click", () => switchTab("settings"));

        // Küldés módváltó (Fájl/Mappa vs Szöveg/Link)
        document.querySelectorAll("[data-send-mode]").forEach((btn) => {
            btn.addEventListener("click", () => {
                const mode = btn.dataset.sendMode;
                document.querySelectorAll("[data-send-mode]").forEach((b) => b.classList.toggle("active", b === btn));
                $("sendModeFiles").classList.toggle("hidden", mode !== "files");
                $("sendModeText").classList.toggle("hidden", mode !== "text");
            });
        });

        // Belépés PIN-nel
        $("loginForm").addEventListener("submit", async (e) => {
            e.preventDefault();
            const pin = $("pinInput").value.trim();
            const errBox = $("loginError");
            errBox.classList.add("hidden");

            const res = await fetch("/api/auth/login", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ pin }),
            });
            if (!res.ok) {
                const data = await res.json().catch(() => ({}));
                errBox.textContent = data.error || "Hibás PIN-kód.";
                errBox.classList.remove("hidden");
                return;
            }
            $("pinInput").value = "";
            await checkAuthAndBoot();
        });

        // Kijelentkezés
        $("logoutBtn").addEventListener("click", async () => {
            await fetch("/api/auth/logout", { method: "POST" });
            if (eventSource) eventSource.close();
            await checkAuthAndBoot();
        });

        // Fájl- és mappaválasztó gombok
        $("pickFilesBtn").addEventListener("click", () => $("fileInput").click());
        $("pickFolderBtn").addEventListener("click", () => {
            if (appState && appState.isHost) {
                handleHostPickFolder();
            } else {
                $("folderInput").click();
            }
        });
        $("fileInput").addEventListener("change", (e) => handleSelectedFiles(e.target.files));
        $("folderInput").addEventListener("change", (e) => handleSelectedFiles(e.target.files));

        // Modal gombok és ESC / háttér kattintás
        $("modalConfirmBtn").addEventListener("click", () => closeModal(true));
        $("modalCancelBtn").addEventListener("click", () => closeModal(false));
        $("appModal").addEventListener("click", (e) => {
            if (e.target === $("appModal")) closeModal(false);
        });
        document.addEventListener("keydown", (e) => {
            if (!modalResolve) return;
            if (e.key === "Escape") closeModal(false);
            if (e.key === "Enter" && modalInputMode) {
                e.preventDefault();
                closeModal(true);
            }
        });

        // Drag & Drop
        const dz = $("dropZone");
        ["dragenter", "dragover"].forEach((ev) => {
            dz.addEventListener(ev, (e) => {
                e.preventDefault();
                dz.classList.add("drag-over");
            });
        });
        ["dragleave", "drop"].forEach((ev) => {
            dz.addEventListener(ev, (e) => {
                e.preventDefault();
                dz.classList.remove("drag-over");
            });
        });
        dz.addEventListener("drop", async (e) => {
            const items = await collectDroppedItems(e.dataTransfer);
            if (items.length === 0) return;
            await dispatchOutgoingItems(items);
        });

        // Cél-PC választó, átnevezés és keresés frissítése
        $("peerTargetList").addEventListener("click", async (e) => {
            const renameBtn = e.target.closest("[data-rename-peer]");
            if (renameBtn) {
                const peerId = renameBtn.dataset.renamePeer;
                const peer = (appState.peers || []).find((p) => p.id === peerId);
                if (!peer) return;
                const newAlias = await showPromptModal({
                    title: "Számítógép átnevezése",
                    message: `Adj meg egy saját becenevet a(z) ${peer.originalName || peer.name} (${peer.ip}) géphez! Üresen hagyva visszaáll az eredeti név.`,
                    value: peer.hasAlias ? peer.name : "",
                    placeholder: peer.originalName || "pl. Nappali laptop",
                    confirmText: "Mentés",
                });
                if (newAlias === null) return;
                await fetch("/api/peers/rename", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ peerId, alias: newAlias }),
                });
                await refreshState();
                return;
            }

            const btn = e.target.closest("[data-peer-target]");
            if (!btn) return;
            selectedPeerId = btn.dataset.peerTarget || "";
            renderPeersBar();
        });
        $("refreshPeersBtn").addEventListener("click", async () => {
            const btn = $("refreshPeersBtn");
            btn.disabled = true;
            try {
                await fetch("/api/peers/refresh", { method: "POST" });
                setTimeout(refreshState, 400);
            } finally {
                setTimeout(() => { btn.disabled = false; }, 600);
            }
        });

        // Feltöltés / mappaküldés megszakítása
        $("cancelUploadBtn").addEventListener("click", async () => {
            uploadCancelled = true;
            if (activeXHR) activeXHR.abort();
            if (activeHostJobId) {
                await fetch(`/api/host/job-cancel?id=${encodeURIComponent(activeHostJobId)}`, { method: "POST" });
            }
        });

        // ZIP letöltés és Outbox törlés
        const zipHandler = () => { window.location.href = "/api/outbox/download-zip"; };
        $("receiveZipBtn").addEventListener("click", zipHandler);
        $("sendZipBtn").addEventListener("click", zipHandler);

        $("clearOutboxBtn").addEventListener("click", async () => {
            const ok = await showModal({
                title: "Megosztott lista ürítése",
                message: "Biztosan eltávolítod az összes megosztásra készített fájlt a listából?",
                confirmText: "Ürítés",
                cancelText: "Mégse",
                danger: true,
            });
            if (!ok) return;
            await fetch("/api/outbox/clear", { method: "POST" });
            await refreshState();
        });
        $("sendSecondaryList").addEventListener("click", async (e) => {
            const btn = e.target.closest("[data-del-outbox]");
            if (!btn) return;
            await fetch(`/api/outbox/delete/${encodeURIComponent(btn.dataset.delOutbox)}`, { method: "DELETE" });
            await refreshState();
        });

        // Jóváhagyási gombok
        $("pendingRequestsContainer").addEventListener("click", async (e) => {
            const btn = e.target.closest("[data-decide-id]");
            if (!btn) return;
            await fetch("/api/transfer/decide", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({
                    id: btn.dataset.decideId,
                    approve: btn.dataset.approve === "true",
                }),
            });
            await refreshState();
        });

        // Hálózati adapter váltás + URL másolás + PIN újragenerálás
        $("adapterSelect").addEventListener("change", (e) => {
            selectedIP = e.target.value;
            updateQRAndUrl();
        });
        $("copyUrlBtn").addEventListener("click", () => {
            copyToClipboard($("connectUrlText").textContent, $("copyUrlBtn"));
        });
        $("regenPinBtn").addEventListener("click", async () => {
            await fetch("/api/settings/regenerate-pin", { method: "POST" });
            await refreshState();
        });

        // Mappa megnyitása Intézőben
        const openFolderHandler = async () => {
            await fetch("/api/system/open-folder", { method: "POST" });
        };
        $("openSaveDirBtn").addEventListener("click", openFolderHandler);
        $("settingsOpenFolderBtn").addEventListener("click", openFolderHandler);
        $("openTaskbarSettingsBtn").addEventListener("click", async () => {
            await fetch("/api/system/open-taskbar-settings", { method: "POST" });
        });

        // Natív Windows mappaválasztó
        $("browseFolderBtn").addEventListener("click", async () => {
            const btn = $("browseFolderBtn");
            btn.disabled = true;
            btn.textContent = "Megnyitás…";
            try {
                const res = await fetch("/api/system/pick-folder", { method: "POST" });
                const data = await res.json();
                if (res.ok && data.path) {
                    $("saveDirInput").value = data.path;
                }
            } finally {
                btn.disabled = false;
                btn.textContent = "Tallózás…";
            }
        });

        // Beállítások mentése
        $("saveSettingsBtn").addEventListener("click", async () => {
            const fb = $("settingsFeedback");
            const payload = {
                deviceName: $("deviceNameInput").value.trim(),
                saveDir: $("saveDirInput").value.trim(),
                quickSave: $("quickSaveCheckbox").checked,
                requirePin: $("requirePinCheckbox").checked,
                customPin: $("customPinInput").value.trim(),
                startWithWindows: $("startWithWindowsCheckbox").checked,
            };
            const res = await fetch("/api/settings", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify(payload),
            });
            const data = await res.json();
            if (!res.ok) {
                showFeedback(fb, `Hiba: ${data.error || "A mentés sikertelen."}`);
                return;
            }
            showFeedback(fb, "A beállítások sikeresen elmentve.");
            settingsInitialized = false;
            await refreshState();
        });

        // Üzenet küldése / ürítése / másolása
        $("messageForm").addEventListener("submit", async (e) => {
            e.preventDefault();
            const input = $("messageInput");
            const text = input.value.trim();
            if (!text) return;

            let res;
            if (appState && appState.isHost && selectedPeerId) {
                res = await fetch("/api/peers/send-message", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ peerId: selectedPeerId, text }),
                });
            } else {
                res = await fetch("/api/messages", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ text, senderName: detectClientName() }),
                });
            }
            if (res.ok) {
                input.value = "";
                await refreshState();
            }
        });

        const clearMessagesHandler = async () => {
            await fetch("/api/messages/clear", { method: "POST" });
            await refreshState();
        };
        $("clearReceiveMessagesBtn").addEventListener("click", clearMessagesHandler);
        $("clearSendMessagesBtn").addEventListener("click", clearMessagesHandler);

        const copyMsgHandler = (e) => {
            const btn = e.target.closest("[data-copy-msg]");
            if (!btn) return;
            copyToClipboard(btn.dataset.copyMsg, btn);
        };
        $("receiveMessagesList").addEventListener("click", copyMsgHandler);
        $("sendMessagesList").addEventListener("click", copyMsgHandler);

        // Társított eszközök átnevezése és visszavonása
        $("trustedDevicesList").addEventListener("click", async (e) => {
            const renameBtn = e.target.closest("[data-rename-trusted]");
            if (renameBtn) {
                const devId = renameBtn.dataset.renameTrusted;
                const dev = (appState.trustedDevices || []).find((d) => d.id === devId);
                if (!dev) return;
                const newName = await showPromptModal({
                    title: "Eszköz átnevezése",
                    message: `Adj meg egy beszédes nevet ennek az eszköznek (${dev.lastIp}):`,
                    value: dev.name,
                    placeholder: "pl. Krisztián telefonja",
                    confirmText: "Mentés",
                });
                if (!newName) return;
                await fetch("/api/trusted/rename", {
                    method: "POST",
                    headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ id: devId, name: newName }),
                });
                await refreshState();
                return;
            }

            const btn = e.target.closest("[data-revoke-trusted]");
            if (!btn) return;
            await fetch(`/api/trusted/delete/${encodeURIComponent(btn.dataset.revokeTrusted)}`, { method: "DELETE" });
            await refreshState();
        });
        $("clearTrustedBtn").addEventListener("click", async () => {
            const ok = await showModal({
                title: "Társított eszközök visszavonása",
                message: "Biztosan visszavonod az összes megjegyzett eszköz hozzáférését? Legközelebb újra QR-kóddal vagy PIN-nel kell belépniük.",
                confirmText: "Összes visszavonása",
                cancelText: "Mégse",
                danger: true,
            });
            if (!ok) return;
            await fetch("/api/trusted/clear", { method: "POST" });
            await refreshState();
        });

        // Napló ürítése
        $("clearLogsBtn").addEventListener("click", async () => {
            const ok = await showModal({
                title: "Naplónézet ürítése",
                message: "Biztosan törlöd az aktuális munkamenet naplóbejegyzéseit a nézetből?",
                confirmText: "Ürítés",
                cancelText: "Mégse",
                danger: true,
            });
            if (!ok) return;
            await fetch("/api/logs/clear", { method: "POST" });
            await refreshState();
        });
    }

    // ==================== SEGÉDFÜGGVÉNYEK ====================

    function detectClientName() {
        if (appState && appState.isHost) {
            return appState.deviceName || "Fő számítógép";
        }
        const ua = navigator.userAgent || "";
        if (/Android/i.test(ua)) return "Android telefon";
        if (/iPhone|iPad/i.test(ua)) return "iPhone / iPad";
        if (/Windows/i.test(ua)) return "Windows PC";
        return "Böngésző kliens";
    }

    function copyToClipboard(text, buttonEl) {
        const done = () => {
            if (!buttonEl) return;
            const orig = buttonEl.textContent;
            buttonEl.textContent = "Másolva!";
            setTimeout(() => { buttonEl.textContent = orig; }, 1400);
        };
        if (navigator.clipboard && window.isSecureContext) {
            navigator.clipboard.writeText(text).then(done).catch(() => fallbackCopy(text, done));
        } else {
            fallbackCopy(text, done);
        }
    }

    function fallbackCopy(text, cb) {
        const ta = document.createElement("textarea");
        ta.value = text;
        ta.style.position = "fixed";
        ta.style.opacity = "0";
        document.body.appendChild(ta);
        ta.select();
        try { document.execCommand("copy"); } catch (_) {}
        document.body.removeChild(ta);
        if (cb) cb();
    }

    function showFeedback(el, text) {
        el.textContent = text;
        el.classList.remove("hidden");
    }

    function hideFeedback(el) {
        el.textContent = "";
        el.classList.add("hidden");
    }

    function formatBytes(bytes) {
        if (!bytes || bytes < 0) return "0 B";
        const units = ["B", "KB", "MB", "GB", "TB"];
        let i = 0;
        let val = bytes;
        while (val >= 1024 && i < units.length - 1) {
            val /= 1024;
            i++;
        }
        return `${i === 0 ? val : val.toFixed(1)} ${units[i]}`;
    }

    function formatTime(iso) {
        if (!iso) return "";
        const d = new Date(iso);
        return d.toLocaleTimeString("hu-HU", { hour: "2-digit", minute: "2-digit" });
    }

    function formatTimeFull(iso) {
        if (!iso) return "";
        const d = new Date(iso);
        return d.toLocaleTimeString("hu-HU", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
    }

    function formatDateTime(iso) {
        if (!iso) return "";
        const d = new Date(iso);
        return d.toLocaleString("hu-HU", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
    }

    function escapeHtml(str) {
        return String(str || "")
            .replace(/&/g, "&amp;")
            .replace(/</g, "&lt;")
            .replace(/>/g, "&gt;")
            .replace(/"/g, "&quot;");
    }

    function escapeAttr(str) {
        return escapeHtml(str).replace(/'/g, "&#39;");
    }

    function linkify(text) {
        const escaped = escapeHtml(text);
        return escaped.replace(/(https?:\/\/[^\s<]+)/g, '<a href="$1" target="_blank" rel="noopener noreferrer">$1</a>');
    }

    document.addEventListener("DOMContentLoaded", init);
})();
