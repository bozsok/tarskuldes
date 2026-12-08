package hu.tarskuldes.app

import android.content.Context
import android.net.wifi.WifiManager
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.Inet4Address
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.NetworkInterface
import java.util.concurrent.ConcurrentHashMap

class DiscoveryManager(
    private val context: Context,
    private val prefs: AppPrefs,
    private val httpPort: Int,
    private val appVersion: String
) {
    companion object {
        const val DISCOVERY_PORT = 33030
        private const val ANNOUNCE_INTERVAL_MS = 3000L
        private const val PEER_TTL_MS = 12000L
    }

    private val rawPeers = ConcurrentHashMap<String, Peer>()
    private val manualPeers = ConcurrentHashMap<String, Peer>()
    private val _peers = MutableStateFlow<List<Peer>>(emptyList())
    val peers: StateFlow<List<Peer>> = _peers

    private var socket: DatagramSocket? = null
    private var multicastLock: WifiManager.MulticastLock? = null
    private var listenJob: Job? = null
    private var announceJob: Job? = null
    private var cleanupJob: Job? = null

    fun start(scope: CoroutineScope) {
        stop()

        try {
            val wm = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            multicastLock = wm?.createMulticastLock("tarskuldes_discovery")?.apply {
                setReferenceCounted(false)
                acquire()
            }
        } catch (_: Exception) {
        }

        try {
            val s = DatagramSocket(null).apply {
                reuseAddress = true
                broadcast = true
                bind(InetSocketAddress(DISCOVERY_PORT))
            }
            socket = s

            listenJob = scope.launch(Dispatchers.IO) {
                val buf = ByteArray(2048)
                while (isActive && !s.isClosed) {
                    try {
                        val packet = DatagramPacket(buf, buf.size)
                        s.receive(packet)
                        val jsonStr = String(packet.data, 0, packet.length, Charsets.UTF_8)
                        handlePacket(jsonStr, packet.address.hostAddress ?: continue)
                    } catch (_: Exception) {
                        if (s.isClosed) break
                    }
                }
            }
        } catch (_: Exception) {
        }

        announceJob = scope.launch(Dispatchers.IO) {
            while (isActive) {
                sendBeacon(bye = false)
                delay(ANNOUNCE_INTERVAL_MS)
            }
        }

        cleanupJob = scope.launch(Dispatchers.IO) {
            while (isActive) {
                delay(4000L)
                val now = System.currentTimeMillis()
                var changed = false
                val iter = rawPeers.entries.iterator()
                while (iter.hasNext()) {
                    val entry = iter.next()
                    if (now - entry.value.lastSeenMs > PEER_TTL_MS) {
                        iter.remove()
                        changed = true
                    }
                }
                if (changed) emitPeers()
            }
        }
    }

    fun announceNow(scope: CoroutineScope) {
        scope.launch(Dispatchers.IO) {
            sendBeacon(bye = false)
        }
    }

    fun addManualPeer(ip: String, port: Int = 3000, customName: String = ""): Peer {
        val cleanIp = ip.trim()
        val id = "manual:$cleanIp:$port"
        val orig = customName.trim().ifEmpty { cleanIp }
        val alias = prefs.getPeerAlias(id)
        val peer = Peer(
            id = id,
            originalName = orig,
            displayName = alias.ifEmpty { orig },
            hasAlias = alias.isNotEmpty(),
            ip = cleanIp,
            port = port,
            version = "kézi",
            lastSeenMs = Long.MAX_VALUE
        )
        manualPeers[id] = peer
        emitPeers()
        return peer
    }

    fun refreshAliases() {
        val updated = rawPeers.mapValues { (_, p) ->
            val alias = prefs.getPeerAlias(p.id)
            p.copy(
                displayName = alias.ifEmpty { p.originalName },
                hasAlias = alias.isNotEmpty()
            )
        }
        rawPeers.clear()
        rawPeers.putAll(updated)

        val updatedManual = manualPeers.mapValues { (_, p) ->
            val alias = prefs.getPeerAlias(p.id)
            p.copy(
                displayName = alias.ifEmpty { p.originalName },
                hasAlias = alias.isNotEmpty()
            )
        }
        manualPeers.clear()
        manualPeers.putAll(updatedManual)
        emitPeers()
    }

    fun stop() {
        // Elköszönő csomag unicast + broadcast címre
        try {
            sendBeacon(bye = true)
            Thread.sleep(35)
            sendBeacon(bye = true)
        } catch (_: Exception) {
        }

        listenJob?.cancel()
        announceJob?.cancel()
        cleanupJob?.cancel()
        listenJob = null
        announceJob = null
        cleanupJob = null

        try {
            socket?.close()
        } catch (_: Exception) {
        }
        socket = null

        try {
            if (multicastLock?.isHeld == true) {
                multicastLock?.release()
            }
        } catch (_: Exception) {
        }
        multicastLock = null
    }

    private fun handlePacket(jsonStr: String, senderIp: String) {
        val obj = try {
            JSONObject(jsonStr)
        } catch (_: Exception) {
            return
        }
        if (obj.optString("app") != "tarskuldes") return
        val id = obj.optString("id")
        if (id.isBlank() || id == prefs.deviceId) return

        if (obj.optBoolean("bye", false)) {
            if (rawPeers.remove(id) != null) {
                emitPeers()
            }
            return
        }

        val port = obj.optInt("port", 0)
        if (port <= 0) return

        val origName = obj.optString("name").ifBlank { senderIp }
        val alias = prefs.getPeerAlias(id)
        val display = alias.ifEmpty { origName }
        val version = obj.optString("version", "")

        val prev = rawPeers[id]
        val peer = Peer(
            id = id,
            originalName = origName,
            displayName = display,
            hasAlias = alias.isNotEmpty(),
            ip = senderIp,
            port = port,
            version = version,
            lastSeenMs = System.currentTimeMillis()
        )
        rawPeers[id] = peer

        if (prev == null || prev.displayName != peer.displayName || prev.ip != peer.ip || prev.port != peer.port) {
            emitPeers()
        }
    }

    private fun sendBeacon(bye: Boolean) {
        val obj = JSONObject().apply {
            put("app", "tarskuldes")
            put("version", appVersion)
            put("id", prefs.deviceId)
            put("name", prefs.deviceName)
            put("port", httpPort)
            if (bye) put("bye", true)
        }
        val payload = obj.toString().toByteArray(Charsets.UTF_8)

        val targets = linkedSetOf<InetAddress>()
        targets.addAll(broadcastTargets())
        if (bye) {
            rawPeers.values.forEach { p ->
                try {
                    targets.add(InetAddress.getByName(p.ip))
                } catch (_: Exception) {
                }
            }
        }

        for (addr in targets) {
            try {
                DatagramSocket().use { ds ->
                    ds.broadcast = true
                    ds.send(DatagramPacket(payload, payload.size, addr, DISCOVERY_PORT))
                }
            } catch (_: Exception) {
            }
        }
    }

    private fun emitPeers() {
        val byIp = linkedMapOf<String, Peer>()
        manualPeers.values.forEach { byIp[it.ip] = it }
        rawPeers.values.forEach { byIp[it.ip] = it }
        _peers.value = byIp.values.sortedWith(compareBy({ it.displayName.lowercase() }, { it.ip }))
    }

    private fun broadcastTargets(): List<InetAddress> {
        val list = mutableListOf<InetAddress>()
        try {
            val ifaces = NetworkInterface.getNetworkInterfaces()
            while (ifaces != null && ifaces.hasMoreElements()) {
                val iface = ifaces.nextElement()
                if (!iface.isUp || iface.isLoopback) continue
                for (ia in iface.interfaceAddresses) {
                    val bcast = ia.broadcast
                    if (bcast is Inet4Address) {
                        list.add(bcast)
                    }
                }
            }
        } catch (_: Exception) {
        }
        try {
            list.add(InetAddress.getByName("255.255.255.255"))
        } catch (_: Exception) {
        }
        return list
    }

    fun getLocalIpAddress(): String {
        try {
            val ifaces = NetworkInterface.getNetworkInterfaces()
            while (ifaces != null && ifaces.hasMoreElements()) {
                val iface = ifaces.nextElement()
                if (!iface.isUp || iface.isLoopback) continue
                val addrs = iface.inetAddresses
                while (addrs.hasMoreElements()) {
                    val addr = addrs.nextElement()
                    if (addr is Inet4Address && !addr.isLoopbackAddress && !addr.isLinkLocalAddress) {
                        return addr.hostAddress ?: ""
                    }
                }
            }
        } catch (_: Exception) {
        }
        return "Nincs Wi-Fi kapcsolat"
    }
}
