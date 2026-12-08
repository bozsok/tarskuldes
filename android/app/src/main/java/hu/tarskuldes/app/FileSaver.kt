package hu.tarskuldes.app

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.webkit.MimeTypeMap
import java.io.File
import java.io.FileOutputStream
import java.io.OutputStream

object FileSaver {

    data class SavedTarget(
        val relativePath: String,
        val contentUri: Uri?,
        val mimeType: String,
        val outputStream: OutputStream,
        val finish: (success: Boolean) -> Unit
    )

    fun sanitizeRelativePath(raw: String): String {
        val normalized = raw.replace("\\", "/").trim().trimStart('/')
        val parts = normalized.split("/").mapNotNull { part ->
            val p = part.trim()
            if (p.isEmpty() || p == "." || p == "..") null
            else p.replace(Regex("[<>:\"|?*]"), "_").trimEnd('.', ' ').ifEmpty { null }
        }
        return if (parts.isEmpty()) "fajl_${System.currentTimeMillis()}" else parts.joinToString("/")
    }

    fun openDownloadOutput(context: Context, rawRelativePath: String): SavedTarget {
        val cleanRel = sanitizeRelativePath(rawRelativePath)
        val lastSlash = cleanRel.lastIndexOf('/')
        val subDir = if (lastSlash > 0) cleanRel.substring(0, lastSlash) else ""
        val fileName = if (lastSlash >= 0) cleanRel.substring(lastSlash + 1) else cleanRel

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val relDir = if (subDir.isNotEmpty()) {
                "${Environment.DIRECTORY_DOWNLOADS}/Társküldés/$subDir"
            } else {
                "${Environment.DIRECTORY_DOWNLOADS}/Társküldés"
            }
            val mimeExt = fileName.substringAfterLast('.', "").lowercase()
            val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(mimeExt) ?: "application/octet-stream"

            val values = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, fileName)
                put(MediaStore.Downloads.MIME_TYPE, mime)
                put(MediaStore.Downloads.RELATIVE_PATH, relDir)
                put(MediaStore.Downloads.IS_PENDING, 1)
            }
            val resolver = context.contentResolver
            val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values)
                ?: throw IllegalStateException("Nem sikerült létrehozni a fájlt a Letöltések mappában.")

            val os = resolver.openOutputStream(uri)
                ?: throw IllegalStateException("Nem nyitható meg írásra a célfájl.")

            return SavedTarget(
                relativePath = cleanRel,
                contentUri = uri,
                mimeType = mime,
                outputStream = os,
                finish = { success ->
                    try {
                        os.close()
                    } catch (_: Exception) {
                    }
                    if (success) {
                        val doneValues = ContentValues().apply {
                            put(MediaStore.Downloads.IS_PENDING, 0)
                        }
                        resolver.update(uri, doneValues, null, null)
                    } else {
                        resolver.delete(uri, null, null)
                    }
                }
            )
        } else {
            @Suppress("DEPRECATION")
            val baseDir = File(
                Environment.getExternalStoragePublicDirectory(Environment.DIRECTORY_DOWNLOADS),
                "Társküldés"
            )
            val targetDir = if (subDir.isNotEmpty()) File(baseDir, subDir) else baseDir
            targetDir.mkdirs()

            var dst = File(targetDir, fileName)
            var counter = 1
            val dot = fileName.lastIndexOf('.')
            val stem = if (dot > 0) fileName.substring(0, dot) else fileName
            val ext = if (dot > 0) fileName.substring(dot) else ""
            while (dst.exists()) {
                dst = File(targetDir, "$stem ($counter)$ext")
                counter++
            }
            val mimeExt = fileName.substringAfterLast('.', "").lowercase()
            val mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(mimeExt) ?: "application/octet-stream"
            val os = FileOutputStream(dst)
            return SavedTarget(
                relativePath = if (subDir.isNotEmpty()) "$subDir/${dst.name}" else dst.name,
                contentUri = Uri.fromFile(dst),
                mimeType = mime,
                outputStream = os,
                finish = { success ->
                    try {
                        os.close()
                    } catch (_: Exception) {
                    }
                    if (!success) {
                        dst.delete()
                    }
                }
            )
        }
    }
}
