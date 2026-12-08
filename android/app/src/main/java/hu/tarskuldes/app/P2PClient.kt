package hu.tarskuldes.app

import android.content.Context
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okio.BufferedSink
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

class P2PClient(
    private val context: Context,
    private val prefs: AppPrefs
) {
    private val shortClient = OkHttpClient.Builder()
        .connectTimeout(8, TimeUnit.SECONDS)
        .readTimeout(15, TimeUnit.SECONDS)
        .build()

    private val streamClient = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .writeTimeout(0, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.SECONDS)
        .build()

    private val _outgoingProgress = MutableStateFlow(TransferProgress())
    val outgoingProgress: StateFlow<TransferProgress> = _outgoingProgress

    @Volatile
    private var activeCall: Call? = null

    @Volatile
    private var cancelled = false

    fun cancelTransfer() {
        cancelled = true
        activeCall?.cancel()
    }

    suspend fun sendFiles(
        peer: Peer,
        items: List<SelectedUriItem>,
        onStatusText: (String) -> Unit
    ): Result<String> = withContext(Dispatchers.IO) {
        if (items.isEmpty()) return@withContext Result.failure(IllegalArgumentException("Nincs kijelölt fájl."))
        cancelled = false

        val totalBytes = items.sumOf { it.size }
        val filesJson = JSONArray()
        items.forEach { item ->
            filesJson.put(JSONObject().apply {
                put("name", item.relativePath)
                put("size", item.size)
            })
        }

        val reqPayload = JSONObject().apply {
            put("senderId", prefs.deviceId)
            put("senderName", prefs.deviceName)
            put("files", filesJson)
        }

        onStatusText("Kapcsolódás ide: ${peer.displayName}…")
        val reqUrl = "http://${peer.ip}:${peer.port}/api/p2p/request"
        val reqBody = reqPayload.toString().toRequestBody("application/json; charset=utf-8".toMediaType())

        val initRespJson = try {
            val call = shortClient.newCall(Request.Builder().url(reqUrl).post(reqBody).build())
            activeCall = call
            call.execute().use { resp ->
                if (!resp.isSuccessful) {
                    return@withContext Result.failure(IOException("A célgép elutasította a kérést (HTTP ${resp.code})."))
                }
                JSONObject(resp.body?.string().orEmpty())
            }
        } catch (e: Exception) {
            return@withContext Result.failure(IOException("A célgép nem érhető el: ${e.message}"))
        }

        val transferId = initRespJson.optString("id")
        var status = initRespJson.optString("status")
        var uploadToken = initRespJson.optString("uploadToken", "")

        if (status == "pending") {
            onStatusText("Jóváhagyásra vár a(z) ${peer.displayName} gépen…")
            var approved = false
            for (i in 0 until 180) {
                if (cancelled) return@withContext Result.failure(IOException("Megszakítva."))
                delay(1000L)
                val statusUrl = "http://${peer.ip}:${peer.port}/api/p2p/status?id=${URLEncoder.encode(transferId, "UTF-8")}"
                try {
                    shortClient.newCall(Request.Builder().url(statusUrl).get().build()).execute().use { resp ->
                        if (resp.isSuccessful) {
                            val stJson = JSONObject(resp.body?.string().orEmpty())
                            status = stJson.optString("status")
                            if (status == "approved") {
                                uploadToken = stJson.optString("uploadToken", "")
                                approved = true
                            } else if (status == "rejected") {
                                return@withContext Result.failure(IOException("A(z) ${peer.displayName} gépen elutasították a küldést."))
                            }
                        }
                    }
                } catch (_: Exception) {
                }
                if (approved) break
            }
            if (!approved) {
                return@withContext Result.failure(IOException("A jóváhagyás ideje lejárt."))
            }
        }

        val startedAt = System.currentTimeMillis()
        var sentBeforeCurrent = 0L
        var lastEmit = 0L

        try {
            items.forEachIndexed { idx, item ->
                if (cancelled) throw IOException("Megszakítva.")

                _outgoingProgress.value = TransferProgress(
                    active = true,
                    isIncoming = false,
                    senderOrTarget = peer.displayName,
                    fileName = item.relativePath,
                    fileIndex = idx + 1,
                    totalFiles = items.size,
                    bytesDone = sentBeforeCurrent,
                    totalBytes = totalBytes,
                    startedAtMs = startedAt
                )

                val fileBody = object : RequestBody() {
                    override fun contentType(): MediaType = "application/octet-stream".toMediaType()
                    override fun contentLength(): Long = if (item.size > 0) item.size else -1L
                    override fun writeTo(sink: BufferedSink) {
                        val stream = context.contentResolver.openInputStream(item.uri)
                            ?: throw IOException("Nem olvasható fájl: ${item.relativePath}")
                        stream.use { input ->
                            val buf = ByteArray(65536)
                            var fileSent = 0L
                            while (true) {
                                if (cancelled) throw IOException("Megszakítva.")
                                val n = input.read(buf)
                                if (n <= 0) break
                                sink.write(buf, 0, n)
                                fileSent += n
                                val now = System.currentTimeMillis()
                                if (now - lastEmit >= 160L) {
                                    lastEmit = now
                                    _outgoingProgress.value = _outgoingProgress.value.copy(
                                        bytesDone = sentBeforeCurrent + fileSent
                                    )
                                }
                            }
                        }
                    }
                }

                val fileNameOnly = item.relativePath.substringAfterLast('/')
                val multipart = MultipartBody.Builder()
                    .setType(MultipartBody.FORM)
                    .addFormDataPart("file", fileNameOnly, fileBody)
                    .build()

                val uploadUrl = "http://${peer.ip}:${peer.port}/api/p2p/upload" +
                    "?transferId=${URLEncoder.encode(transferId, "UTF-8")}" +
                    "&uploadToken=${URLEncoder.encode(uploadToken, "UTF-8")}" +
                    "&relativePath=${URLEncoder.encode(item.relativePath, "UTF-8")}" +
                    "&senderName=${URLEncoder.encode(prefs.deviceName, "UTF-8")}"

                val call = streamClient.newCall(Request.Builder().url(uploadUrl).post(multipart).build())
                activeCall = call
                call.execute().use { resp ->
                    if (!resp.isSuccessful) {
                        throw IOException("Feltöltési hiba (HTTP ${resp.code}).")
                    }
                }
                sentBeforeCurrent += item.size
            }

            Result.success("Sikeresen elküldve ide: ${peer.displayName} (${items.size} fájl, ${formatBytes(totalBytes)}).")
        } catch (e: Exception) {
            if (cancelled) {
                Result.failure(IOException("Az átvitel megszakítva."))
            } else {
                Result.failure(IOException("Átviteli hiba: ${e.message}"))
            }
        } finally {
            activeCall = null
            _outgoingProgress.value = TransferProgress()
        }
    }

    suspend fun sendMessage(peer: Peer, text: String): Result<String> = withContext(Dispatchers.IO) {
        val payload = JSONObject().apply {
            put("senderId", prefs.deviceId)
            put("senderName", prefs.deviceName)
            put("text", text)
        }
        val url = "http://${peer.ip}:${peer.port}/api/p2p/message"
        val body = payload.toString().toRequestBody("application/json; charset=utf-8".toMediaType())
        try {
            shortClient.newCall(Request.Builder().url(url).post(body).build()).execute().use { resp ->
                if (!resp.isSuccessful) {
                    return@withContext Result.failure(IOException("Küldési hiba (HTTP ${resp.code})."))
                }
            }
            Result.success("Szöveg elküldve ide: ${peer.displayName}.")
        } catch (e: Exception) {
            Result.failure(IOException("A célgép nem érhető el: ${e.message}"))
        }
    }
}
