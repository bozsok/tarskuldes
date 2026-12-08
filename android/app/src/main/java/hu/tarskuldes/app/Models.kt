package hu.tarskuldes.app

import android.net.Uri
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

data class Peer(
    val id: String,
    val originalName: String,
    val displayName: String,
    val hasAlias: Boolean,
    val ip: String,
    val port: Int,
    val version: String,
    val lastSeenMs: Long
)

data class TransferFileInfo(
    val name: String,
    val size: Long
)

data class PendingApproval(
    val id: String,
    val senderName: String,
    val senderIp: String,
    val files: List<TransferFileInfo>,
    val totalSize: Long,
    val uploadToken: String,
    @Volatile var status: String = "pending", // pending, approved, rejected
    @Volatile var receivedFiles: Int = 0,
    @Volatile var receivedBytes: Long = 0L,
    @Volatile var startedAtMs: Long = 0L
)

data class ReceivedFileItem(
    val id: String,
    val relativePath: String,
    val size: Long,
    val sender: String,
    val timestampMs: Long,
    val contentUri: Uri? = null,
    val mimeType: String = "*/*"
)

data class TextMessageItem(
    val id: String,
    val sender: String,
    val text: String,
    val timestampMs: Long
)

data class TransferProgress(
    val active: Boolean = false,
    val isIncoming: Boolean = false,
    val senderOrTarget: String = "",
    val fileName: String = "",
    val fileIndex: Int = 0,
    val totalFiles: Int = 0,
    val bytesDone: Long = 0L,
    val totalBytes: Long = 0L,
    val startedAtMs: Long = 0L
)

data class SelectedUriItem(
    val uri: Uri,
    val relativePath: String,
    val size: Long
)

fun formatBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    val units = arrayOf("B", "KB", "MB", "GB", "TB")
    var value = bytes.toDouble()
    var idx = 0
    while (value >= 1024.0 && idx < units.lastIndex) {
        value /= 1024.0
        idx++
    }
    return if (idx == 0) "${bytes} B" else String.format(Locale.forLanguageTag("hu-HU"), "%.1f %s", value, units[idx])
}

fun formatTime(ms: Long): String {
    return SimpleDateFormat("HH:mm", Locale.forLanguageTag("hu-HU")).format(Date(ms))
}
