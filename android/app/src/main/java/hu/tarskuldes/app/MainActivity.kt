package hu.tarskuldes.app

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.OpenableColumns
import android.view.WindowManager
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Edit
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.documentfile.provider.DocumentFile
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private val CanvasBg = Color(0xFFEEF2F7)
private val SurfaceWhite = Color(0xFFFFFFFF)
private val InsetBg = Color(0xFFF4F7FB)
private val BorderDefault = Color(0xFFCBD5E1)
private val BorderSubtle = Color(0xFFE2E8F0)
private val TextPrimary = Color(0xFF0F172A)
private val TextSecondary = Color(0xFF475569)
private val TextMuted = Color(0xFF64748B)
private val Accent = Color(0xFF006A60)
private val AccentSubtle = Color(0xFFE0F5F2)
private val AccentText = Color(0xFF00544C)
private val SuccessFill = Color(0xFFDCFCE7)
private val SuccessText = Color(0xFF15803D)
private val Danger = Color(0xFFDC2626)

class MainActivity : ComponentActivity() {

    private lateinit var prefs: AppPrefs
    private lateinit var discovery: DiscoveryManager
    private lateinit var server: P2PServer
    private lateinit var client: P2PClient

    private val sharedIncomingUris = mutableStateListOf<SelectedUriItem>()
    private var sharedIncomingText = mutableStateOf("")

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.light(android.graphics.Color.WHITE, android.graphics.Color.WHITE),
            navigationBarStyle = SystemBarStyle.light(android.graphics.Color.WHITE, android.graphics.Color.WHITE)
        )

        prefs = AppPrefs(this)
        server = P2PServer(this, prefs, port = 3000)
        discovery = DiscoveryManager(this, prefs, httpPort = 3000, appVersion = "1.8.0")
        client = P2PClient(this, prefs)

        server.start(lifecycleScope)
        discovery.start(lifecycleScope)

        handleShareIntent(intent)

        setContent {
            MaterialTheme(
                colorScheme = lightColorScheme(
                    primary = Accent,
                    onPrimary = Color.White,
                    background = CanvasBg,
                    surface = SurfaceWhite,
                    onSurface = TextPrimary
                )
            ) {
                TarskuldesApp(
                    prefs = prefs,
                    discovery = discovery,
                    server = server,
                    client = client,
                    sharedUris = sharedIncomingUris,
                    sharedText = sharedIncomingText.value,
                    onKeepScreenOn = { keepOn ->
                        if (keepOn) {
                            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                        } else {
                            window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                        }
                    },
                    onClearShared = {
                        sharedIncomingUris.clear()
                        sharedIncomingText.value = ""
                    }
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleShareIntent(intent)
    }

    override fun onDestroy() {
        super.onDestroy()
        discovery.stop()
        server.stop()
    }

    private fun handleShareIntent(intent: Intent?) {
        if (intent == null) return
        when (intent.action) {
            Intent.ACTION_SEND -> {
                val text = intent.getStringExtra(Intent.EXTRA_TEXT)
                val uri = getParcelableUri(intent, Intent.EXTRA_STREAM)
                if (uri != null) {
                    val item = resolveUriItem(this, uri)
                    if (item != null) {
                        sharedIncomingUris.clear()
                        sharedIncomingUris.add(item)
                    }
                } else if (!text.isNullOrBlank()) {
                    sharedIncomingText.value = text
                }
            }
            Intent.ACTION_SEND_MULTIPLE -> {
                val uris = getParcelableUriList(intent, Intent.EXTRA_STREAM)
                if (!uris.isNullOrEmpty()) {
                    sharedIncomingUris.clear()
                    uris.forEach { u ->
                        resolveUriItem(this, u)?.let { sharedIncomingUris.add(it) }
                    }
                }
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun getParcelableUri(intent: Intent, key: String): Uri? {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            intent.getParcelableExtra(key, Uri::class.java)
        } else {
            intent.getParcelableExtra(key)
        }
    }

    @Suppress("DEPRECATION")
    private fun getParcelableUriList(intent: Intent, key: String): ArrayList<Uri>? {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            intent.getParcelableArrayListExtra(key, Uri::class.java)
        } else {
            intent.getParcelableArrayListExtra(key)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TarskuldesApp(
    prefs: AppPrefs,
    discovery: DiscoveryManager,
    server: P2PServer,
    client: P2PClient,
    sharedUris: List<SelectedUriItem>,
    sharedText: String,
    onKeepScreenOn: (Boolean) -> Unit,
    onClearShared: () -> Unit
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()

    val peers by discovery.peers.collectAsState()
    val pendingApprovals by server.pendingApprovals.collectAsState()
    val receivedFiles by server.receivedFiles.collectAsState()
    val messages by server.messages.collectAsState()
    val incomingProgress by server.incomingProgress.collectAsState()
    val outgoingProgress by client.outgoingProgress.collectAsState()

    var activeTab by remember { mutableStateOf("send") } // send, receive, settings
    var sendMode by remember { mutableStateOf("files") } // files, text
    var selectedPeerId by remember { mutableStateOf("") }
    var feedbackMsg by remember { mutableStateOf("") }
    var textToSend by remember { mutableStateOf("") }

    var renamePeerTarget by remember { mutableStateOf<Peer?>(null) }
    var renameAliasInput by remember { mutableStateOf("") }

    var showAddIpDialog by remember { mutableStateOf(false) }
    var manualIpInput by remember { mutableStateOf("") }
    var manualNameInput by remember { mutableStateOf("") }

    // Képernyő ébrentartása aktív átvitel közben (nagy fájloknál nem altatja el a Wi-Fi-t)
    LaunchedEffect(incomingProgress.active, outgoingProgress.active) {
        onKeepScreenOn(incomingProgress.active || outgoingProgress.active)
    }

    // Ha Megosztás menüből érkezett szöveg
    LaunchedEffect(sharedText) {
        if (sharedText.isNotBlank()) {
            textToSend = sharedText
            sendMode = "text"
            activeTab = "send"
        }
    }
    LaunchedEffect(sharedUris.size) {
        if (sharedUris.isNotEmpty()) {
            sendMode = "files"
            activeTab = "send"
        }
    }

    // Automatikus első peer kiválasztása
    LaunchedEffect(peers) {
        if (peers.isEmpty()) {
            selectedPeerId = ""
        } else if (selectedPeerId.isEmpty() || peers.none { it.id == selectedPeerId }) {
            selectedPeerId = peers.first().id
        }
    }

    // Automatikus váltás a Fogadás fülre beérkező átvitelnél vagy új fájlnál
    var prevIncomingActive by remember { mutableStateOf(false) }
    LaunchedEffect(incomingProgress.active) {
        if (incomingProgress.active && !prevIncomingActive) {
            activeTab = "receive"
        }
        prevIncomingActive = incomingProgress.active
    }

    var lastReceivedCount by remember { mutableIntStateOf(receivedFiles.size) }
    var flashingFileId by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(receivedFiles.size) {
        if (receivedFiles.size > lastReceivedCount && receivedFiles.isNotEmpty()) {
            activeTab = "receive"
            val newestId = receivedFiles.first().id
            flashingFileId = newestId
            delay(2800L)
            if (flashingFileId == newestId) flashingFileId = null
        }
        lastReceivedCount = receivedFiles.size
    }

    val selectedPeer = peers.firstOrNull { it.id == selectedPeerId }

    // Fájlválasztó (több fájl)
    val pickFilesLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenMultipleDocuments()
    ) { uris ->
        val peer = selectedPeer
        if (uris.isEmpty() || peer == null) return@rememberLauncherForActivityResult
        scope.launch {
            val items = withContext(Dispatchers.IO) {
                uris.mapNotNull { resolveUriItem(context, it) }
            }
            if (items.isEmpty()) return@launch
            val res = client.sendFiles(peer, items) { status -> feedbackMsg = status }
            feedbackMsg = res.fold(onSuccess = { it }, onFailure = { it.message ?: "Hiba történt." })
        }
    }

    // Mappaválasztó
    val pickFolderLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocumentTree()
    ) { treeUri ->
        val peer = selectedPeer
        if (treeUri == null || peer == null) return@rememberLauncherForActivityResult
        scope.launch {
            feedbackMsg = "Mappa beolvasása…"
            val items = withContext(Dispatchers.IO) {
                scanDocumentTree(context, treeUri)
            }
            if (items.isEmpty()) {
                feedbackMsg = "A kiválasztott mappa üres."
                return@launch
            }
            val res = client.sendFiles(peer, items) { status -> feedbackMsg = status }
            feedbackMsg = res.fold(onSuccess = { it }, onFailure = { it.message ?: "Hiba történt." })
        }
    }

    // Beérkező jóváhagyási modal ablak
    val firstPending = pendingApprovals.firstOrNull()
    if (firstPending != null) {
        AlertDialog(
            onDismissRequest = {},
            containerColor = SurfaceWhite,
            title = {
                Text("Beérkező fájlküldés", fontWeight = FontWeight.Bold, color = TextPrimary)
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        "${firstPending.senderName} (${firstPending.senderIp}) ${firstPending.files.size} fájlt szeretne küldeni (${formatBytes(firstPending.totalSize)}).",
                        fontSize = 13.sp,
                        color = TextSecondary
                    )
                    Surface(
                        color = InsetBg,
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(1.dp, BorderSubtle),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Column(modifier = Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            firstPending.files.take(8).forEach { f ->
                                Text(
                                    "• ${f.name} (${formatBytes(f.size)})",
                                    fontSize = 12.sp,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    color = TextPrimary
                                )
                            }
                            if (firstPending.files.size > 8) {
                                Text("… és még ${firstPending.files.size - 8} fájl", fontSize = 12.sp, color = TextMuted)
                            }
                        }
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = { server.decideApproval(firstPending.id, true) },
                    colors = ButtonDefaults.buttonColors(containerColor = Accent)
                ) {
                    Text("Elfogadás")
                }
            },
            dismissButton = {
                OutlinedButton(onClick = { server.decideApproval(firstPending.id, false) }) {
                    Text("Elutasítás", color = Danger)
                }
            }
        )
    }

    // Kézi IP-cím hozzáadása modal (Eduroam / UDP-blokkolt hálózathoz)
    if (showAddIpDialog) {
        AlertDialog(
            onDismissRequest = { showAddIpDialog = false },
            containerColor = SurfaceWhite,
            title = { Text("Gép hozzáadása IP alapján", fontWeight = FontWeight.Bold, color = TextPrimary) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "Ha a hálózat (pl. Eduroam) tiltja az automatikus keresést, add meg a PC helyi IP-címét:",
                        fontSize = 13.sp,
                        color = TextSecondary
                    )
                    OutlinedTextField(
                        value = manualIpInput,
                        onValueChange = { manualIpInput = it },
                        singleLine = true,
                        label = { Text("IP-cím (pl. 192.168.1.94)") },
                        modifier = Modifier.fillMaxWidth()
                    )
                    OutlinedTextField(
                        value = manualNameInput,
                        onValueChange = { manualNameInput = it },
                        singleLine = true,
                        label = { Text("Megjelenített név (opcionális)") },
                        placeholder = { Text("pl. Tanári PC") },
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        val ip = manualIpInput.trim()
                        if (ip.isNotEmpty()) {
                            val added = discovery.addManualPeer(ip = ip, port = 3000, customName = manualNameInput)
                            selectedPeerId = added.id
                            manualIpInput = ""
                            manualNameInput = ""
                            showAddIpDialog = false
                        }
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = Accent)
                ) {
                    Text("Hozzáadás")
                }
            },
            dismissButton = {
                TextButton(onClick = { showAddIpDialog = false }) {
                    Text("Mégse", color = TextSecondary)
                }
            }
        )
    }

    // Átnevezés / becenév modal ablak
    if (renamePeerTarget != null) {
        val target = renamePeerTarget!!
        AlertDialog(
            onDismissRequest = { renamePeerTarget = null },
            containerColor = SurfaceWhite,
            title = { Text("Eszköz átnevezése", fontWeight = FontWeight.Bold, color = TextPrimary) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "Adj meg saját becenevet a(z) ${target.originalName} (${target.ip}) géphez. Üresen hagyva visszaáll az eredeti név.",
                        fontSize = 13.sp,
                        color = TextSecondary
                    )
                    OutlinedTextField(
                        value = renameAliasInput,
                        onValueChange = { renameAliasInput = it },
                        singleLine = true,
                        placeholder = { Text(target.originalName) },
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        prefs.setPeerAlias(target.id, renameAliasInput)
                        discovery.refreshAliases()
                        renamePeerTarget = null
                    },
                    colors = ButtonDefaults.buttonColors(containerColor = Accent)
                ) {
                    Text("Mentés")
                }
            },
            dismissButton = {
                TextButton(onClick = { renamePeerTarget = null }) {
                    Text("Mégse", color = TextSecondary)
                }
            }
        )
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(CanvasBg)
    ) {
        // Felső fehér navigációs sáv (Küldés | Fogadás | Beállítások)
        Surface(
            color = SurfaceWhite,
            shadowElevation = 1.dp,
            modifier = Modifier
                .fillMaxWidth()
                .statusBarsPadding()
        ) {
            Column {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Surface(
                        color = InsetBg,
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(1.dp, BorderSubtle)
                    ) {
                        Row(modifier = Modifier.padding(3.dp), horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                            TabChip("Küldés", activeTab == "send", 0) { activeTab = "send" }
                            TabChip("Fogadás", activeTab == "receive", pendingApprovals.size) { activeTab = "receive" }
                            TabChip("Beállítások", activeTab == "settings", 0) { activeTab = "settings" }
                        }
                    }
                }
                HorizontalDivider(color = BorderSubtle)
            }
        }

        // Aktív nézet
        Column(
            modifier = Modifier
                .weight(1f)
                .verticalScroll(rememberScrollState())
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)
        ) {
            when (activeTab) {
                "send" -> {
                    // Cél eszköz kártya
                    AppCard {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Text("Cél eszköz", fontWeight = FontWeight.Bold, fontSize = 14.sp, color = TextPrimary)
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                OutlinedButton(
                                    onClick = { showAddIpDialog = true },
                                    shape = RoundedCornerShape(7.dp)
                                ) {
                                    Text("+ IP", fontSize = 12.sp, color = Accent, fontWeight = FontWeight.Bold)
                                }
                                OutlinedButton(
                                    onClick = { discovery.announceNow(scope) },
                                    shape = RoundedCornerShape(7.dp)
                                ) {
                                    Icon(Icons.Rounded.Refresh, contentDescription = null, modifier = Modifier.size(15.dp))
                                    Spacer(Modifier.width(4.dp))
                                    Text("Frissítés", fontSize = 12.sp)
                                }
                            }
                        }

                        Spacer(Modifier.height(10.dp))

                        if (peers.isEmpty()) {
                            Surface(
                                color = InsetBg,
                                shape = RoundedCornerShape(8.dp),
                                border = BorderStroke(1.dp, BorderSubtle),
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text(
                                    "Társküldés számítógépek keresése a helyi Wi-Fi hálózaton… Győződj meg róla, hogy a PC-n is fut a Társküldés!",
                                    fontSize = 12.5.sp,
                                    color = TextMuted,
                                    modifier = Modifier.padding(12.dp)
                                )
                            }
                        } else {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp)
                            ) {
                                peers.forEach { peer ->
                                    val isSel = peer.id == selectedPeerId
                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                        Surface(
                                            color = if (isSel) AccentSubtle else InsetBg,
                                            shape = RoundedCornerShape(8.dp),
                                            border = BorderStroke(1.dp, if (isSel) Accent else BorderDefault),
                                            modifier = Modifier.clickable { selectedPeerId = peer.id }
                                        ) {
                                            Row(
                                                modifier = Modifier.padding(horizontal = 11.dp, vertical = 8.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(6.dp)
                                            ) {
                                                Box(
                                                    modifier = Modifier
                                                        .size(7.dp)
                                                        .clip(CircleShape)
                                                        .background(SuccessText)
                                                )
                                                Text(
                                                    peer.displayName,
                                                    fontSize = 13.sp,
                                                    fontWeight = FontWeight.SemiBold,
                                                    color = if (isSel) AccentText else TextPrimary
                                                )
                                                Text(
                                                    peer.ip,
                                                    fontSize = 11.sp,
                                                    fontFamily = FontFamily.Monospace,
                                                    color = TextSecondary
                                                )
                                            }
                                        }
                                        IconButton(
                                            onClick = {
                                                renamePeerTarget = peer
                                                renameAliasInput = if (peer.hasAlias) peer.displayName else ""
                                            },
                                            modifier = Modifier.size(32.dp)
                                        ) {
                                            Icon(
                                                Icons.Rounded.Edit,
                                                contentDescription = "Átnevezés",
                                                tint = TextSecondary,
                                                modifier = Modifier.size(16.dp)
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Küldés kártya (Fájl/Mappa vagy Szöveg/Link)
                    AppCard {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Text(
                                if (selectedPeer != null) "Küldés ide: ${selectedPeer.displayName}" else "Küldés",
                                fontWeight = FontWeight.Bold,
                                fontSize = 14.5.sp,
                                color = TextPrimary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f)
                            )
                            Spacer(Modifier.width(8.dp))
                            Surface(
                                color = InsetBg,
                                shape = RoundedCornerShape(7.dp),
                                border = BorderStroke(1.dp, BorderSubtle)
                            ) {
                                Row(modifier = Modifier.padding(2.dp)) {
                                    SmallModeChip("Fájl", sendMode == "files") { sendMode = "files" }
                                    SmallModeChip("Szöveg", sendMode == "text") { sendMode = "text" }
                                }
                            }
                        }

                        Spacer(Modifier.height(12.dp))

                        if (sendMode == "files") {
                            // Ha Megosztás menüből érkeztek fájlok
                            if (sharedUris.isNotEmpty()) {
                                Surface(
                                    color = AccentSubtle,
                                    shape = RoundedCornerShape(8.dp),
                                    border = BorderStroke(1.dp, Accent),
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                        Text(
                                            "Megosztásra kész: ${sharedUris.size} fájl (${formatBytes(sharedUris.sumOf { it.size })})",
                                            fontWeight = FontWeight.Bold,
                                            fontSize = 13.sp,
                                            color = AccentText
                                        )
                                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            Button(
                                                enabled = selectedPeer != null && !outgoingProgress.active,
                                                onClick = {
                                                    val peer = selectedPeer ?: return@Button
                                                    val batch = sharedUris.toList()
                                                    scope.launch {
                                                        val res = client.sendFiles(peer, batch) { feedbackMsg = it }
                                                        feedbackMsg = res.fold(onSuccess = { onClearShared(); it }, onFailure = { it.message ?: "Hiba" })
                                                    }
                                                },
                                                colors = ButtonDefaults.buttonColors(containerColor = Accent)
                                            ) {
                                                Text("Küldés most")
                                            }
                                            OutlinedButton(onClick = onClearShared) {
                                                Text("Mégse", color = TextSecondary)
                                            }
                                        }
                                    }
                                }
                                Spacer(Modifier.height(10.dp))
                            }

                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(10.dp)
                            ) {
                                Button(
                                    enabled = selectedPeer != null && !outgoingProgress.active,
                                    onClick = { pickFilesLauncher.launch(arrayOf("*/*")) },
                                    colors = ButtonDefaults.buttonColors(containerColor = Accent),
                                    shape = RoundedCornerShape(8.dp),
                                    modifier = Modifier.weight(1f)
                                ) {
                                    Text("Fájlok választása")
                                }
                                OutlinedButton(
                                    enabled = selectedPeer != null && !outgoingProgress.active,
                                    onClick = { pickFolderLauncher.launch(null) },
                                    shape = RoundedCornerShape(8.dp),
                                    modifier = Modifier.weight(1f)
                                ) {
                                    Text("Mappa választása", color = TextPrimary)
                                }
                            }

                            if (outgoingProgress.active) {
                                Spacer(Modifier.height(12.dp))
                                TransferProgressCard(
                                    progress = outgoingProgress,
                                    onCancel = { client.cancelTransfer() }
                                )
                            }
                        } else {
                            OutlinedTextField(
                                value = textToSend,
                                onValueChange = { textToSend = it },
                                placeholder = { Text("Írj vagy illessz be ide egy linket, szöveget…") },
                                minLines = 3,
                                modifier = Modifier.fillMaxWidth()
                            )
                            Spacer(Modifier.height(10.dp))
                            Button(
                                enabled = selectedPeer != null && textToSend.isNotBlank(),
                                onClick = {
                                    val peer = selectedPeer ?: return@Button
                                    val msg = textToSend.trim()
                                    scope.launch {
                                        val res = client.sendMessage(peer, msg)
                                        feedbackMsg = res.fold(
                                            onSuccess = {
                                                textToSend = ""
                                                onClearShared()
                                                it
                                            },
                                            onFailure = { it.message ?: "Küldési hiba." }
                                        )
                                    }
                                },
                                colors = ButtonDefaults.buttonColors(containerColor = Accent),
                                shape = RoundedCornerShape(8.dp),
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text("Szöveg küldése")
                            }
                        }

                        if (feedbackMsg.isNotBlank()) {
                            Spacer(Modifier.height(10.dp))
                            Surface(
                                color = AccentSubtle,
                                shape = RoundedCornerShape(8.dp),
                                border = BorderStroke(1.dp, Color(0xFFA7DFD7)),
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text(
                                    feedbackMsg,
                                    fontSize = 12.5.sp,
                                    color = AccentText,
                                    modifier = Modifier.padding(10.dp)
                                )
                            }
                        }
                    }
                }

                "receive" -> {
                    AppCard {
                        Text("Beérkezett fájlok", fontWeight = FontWeight.Bold, fontSize = 15.sp, color = TextPrimary)
                        Text(
                            "Mentési hely: Letöltések / Társküldés",
                            fontSize = 12.sp,
                            color = TextSecondary
                        )
                        Spacer(Modifier.height(12.dp))

                        if (incomingProgress.active) {
                            TransferProgressCard(progress = incomingProgress, onCancel = null)
                            Spacer(Modifier.height(12.dp))
                        }

                        if (receivedFiles.isEmpty()) {
                            Surface(
                                color = InsetBg,
                                shape = RoundedCornerShape(8.dp),
                                border = BorderStroke(1.dp, BorderSubtle),
                                modifier = Modifier.fillMaxWidth()
                            ) {
                                Text(
                                    "Még nem érkezett fájl ebben a munkamenetben.",
                                    fontSize = 12.5.sp,
                                    color = TextMuted,
                                    modifier = Modifier.padding(14.dp)
                                )
                            }
                        } else {
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                receivedFiles.forEach { f ->
                                    val isFlashing = f.id == flashingFileId
                                    var flashPhase by remember(f.id, isFlashing) { mutableStateOf(false) }
                                    LaunchedEffect(f.id, isFlashing) {
                                        if (isFlashing) {
                                            repeat(4) {
                                                flashPhase = true
                                                delay(320L)
                                                flashPhase = false
                                                delay(320L)
                                            }
                                        }
                                    }
                                    val bg by animateColorAsState(
                                        targetValue = if (flashPhase) Color(0xFFB8EDE5) else InsetBg,
                                        animationSpec = tween(250),
                                        label = "flashBg"
                                    )
                                    Surface(
                                        color = bg,
                                        shape = RoundedCornerShape(8.dp),
                                        border = BorderStroke(1.dp, if (flashPhase) Accent else BorderSubtle),
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clickable(enabled = f.contentUri != null) {
                                                f.contentUri?.let { uri ->
                                                    try {
                                                        val openIntent = Intent(Intent.ACTION_VIEW).apply {
                                                            setDataAndType(uri, f.mimeType)
                                                            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                                        }
                                                        context.startActivity(openIntent)
                                                    } catch (_: Exception) {
                                                        Toast.makeText(
                                                            context,
                                                            "Nincs telepített alkalmazás ehhez a fájltípushoz.",
                                                            Toast.LENGTH_SHORT
                                                        ).show()
                                                    }
                                                }
                                            }
                                    ) {
                                        Row(
                                            modifier = Modifier.padding(10.dp),
                                            horizontalArrangement = Arrangement.SpaceBetween,
                                            verticalAlignment = Alignment.CenterVertically
                                        ) {
                                            Column(modifier = Modifier.weight(1f)) {
                                                Text(
                                                    f.relativePath,
                                                    fontWeight = FontWeight.SemiBold,
                                                    fontSize = 13.sp,
                                                    color = TextPrimary,
                                                    maxLines = 2,
                                                    overflow = TextOverflow.Ellipsis
                                                )
                                                Text(
                                                    "${formatBytes(f.size)} · Feladó: ${f.sender} · ${formatTime(f.timestampMs)}",
                                                    fontSize = 11.5.sp,
                                                    color = TextSecondary
                                                )
                                            }
                                            Spacer(Modifier.width(8.dp))
                                            Surface(color = SuccessFill, shape = RoundedCornerShape(10.dp)) {
                                                Text(
                                                    "Mentve",
                                                    fontSize = 11.sp,
                                                    fontWeight = FontWeight.Bold,
                                                    color = SuccessText,
                                                    modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp)
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if (messages.isNotEmpty()) {
                        AppCard {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Text("Beérkezett szövegek és linkek", fontWeight = FontWeight.Bold, fontSize = 14.5.sp, color = TextPrimary)
                                TextButton(onClick = { server.clearMessages() }) {
                                    Text("Ürítés", color = TextSecondary, fontSize = 12.sp)
                                }
                            }
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                messages.forEach { m ->
                                    Surface(
                                        color = InsetBg,
                                        shape = RoundedCornerShape(8.dp),
                                        border = BorderStroke(1.dp, BorderSubtle),
                                        modifier = Modifier.fillMaxWidth()
                                    ) {
                                        Row(
                                            modifier = Modifier.padding(10.dp),
                                            verticalAlignment = Alignment.CenterVertically
                                        ) {
                                            Column(modifier = Modifier.weight(1f)) {
                                                Text(m.text, fontSize = 13.sp, color = TextPrimary)
                                                Text(
                                                    "${m.sender} · ${formatTime(m.timestampMs)}",
                                                    fontSize = 11.sp,
                                                    color = TextSecondary
                                                )
                                            }
                                            Spacer(Modifier.width(8.dp))
                                            OutlinedButton(
                                                onClick = {
                                                    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                                                    cm.setPrimaryClip(ClipData.newPlainText("Társküldés", m.text))
                                                    Toast.makeText(context, "Vágólapra másolva", Toast.LENGTH_SHORT).show()
                                                }
                                            ) {
                                                Text("Másolás", fontSize = 11.5.sp)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }

                "settings" -> {
                    var nameInput by remember { mutableStateOf(prefs.deviceName) }
                    var quickSaveState by remember { mutableStateOf(prefs.quickSave) }

                    AppCard {
                        Text("Azonosítás és profil", fontWeight = FontWeight.Bold, fontSize = 15.sp, color = TextPrimary)
                        Spacer(Modifier.height(10.dp))
                        OutlinedTextField(
                            value = nameInput,
                            onValueChange = { nameInput = it },
                            label = { Text("Saját eszköz neve") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                        Spacer(Modifier.height(10.dp))
                        Button(
                            onClick = {
                                prefs.deviceName = nameInput
                                discovery.announceNow(scope)
                                Toast.makeText(context, "Eszköznév elmentve", Toast.LENGTH_SHORT).show()
                            },
                            colors = ButtonDefaults.buttonColors(containerColor = Accent),
                            shape = RoundedCornerShape(8.dp)
                        ) {
                            Text("Név mentése")
                        }
                    }

                    AppCard {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text("Gyors mentés (Quick Save)", fontWeight = FontWeight.Bold, fontSize = 14.5.sp, color = TextPrimary)
                                Text(
                                    "A beérkező fájlok rákérdezés nélkül azonnal a Letöltések/Társküldés mappába mentődnek.",
                                    fontSize = 12.sp,
                                    color = TextSecondary
                                )
                            }
                            Spacer(Modifier.width(10.dp))
                            Switch(
                                checked = quickSaveState,
                                onCheckedChange = {
                                    quickSaveState = it
                                    prefs.quickSave = it
                                },
                                colors = SwitchDefaults.colors(checkedThumbColor = Color.White, checkedTrackColor = Accent)
                            )
                        }
                    }

                    AppCard {
                        Text("Hálózati állapot", fontWeight = FontWeight.Bold, fontSize = 14.5.sp, color = TextPrimary)
                        Spacer(Modifier.height(8.dp))
                        Text("Helyi IP-cím: ${discovery.getLocalIpAddress()}", fontSize = 13.sp, fontFamily = FontFamily.Monospace, color = TextSecondary)
                        Text("Fogadó port: 3000 (UDP felderítés: 33030)", fontSize = 12.5.sp, color = TextSecondary)
                        Text("Verzió: Társküldés Android v1.8.0", fontSize = 12.5.sp, color = TextMuted)
                    }
                }
            }
        }

        // Alsó állapotsor
        Surface(
            color = SurfaceWhite,
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
        ) {
            Column {
                HorizontalDivider(color = BorderSubtle)
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 14.dp, vertical = 7.dp),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Box(
                            modifier = Modifier
                                .size(7.dp)
                                .clip(CircleShape)
                                .background(if (peers.isNotEmpty()) SuccessText else TextMuted)
                        )
                        Text(
                            if (peers.isNotEmpty()) "${peers.size} eszköz elérhető" else "Várakozás eszközökre",
                            fontSize = 11.5.sp,
                            color = TextSecondary
                        )
                    }
                    Text("v1.8.0 · ${prefs.deviceName}", fontSize = 11.5.sp, color = AccentText, fontWeight = FontWeight.SemiBold)
                }
            }
        }
    }
}

@Composable
private fun AppCard(content: @Composable () -> Unit) {
    Surface(
        color = SurfaceWhite,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(1.dp, BorderDefault),
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(modifier = Modifier.padding(16.dp)) {
            content()
        }
    }
}

@Composable
private fun TabChip(label: String, active: Boolean, badgeCount: Int, onClick: () -> Unit) {
    Surface(
        color = if (active) SurfaceWhite else Color.Transparent,
        shape = RoundedCornerShape(6.dp),
        shadowElevation = if (active) 1.dp else 0.dp,
        modifier = Modifier.clickable(onClick = onClick)
    ) {
        Row(
            modifier = Modifier.padding(horizontal = 16.dp, vertical = 7.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(5.dp)
        ) {
            Text(
                label,
                fontSize = 13.sp,
                fontWeight = FontWeight.SemiBold,
                color = if (active) Accent else TextSecondary
            )
            if (badgeCount > 0) {
                Box(
                    modifier = Modifier
                        .clip(CircleShape)
                        .background(Accent)
                        .padding(horizontal = 6.dp, vertical = 1.dp)
                ) {
                    Text(badgeCount.toString(), fontSize = 10.sp, fontWeight = FontWeight.Bold, color = Color.White)
                }
            }
        }
    }
}

@Composable
private fun SmallModeChip(label: String, active: Boolean, onClick: () -> Unit) {
    Surface(
        color = if (active) SurfaceWhite else Color.Transparent,
        shape = RoundedCornerShape(5.dp),
        modifier = Modifier.clickable(onClick = onClick)
    ) {
        Text(
            label,
            fontSize = 12.sp,
            fontWeight = FontWeight.SemiBold,
            color = if (active) Accent else TextSecondary,
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp)
        )
    }
}

@Composable
private fun TransferProgressCard(progress: TransferProgress, onCancel: (() -> Unit)?) {
    val pct = if (progress.totalBytes > 0) {
        ((progress.bytesDone.toDouble() / progress.totalBytes.toDouble()) * 100.0).toInt().coerceIn(0, 100)
    } else 0
    val elapsedSec = maxOf(0.2, (System.currentTimeMillis() - progress.startedAtMs) / 1000.0)
    val speed = (progress.bytesDone / elapsedSec).toLong()

    Surface(
        color = AccentSubtle,
        shape = RoundedCornerShape(8.dp),
        border = BorderStroke(1.dp, Accent),
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(modifier = Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                val title = if (progress.totalFiles > 1) {
                    "${progress.fileIndex}/${progress.totalFiles}: ${progress.fileName}"
                } else progress.fileName
                Text(
                    title,
                    fontSize = 12.5.sp,
                    fontWeight = FontWeight.SemiBold,
                    color = TextPrimary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f)
                )
                Spacer(Modifier.width(8.dp))
                Text(
                    "$pct% · ${formatBytes(speed)}/s",
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Bold,
                    color = Accent
                )
            }

            LinearProgressIndicator(
                progress = { if (progress.totalBytes > 0) (pct / 100f) else 0.5f },
                color = Accent,
                trackColor = BorderSubtle,
                modifier = Modifier
                    .fillMaxWidth()
                    .height(7.dp)
                    .clip(RoundedCornerShape(99.dp))
            )

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically
            ) {
                val prefix = if (progress.isIncoming) "Feladó: ${progress.senderOrTarget} · " else ""
                Text(
                    "$prefix${formatBytes(progress.bytesDone)} / ${formatBytes(progress.totalBytes)}",
                    fontSize = 11.5.sp,
                    color = TextSecondary
                )
                if (onCancel != null) {
                    Button(
                        onClick = onCancel,
                        colors = ButtonDefaults.buttonColors(containerColor = Danger),
                        shape = RoundedCornerShape(6.dp)
                    ) {
                        Text("Megszakítás", fontSize = 11.5.sp)
                    }
                }
            }
        }
    }
}

private fun resolveUriItem(context: Context, uri: Uri): SelectedUriItem? {
    var name = "fajl_${System.currentTimeMillis()}"
    var size = 0L
    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)
        ?.use { cursor ->
            if (cursor.moveToFirst()) {
                val nameIdx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                val sizeIdx = cursor.getColumnIndex(OpenableColumns.SIZE)
                if (nameIdx >= 0 && !cursor.isNull(nameIdx)) name = cursor.getString(nameIdx)
                if (sizeIdx >= 0 && !cursor.isNull(sizeIdx)) size = cursor.getLong(sizeIdx)
            }
        }
    return SelectedUriItem(uri = uri, relativePath = name, size = size)
}

private fun scanDocumentTree(context: Context, treeUri: Uri): List<SelectedUriItem> {
    val root = DocumentFile.fromTreeUri(context, treeUri) ?: return emptyList()
    val rootName = root.name ?: "Mappa"
    val result = mutableListOf<SelectedUriItem>()

    fun walk(dir: DocumentFile, prefix: String) {
        for (child in dir.listFiles()) {
            val childName = child.name ?: continue
            val rel = "$prefix/$childName"
            if (child.isDirectory) {
                walk(child, rel)
            } else if (child.isFile) {
                result.add(SelectedUriItem(child.uri, rel, child.length()))
            }
        }
    }
    walk(root, rootName)
    return result
}
