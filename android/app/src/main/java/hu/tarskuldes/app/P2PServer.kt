package hu.tarskuldes.app

import android.content.Context
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.ServerSocket
import java.net.Socket
import java.net.URLDecoder
import java.security.SecureRandom
import java.util.concurrent.ConcurrentHashMap

class P2PServer(
    private val context: Context,
    private val prefs: AppPrefs,
    val port: Int = 3000
) {
    private val transfers = ConcurrentHashMap<String, PendingApproval>()

    private val _pendingApprovals = MutableStateFlow<List<PendingApproval>>(emptyList())
    val pendingApprovals: StateFlow<List<PendingApproval>> = _pendingApprovals

    private val _receivedFiles = MutableStateFlow<List<ReceivedFileItem>>(emptyList())
    val receivedFiles: StateFlow<List<ReceivedFileItem>> = _receivedFiles

    private val _messages = MutableStateFlow<List<TextMessageItem>>(emptyList())
    val messages: StateFlow<List<TextMessageItem>> = _messages

    private val _incomingProgress = MutableStateFlow(TransferProgress())
    val incomingProgress: StateFlow<TransferProgress> = _incomingProgress

    private var serverSocket: ServerSocket? = null
    private var acceptJob: Job? = null

    fun start(scope: CoroutineScope) {
        stop()
        acceptJob = scope.launch(Dispatchers.IO) {
            try {
                val ss = ServerSocket(port)
                ss.reuseAddress = true
                serverSocket = ss
                while (isActive && !ss.isClosed) {
                    val client = try {
                        ss.accept()
                    } catch (_: Exception) {
                        break
                    }
                    launch(Dispatchers.IO) {
                        handleClient(client)
                    }
                }
            } catch (_: Exception) {
            }
        }
    }

    fun stop() {
        acceptJob?.cancel()
        acceptJob = null
        try {
            serverSocket?.close()
        } catch (_: Exception) {
        }
        serverSocket = null
    }

    fun decideApproval(id: String, approve: Boolean) {
        val tr = transfers[id] ?: return
        if (tr.status == "pending") {
            tr.status = if (approve) "approved" else "rejected"
            emitPending()
        }
    }

    fun clearMessages() {
        _messages.value = emptyList()
    }

    private fun emitPending() {
        _pendingApprovals.value = transfers.values.filter { it.status == "pending" }
    }

    private fun handleClient(socket: Socket) {
        socket.use { sock ->
            try {
                sock.soTimeout = 60_000
                val rawIn = BufferedInputStream(sock.getInputStream(), 65536)
                val rawOut = sock.getOutputStream()

                val requestLine = readAsciiLine(rawIn) ?: return
                val parts = requestLine.split(" ")
                if (parts.size < 2) return
                val method = parts[0].uppercase()
                val fullTarget = parts[1]
                val qIdx = fullTarget.indexOf('?')
                val path = if (qIdx >= 0) fullTarget.substring(0, qIdx) else fullTarget
                val query = if (qIdx >= 0) parseQuery(fullTarget.substring(qIdx + 1)) else emptyMap()

                val headers = mutableMapOf<String, String>()
                while (true) {
                    val line = readAsciiLine(rawIn) ?: break
                    if (line.isEmpty()) break
                    val colon = line.indexOf(':')
                    if (colon > 0) {
                        headers[line.substring(0, colon).trim().lowercase()] = line.substring(colon + 1).trim()
                    }
                }

                val remoteIp = sock.inetAddress?.hostAddress ?: "ismeretlen"

                when {
                    method == "POST" && path == "/api/p2p/request" -> handleP2PRequest(rawIn, rawOut, headers, remoteIp)
                    method == "GET" && path == "/api/p2p/status" -> handleP2PStatus(rawOut, query)
                    method == "POST" && path == "/api/p2p/upload" -> handleP2PUpload(rawIn, rawOut, headers, query)
                    method == "POST" && path == "/api/p2p/message" -> handleP2PMessage(rawIn, rawOut, headers, remoteIp)
                    else -> writeJsonResponse(rawOut, 404, JSONObject().put("error", "Nem található").toString())
                }
            } catch (_: Exception) {
            }
        }
    }

    private fun handleP2PRequest(
        rawIn: BufferedInputStream,
        rawOut: OutputStream,
        headers: Map<String, String>,
        remoteIp: String
    ) {
        val bodyBytes = readBodyBytes(rawIn, headers)
        val json = try {
            JSONObject(String(bodyBytes, Charsets.UTF_8))
        } catch (_: Exception) {
            writeJsonResponse(rawOut, 400, JSONObject().put("error", "Hibás kérés").toString())
            return
        }

        val senderId = json.optString("senderId", "")
        var senderName = json.optString("senderName", "").trim()
        val alias = if (senderId.isNotEmpty()) prefs.getPeerAlias(senderId) else ""
        if (alias.isNotEmpty()) senderName = alias
        if (senderName.isEmpty()) senderName = remoteIp

        val filesArr = json.optJSONArray("files") ?: JSONArray()
        val files = mutableListOf<TransferFileInfo>()
        var totalSize = 0L
        for (i in 0 until filesArr.length()) {
            val fObj = filesArr.optJSONObject(i) ?: continue
            val sz = fObj.optLong("size", 0L)
            files.add(TransferFileInfo(fObj.optString("name", "fájl"), sz))
            totalSize += sz
        }

        val id = randomHex(8)
        val token = randomHex(16)
        val status = if (prefs.quickSave) "approved" else "pending"

        val tr = PendingApproval(
            id = id,
            senderName = senderName,
            senderIp = remoteIp,
            files = files,
            totalSize = totalSize,
            uploadToken = token,
            status = status
        )
        transfers[id] = tr
        if (status == "pending") emitPending()

        val resp = JSONObject().apply {
            put("id", id)
            put("status", status)
            if (status == "approved") put("uploadToken", token)
        }
        writeJsonResponse(rawOut, 200, resp.toString())
    }

    private fun handleP2PStatus(rawOut: OutputStream, query: Map<String, String>) {
        val id = query["id"] ?: ""
        val tr = transfers[id]
        if (tr == null) {
            writeJsonResponse(rawOut, 404, JSONObject().put("error", "Nem található").toString())
            return
        }
        val resp = JSONObject().apply {
            put("id", tr.id)
            put("status", tr.status)
            if (tr.status == "approved") put("uploadToken", tr.uploadToken)
        }
        writeJsonResponse(rawOut, 200, resp.toString())
    }

    private fun handleP2PUpload(
        rawIn: BufferedInputStream,
        rawOut: OutputStream,
        headers: Map<String, String>,
        query: Map<String, String>
    ) {
        val transferId = query["transferId"] ?: ""
        val uploadToken = query["uploadToken"] ?: ""
        val tr = transfers[transferId]
        if (tr == null || tr.status != "approved" || tr.uploadToken != uploadToken) {
            writeJsonResponse(rawOut, 403, JSONObject().put("error", "Nincs jóváhagyva").toString())
            return
        }

        val contentType = headers["content-type"] ?: ""
        val boundary = extractBoundary(contentType)
        if (boundary == null) {
            writeJsonResponse(rawOut, 400, JSONObject().put("error", "Hiányzó multipart boundary").toString())
            return
        }

        val bodyStream: InputStream = createBodyStream(rawIn, headers)
        val relOverride = query["relativePath"]?.trim().orEmpty()
        val sender = tr.senderName

        if (tr.startedAtMs == 0L) tr.startedAtMs = System.currentTimeMillis()
        val fileIdx = tr.receivedFiles + 1
        val totalFiles = maxOf(tr.files.size, fileIdx)
        val baseBytes = tr.receivedBytes
        val totalBytes = if (tr.totalSize > 0) tr.totalSize else (headers["content-length"]?.toLongOrNull() ?: 0L)

        var lastProgressEmit = 0L
        val savedList = JSONArray()

        try {
            val saved = readSingleMultipartFile(
                bodyStream = bodyStream,
                boundary = boundary,
                relOverride = relOverride,
                onStart = { relPath ->
                    _incomingProgress.value = TransferProgress(
                        active = true,
                        isIncoming = true,
                        senderOrTarget = sender,
                        fileName = relPath,
                        fileIndex = fileIdx,
                        totalFiles = totalFiles,
                        bytesDone = baseBytes,
                        totalBytes = totalBytes,
                        startedAtMs = tr.startedAtMs
                    )
                },
                onProgress = { fileBytes ->
                    val now = System.currentTimeMillis()
                    if (now - lastProgressEmit >= 180L) {
                        lastProgressEmit = now
                        _incomingProgress.value = _incomingProgress.value.copy(
                            bytesDone = baseBytes + fileBytes
                        )
                    }
                }
            )

            tr.receivedFiles++
            tr.receivedBytes += saved.size
            val batchDone = tr.files.isNotEmpty() && tr.receivedFiles >= tr.files.size
            if (batchDone) {
                _incomingProgress.value = TransferProgress()
            } else {
                _incomingProgress.value = _incomingProgress.value.copy(bytesDone = tr.receivedBytes)
            }

            val rec = ReceivedFileItem(
                id = randomHex(6),
                relativePath = saved.relativePath,
                size = saved.size,
                sender = sender,
                timestampMs = System.currentTimeMillis(),
                contentUri = saved.contentUri,
                mimeType = saved.mimeType
            )
            _receivedFiles.value = (listOf(rec) + _receivedFiles.value).take(200)

            savedList.put(JSONObject().apply {
                put("id", rec.id)
                put("relativePath", rec.relativePath)
                put("size", rec.size)
            })
            writeJsonResponse(rawOut, 200, JSONObject().put("files", savedList).toString())
        } catch (e: Exception) {
            _incomingProgress.value = TransferProgress()
            writeJsonResponse(rawOut, 500, JSONObject().put("error", e.message ?: "Mentési hiba").toString())
        }
    }

    private fun handleP2PMessage(
        rawIn: BufferedInputStream,
        rawOut: OutputStream,
        headers: Map<String, String>,
        remoteIp: String
    ) {
        val bodyBytes = readBodyBytes(rawIn, headers)
        val json = try {
            JSONObject(String(bodyBytes, Charsets.UTF_8))
        } catch (_: Exception) {
            writeJsonResponse(rawOut, 400, JSONObject().put("error", "Hibás üzenet").toString())
            return
        }
        val text = json.optString("text", "").trim()
        if (text.isEmpty()) {
            writeJsonResponse(rawOut, 400, JSONObject().put("error", "Üres üzenet").toString())
            return
        }
        val senderId = json.optString("senderId", "")
        var sender = json.optString("senderName", "").trim()
        val alias = if (senderId.isNotEmpty()) prefs.getPeerAlias(senderId) else ""
        if (alias.isNotEmpty()) sender = alias
        if (sender.isEmpty()) sender = remoteIp

        val item = TextMessageItem(
            id = randomHex(6),
            sender = sender,
            text = text,
            timestampMs = System.currentTimeMillis()
        )
        _messages.value = (listOf(item) + _messages.value).take(100)
        writeJsonResponse(rawOut, 200, JSONObject().put("ok", true).toString())
    }

    private data class MultipartResult(
        val relativePath: String,
        val size: Long,
        val contentUri: android.net.Uri?,
        val mimeType: String
    )

    private fun readSingleMultipartFile(
        bodyStream: InputStream,
        boundary: String,
        relOverride: String,
        onStart: (String) -> Unit,
        onProgress: (Long) -> Unit
    ): MultipartResult {
        val bis = BufferedInputStream(bodyStream, 65536)
        val startBoundary = "--$boundary"
        val endBoundaryBytes = "\r\n--$boundary".toByteArray(Charsets.ISO_8859_1)

        // Első boundary megkeresése
        while (true) {
            val line = readAsciiLine(bis) ?: throw IOException("Nem található multipart kezdet")
            if (line.startsWith(startBoundary)) break
        }

        // Part fejlécek olvasása
        var partFileName = "fajl"
        while (true) {
            val line = readAsciiLine(bis) ?: throw IOException("Váratlan adatfolyam-vég")
            if (line.isEmpty()) break
            if (line.lowercase().startsWith("content-disposition:")) {
                val match = Regex("filename=\"([^\"]+)\"").find(line)
                if (match != null) {
                    partFileName = match.groupValues[1]
                }
            }
        }

        val targetName = relOverride.ifBlank { partFileName }
        val savedTarget = FileSaver.openDownloadOutput(context, targetName)
        onStart(savedTarget.relativePath)

        var totalWritten = 0L
        var success = false
        try {
            // Streamelt boundary-keresés: 64KB buffer + tail overlap, így több GB-os fájl is minimális RAM-mal mentődik
            val markerLen = endBoundaryBytes.size
            val readBuf = ByteArray(65536)
            var carry = ByteArray(0)

            while (true) {
                val n = bis.read(readBuf)
                if (n <= 0) break

                val combined = ByteArray(carry.size + n)
                System.arraycopy(carry, 0, combined, 0, carry.size)
                System.arraycopy(readBuf, 0, combined, carry.size, n)

                val idx = indexOfBytes(combined, endBoundaryBytes)
                if (idx >= 0) {
                    if (idx > 0) {
                        savedTarget.outputStream.write(combined, 0, idx)
                        totalWritten += idx
                        onProgress(totalWritten)
                    }
                    success = true
                    break
                }

                val safeToWrite = combined.size - markerLen
                if (safeToWrite > 0) {
                    savedTarget.outputStream.write(combined, 0, safeToWrite)
                    totalWritten += safeToWrite
                    onProgress(totalWritten)
                    carry = combined.copyOfRange(safeToWrite, combined.size)
                } else {
                    carry = combined
                }
            }

            if (!success && carry.isNotEmpty()) {
                savedTarget.outputStream.write(carry)
                totalWritten += carry.size
                success = true
            }
            savedTarget.outputStream.flush()
            savedTarget.finish(true)
            return MultipartResult(savedTarget.relativePath, totalWritten, savedTarget.contentUri, savedTarget.mimeType)
        } catch (e: Exception) {
            savedTarget.finish(false)
            throw e
        }
    }

    private fun indexOfBytes(haystack: ByteArray, needle: ByteArray): Int {
        outer@ for (i in 0..(haystack.size - needle.size)) {
            for (j in needle.indices) {
                if (haystack[i + j] != needle[j]) continue@outer
            }
            return i
        }
        return -1
    }

    private fun createBodyStream(rawIn: BufferedInputStream, headers: Map<String, String>): InputStream {
        val te = headers["transfer-encoding"]?.lowercase().orEmpty()
        if (te.contains("chunked")) {
            return ChunkedInputStream(rawIn)
        }
        val cl = headers["content-length"]?.toLongOrNull() ?: 0L
        return LimitedInputStream(rawIn, cl)
    }

    private fun readBodyBytes(rawIn: BufferedInputStream, headers: Map<String, String>): ByteArray {
        val stream = createBodyStream(rawIn, headers)
        val baos = ByteArrayOutputStream()
        val buf = ByteArray(8192)
        while (true) {
            val n = stream.read(buf)
            if (n <= 0) break
            baos.write(buf, 0, n)
            if (baos.size() > 2 * 1024 * 1024) break
        }
        return baos.toByteArray()
    }

    private fun readAsciiLine(input: InputStream): String? {
        val sb = StringBuilder()
        var b = input.read()
        if (b == -1) return null
        while (b != -1) {
            if (b == '\n'.code) break
            if (b != '\r'.code) sb.append(b.toChar())
            b = input.read()
        }
        return sb.toString()
    }

    private fun extractBoundary(contentType: String): String? {
        val idx = contentType.indexOf("boundary=", ignoreCase = true)
        if (idx < 0) return null
        return contentType.substring(idx + 9).substringBefore(';').trim().trim('"')
    }

    private fun parseQuery(q: String): Map<String, String> {
        val map = mutableMapOf<String, String>()
        for (pair in q.split('&')) {
            val eq = pair.indexOf('=')
            if (eq > 0) {
                val k = URLDecoder.decode(pair.substring(0, eq), "UTF-8")
                val v = URLDecoder.decode(pair.substring(eq + 1), "UTF-8")
                map[k] = v
            }
        }
        return map
    }

    private fun writeJsonResponse(out: OutputStream, status: Int, jsonBody: String) {
        val bytes = jsonBody.toByteArray(Charsets.UTF_8)
        val reason = when (status) {
            200 -> "OK"
            400 -> "Bad Request"
            403 -> "Forbidden"
            404 -> "Not Found"
            else -> "Internal Server Error"
        }
        val header = "HTTP/1.1 $status $reason\r\n" +
            "Content-Type: application/json; charset=utf-8\r\n" +
            "Content-Length: ${bytes.size}\r\n" +
            "Connection: close\r\n\r\n"
        out.write(header.toByteArray(Charsets.ISO_8859_1))
        out.write(bytes)
        out.flush()
    }

    private fun randomHex(numBytes: Int): String {
        val b = ByteArray(numBytes)
        SecureRandom().nextBytes(b)
        return b.joinToString("") { "%02x".format(it) }
    }

    private class LimitedInputStream(private val inner: InputStream, private var remaining: Long) : InputStream() {
        override fun read(): Int {
            if (remaining <= 0) return -1
            val b = inner.read()
            if (b >= 0) remaining--
            return b
        }

        override fun read(b: ByteArray, off: Int, len: Int): Int {
            if (remaining <= 0) return -1
            val toRead = minOf(len.toLong(), remaining).toInt()
            val n = inner.read(b, off, toRead)
            if (n > 0) remaining -= n
            return n
        }
    }

    private class ChunkedInputStream(private val inner: InputStream) : InputStream() {
        private var chunkRemaining = 0L
        private var eof = false

        private fun readChunkHeader(): Boolean {
            val sb = StringBuilder()
            while (true) {
                val b = inner.read()
                if (b == -1) {
                    eof = true
                    return false
                }
                if (b == '\n'.code) break
                if (b != '\r'.code) sb.append(b.toChar())
            }
            val sizeHex = sb.toString().substringBefore(';').trim()
            if (sizeHex.isEmpty()) return readChunkHeader()
            chunkRemaining = sizeHex.toLongOrNull(16) ?: 0L
            if (chunkRemaining == 0L) {
                eof = true
                return false
            }
            return true
        }

        private fun consumeCrlf() {
            val b1 = inner.read()
            if (b1 == '\r'.code) inner.read()
        }

        override fun read(): Int {
            val one = ByteArray(1)
            val n = read(one, 0, 1)
            return if (n <= 0) -1 else (one[0].toInt() and 0xFF)
        }

        override fun read(b: ByteArray, off: Int, len: Int): Int {
            if (eof) return -1
            if (chunkRemaining <= 0) {
                if (!readChunkHeader()) return -1
            }
            val toRead = minOf(len.toLong(), chunkRemaining).toInt()
            val n = inner.read(b, off, toRead)
            if (n <= 0) {
                eof = true
                return -1
            }
            chunkRemaining -= n
            if (chunkRemaining == 0L) {
                consumeCrlf()
            }
            return n
        }
    }
}
