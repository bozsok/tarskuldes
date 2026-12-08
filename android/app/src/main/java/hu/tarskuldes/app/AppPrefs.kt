package hu.tarskuldes.app

import android.content.Context
import android.os.Build
import org.json.JSONObject
import java.security.SecureRandom

class AppPrefs(context: Context) {
    private val prefs = context.getSharedPreferences("tarskuldes_prefs", Context.MODE_PRIVATE)

    val deviceId: String
        get() {
            var id = prefs.getString("device_id", null)
            if (id.isNullOrBlank()) {
                val bytes = ByteArray(8)
                SecureRandom().nextBytes(bytes)
                id = bytes.joinToString("") { "%02x".format(it) }
                prefs.edit().putString("device_id", id).apply()
            }
            return id
        }

    var deviceName: String
        get() = prefs.getString("device_name", null)?.takeIf { it.isNotBlank() }
            ?: defaultDeviceName()
        set(value) {
            val trimmed = value.trim()
            if (trimmed.isNotEmpty()) {
                prefs.edit().putString("device_name", trimmed).apply()
            }
        }

    var quickSave: Boolean
        get() = prefs.getBoolean("quick_save", true)
        set(value) {
            prefs.edit().putBoolean("quick_save", value).apply()
        }

    fun getPeerAlias(peerId: String): String {
        val raw = prefs.getString("peer_aliases", "{}") ?: "{}"
        return try {
            JSONObject(raw).optString(peerId, "")
        } catch (_: Exception) {
            ""
        }
    }

    fun setPeerAlias(peerId: String, alias: String) {
        val raw = prefs.getString("peer_aliases", "{}") ?: "{}"
        val obj = try {
            JSONObject(raw)
        } catch (_: Exception) {
            JSONObject()
        }
        val clean = alias.trim()
        if (clean.isEmpty()) {
            obj.remove(peerId)
        } else {
            obj.put(peerId, clean)
        }
        prefs.edit().putString("peer_aliases", obj.toString()).apply()
    }

    private fun defaultDeviceName(): String {
        val manufacturer = Build.MANUFACTURER?.trim().orEmpty()
        val model = Build.MODEL?.trim().orEmpty()
        if (model.isEmpty()) return "Android telefon"
        return if (model.lowercase().startsWith(manufacturer.lowercase())) {
            model
        } else {
            "$manufacturer $model".trim()
        }
    }
}
