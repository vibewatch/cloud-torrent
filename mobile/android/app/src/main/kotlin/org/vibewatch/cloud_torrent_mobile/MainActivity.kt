package org.vibewatch.cloud_torrent_mobile

import android.app.Activity
import android.app.KeyguardManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PictureInPictureParams
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.media.AudioManager
import android.media.MediaMetadata
import android.media.session.MediaSession
import android.media.session.PlaybackState
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import android.util.Base64
import android.util.Rational
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

class MainActivity : FlutterActivity() {
    companion object {
        private const val REQ_PICK_TORRENT = 4101
        private const val REQ_DEVICE_AUTH = 4102
        private const val REQ_QR_SCAN = 4103
        private const val COMPLETE_CHANNEL_ID = "cloud_torrent_completed"
    }

    private val channelName = "org.vibewatch.cloud_torrent_mobile/platform"
    private var platformChannel: MethodChannel? = null
    private var autoPipEnabled: Boolean = false
    private var videoWidth: Int = 16
    private var videoHeight: Int = 9
    private var pendingSharedText: String? = null
    private var pendingTorrentPayload: Map<String, String>? = null
    private var pendingPickResult: MethodChannel.Result? = null
    private var pendingAuthResult: MethodChannel.Result? = null
    private var pendingQrResult: MethodChannel.Result? = null
    private var mediaSession: MediaSession? = null
    private var offlineServiceActive: Boolean = false

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        captureIncomingIntent(intent)
        val channel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, channelName)
        platformChannel = channel
        channel.setMethodCallHandler { call, result ->
            when (call.method) {
                "isPipSupported" -> {
                    val supported = Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
                        packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)
                    result.success(supported)
                }
                "enterPip" -> {
                    val w = call.argument<Int>("width") ?: videoWidth
                    val h = call.argument<Int>("height") ?: videoHeight
                    result.success(enterPipInternal(w, h))
                }
                "setAutoPip" -> {
                    autoPipEnabled = call.argument<Boolean>("enabled") ?: false
                    videoWidth = call.argument<Int>("width") ?: 16
                    videoHeight = call.argument<Int>("height") ?: 9
                    applyAutoPipParams()
                    result.success(null)
                }
                "consumePendingSharedText" -> {
                    val text = pendingSharedText
                    pendingSharedText = null
                    result.success(text)
                }
                "consumePendingTorrentFile" -> {
                    val payload = pendingTorrentPayload
                    pendingTorrentPayload = null
                    result.success(payload)
                }
                "getBrightness" -> {
                    val v = window.attributes.screenBrightness
                    result.success(if (v < 0f) 0.5 else v.toDouble().coerceIn(0.05, 1.0))
                }
                "setBrightness" -> {
                    val level = (call.argument<Double>("level") ?: 0.5).coerceIn(0.05, 1.0).toFloat()
                    val lp = window.attributes
                    lp.screenBrightness = level
                    window.attributes = lp
                    result.success(null)
                }
                "getVolume" -> {
                    val am = getSystemService(Context.AUDIO_SERVICE) as AudioManager
                    val max = am.getStreamMaxVolume(AudioManager.STREAM_MUSIC).coerceAtLeast(1)
                    val cur = am.getStreamVolume(AudioManager.STREAM_MUSIC)
                    result.success(cur.toDouble() / max.toDouble())
                }
                "setVolume" -> {
                    val level = (call.argument<Double>("level") ?: 0.5).coerceIn(0.0, 1.0)
                    val am = getSystemService(Context.AUDIO_SERVICE) as AudioManager
                    val max = am.getStreamMaxVolume(AudioManager.STREAM_MUSIC).coerceAtLeast(1)
                    am.setStreamVolume(AudioManager.STREAM_MUSIC, (level * max).toInt(), 0)
                    result.success(null)
                }
                "getNetworkType" -> {
                    result.success(detectNetworkType())
                }
                "openExternalVideo" -> {
                    val url = call.argument<String>("url") ?: ""
                    val title = call.argument<String>("title") ?: "Video"
                    result.success(launchExternalVideo(url, title))
                }
                "shareText" -> {
                    val text = call.argument<String>("text") ?: ""
                    val subject = call.argument<String>("subject") ?: "Cloud Torrent"
                    val shareIntent = Intent(Intent.ACTION_SEND).apply {
                        type = "text/plain"
                        putExtra(Intent.EXTRA_SUBJECT, subject)
                        putExtra(Intent.EXTRA_TEXT, text)
                    }
                    startActivity(Intent.createChooser(shareIntent, subject))
                    result.success(true)
                }
                "pickTorrentFile" -> {
                    if (pendingPickResult != null) {
                        result.success(null)
                    } else {
                        pendingPickResult = result
                        val pick = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                            addCategory(Intent.CATEGORY_OPENABLE)
                            type = "*/*"
                            putExtra(Intent.EXTRA_MIME_TYPES, arrayOf("application/x-bittorrent", "application/octet-stream"))
                        }
                        @Suppress("DEPRECATION")
                        startActivityForResult(pick, REQ_PICK_TORRENT)
                    }
                }
                "updateOfflineDownloadNotification" -> {
                    val active = call.argument<Boolean>("active") ?: false
                    val title = call.argument<String>("title") ?: "Offline download"
                    val progress = call.argument<Int>("progress") ?: 0
                    updateOfflineService(active, title, progress)
                    result.success(null)
                }
                "updateMediaSession" -> {
                    val active = call.argument<Boolean>("active") ?: false
                    val title = call.argument<String>("title") ?: ""
                    val artist = call.argument<String>("artist") ?: "Cloud Torrent"
                    val playing = call.argument<Boolean>("playing") ?: false
                    val positionMs = (call.argument<Number>("positionMs")?.toLong()) ?: 0L
                    val durationMs = (call.argument<Number>("durationMs")?.toLong()) ?: 0L
                    syncMediaSession(active, title, artist, playing, positionMs, durationMs)
                    result.success(null)
                }
                "showNotification" -> {
                    val title = call.argument<String>("title") ?: "Cloud Torrent"
                    val body = call.argument<String>("body") ?: ""
                    postLocalNotification(title, body)
                    result.success(true)
                }
                "authenticateBiometric" -> {
                    val reason = call.argument<String>("reason") ?: "Unlock Cloud Torrent"
                    launchDeviceAuth(reason, result)
                }
                "scanQrCode" -> {
                    launchQrScanner(result)
                }
                "showAirPlayPicker" -> {
                    result.success(false)
                }
                else -> result.notImplemented()
            }
        }
    }

    override fun onDestroy() {
        mediaSession?.isActive = false
        mediaSession?.release()
        mediaSession = null
        super.onDestroy()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val shared = extractSharedText(intent)
        if (!shared.isNullOrBlank()) {
            val channel = platformChannel
            if (channel != null) {
                channel.invokeMethod("onSharedText", shared)
            } else {
                pendingSharedText = shared
            }
            return
        }
        val torrentMap = extractTorrentFromIntent(intent)
        if (torrentMap != null) {
            val channel = platformChannel
            if (channel != null) {
                channel.invokeMethod("onIncomingTorrentFile", torrentMap)
            } else {
                pendingTorrentPayload = torrentMap
            }
        }
    }

    @Suppress("DEPRECATION")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        when (requestCode) {
            REQ_PICK_TORRENT -> {
                val cb = pendingPickResult
                pendingPickResult = null
                if (resultCode == Activity.RESULT_OK && data?.data != null) {
                    cb?.success(readUriAsPayload(data.data!!))
                } else {
                    cb?.success(null)
                }
            }
            REQ_DEVICE_AUTH -> {
                val cb = pendingAuthResult
                pendingAuthResult = null
                cb?.success(resultCode == Activity.RESULT_OK)
            }
            REQ_QR_SCAN -> {
                val cb = pendingQrResult
                pendingQrResult = null
                if (resultCode == Activity.RESULT_OK) {
                    cb?.success(data?.getStringExtra("SCAN_RESULT"))
                } else {
                    cb?.success(null)
                }
            }
        }
    }

    override fun onUserLeaveHint() {
        super.onUserLeaveHint()
        if (autoPipEnabled && Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
            enterPipInternal(videoWidth, videoHeight)
        }
    }

    override fun onPictureInPictureModeChanged(
        isInPictureInPictureMode: Boolean,
        newConfig: Configuration
    ) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        platformChannel?.invokeMethod("onPipModeChanged", isInPictureInPictureMode)
    }

    private fun captureIncomingIntent(intent: Intent?) {
        val text = extractSharedText(intent)
        if (!text.isNullOrBlank()) {
            pendingSharedText = text
            return
        }
        val torrent = extractTorrentFromIntent(intent)
        if (torrent != null) {
            pendingTorrentPayload = torrent
        }
    }

    private fun extractSharedText(intent: Intent?): String? {
        if (intent?.action != Intent.ACTION_SEND) return null
        if (intent.type?.startsWith("text/") != true) return null
        return intent.getStringExtra(Intent.EXTRA_TEXT)?.trim()
    }

    private fun extractTorrentFromIntent(intent: Intent?): Map<String, String>? {
        if (intent?.action != Intent.ACTION_VIEW) return null
        val uri = intent.data ?: return null
        val mime = intent.type ?: ""
        val path = uri.path?.lowercase() ?: ""
        if (!mime.contains("bittorrent") && !path.endsWith(".torrent")) return null
        return readUriAsPayload(uri)
    }

    private fun readUriAsPayload(uri: Uri): Map<String, String>? {
        return try {
            var name = "upload.torrent"
            contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
                if (c.moveToFirst()) {
                    val idx = c.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (idx >= 0) name = c.getString(idx) ?: name
                }
            }
            val bytes = contentResolver.openInputStream(uri)?.use { it.readBytes() } ?: return null
            if (bytes.isEmpty() || bytes.size > 8 * 1024 * 1024) return null
            mapOf("name" to name, "base64" to Base64.encodeToString(bytes, Base64.NO_WRAP))
        } catch (_: Throwable) {
            null
        }
    }

    private fun detectNetworkType(): String {
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            val net = cm.activeNetwork ?: return "none"
            val caps = cm.getNetworkCapabilities(net) ?: return "none"
            return when {
                caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
                caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> "ethernet"
                caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "cellular"
                else -> "wifi"
            }
        }
        return "wifi"
    }

    private fun launchExternalVideo(url: String, title: String): Boolean {
        if (url.isBlank()) return false
        return try {
            val intent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(Uri.parse(url), "video/*")
                putExtra("title", title)
            }
            startActivity(Intent.createChooser(intent, title))
            true
        } catch (_: Throwable) {
            false
        }
    }

    private fun updateOfflineService(active: Boolean, title: String, progress: Int) {
        try {
            if (!active) {
                if (!offlineServiceActive) return
                offlineServiceActive = false
                val stopIntent = Intent(this, OfflineDownloadService::class.java).apply {
                    action = OfflineDownloadService.ACTION_STOP
                }
                startService(stopIntent)
                return
            }
            offlineServiceActive = true
            val svcIntent = Intent(this, OfflineDownloadService::class.java).apply {
                putExtra(OfflineDownloadService.EXTRA_TITLE, title)
                putExtra(OfflineDownloadService.EXTRA_PROGRESS, progress)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                startForegroundService(svcIntent)
            } else {
                startService(svcIntent)
            }
        } catch (_: Throwable) {
        }
    }

    private fun syncMediaSession(
        active: Boolean,
        title: String,
        artist: String,
        playing: Boolean,
        positionMs: Long,
        durationMs: Long
    ) {
        if (!active) {
            mediaSession?.isActive = false
            mediaSession?.release()
            mediaSession = null
            return
        }
        val session = mediaSession ?: MediaSession(this, "CloudTorrentSession").also { s ->
            s.setCallback(object : MediaSession.Callback() {
                override fun onPlay() {
                    platformChannel?.invokeMethod("onMediaCommand", "play")
                }
                override fun onPause() {
                    platformChannel?.invokeMethod("onMediaCommand", "pause")
                }
                override fun onSkipToNext() {
                    platformChannel?.invokeMethod("onMediaCommand", "next")
                }
                override fun onSkipToPrevious() {
                    platformChannel?.invokeMethod("onMediaCommand", "previous")
                }
                override fun onStop() {
                    platformChannel?.invokeMethod("onMediaCommand", "stop")
                }
            })
            mediaSession = s
        }
        val metadata = MediaMetadata.Builder()
            .putString(MediaMetadata.METADATA_KEY_TITLE, title)
            .putString(MediaMetadata.METADATA_KEY_ARTIST, artist)
            .putLong(MediaMetadata.METADATA_KEY_DURATION, durationMs.coerceAtLeast(0L))
            .build()
        session.setMetadata(metadata)
        val actions = PlaybackState.ACTION_PLAY or PlaybackState.ACTION_PAUSE or
            PlaybackState.ACTION_PLAY_PAUSE or PlaybackState.ACTION_SKIP_TO_NEXT or
            PlaybackState.ACTION_SKIP_TO_PREVIOUS or PlaybackState.ACTION_STOP
        val state = PlaybackState.Builder()
            .setActions(actions)
            .setState(
                if (playing) PlaybackState.STATE_PLAYING else PlaybackState.STATE_PAUSED,
                positionMs.coerceAtLeast(0L),
                if (playing) 1.0f else 0.0f
            )
            .build()
        session.setPlaybackState(state)
        session.isActive = true
    }

    private fun postLocalNotification(title: String, body: String) {
        try {
            val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                if (nm.getNotificationChannel(COMPLETE_CHANNEL_ID) == null) {
                    nm.createNotificationChannel(
                        NotificationChannel(COMPLETE_CHANNEL_ID, "Download Alerts", NotificationManager.IMPORTANCE_DEFAULT)
                    )
                }
            }
            val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                Notification.Builder(this, COMPLETE_CHANNEL_ID)
            } else {
                @Suppress("DEPRECATION")
                Notification.Builder(this)
            }
            val notif = builder
                .setContentTitle(title)
                .setContentText(body)
                .setSmallIcon(android.R.drawable.stat_sys_download_done)
                .setAutoCancel(true)
                .build()
            nm.notify((System.currentTimeMillis() % 100000).toInt() + 2000, notif)
        } catch (_: Throwable) {
        }
    }

    private fun launchDeviceAuth(reason: String, result: MethodChannel.Result) {
        val km = getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager
        if (!km.isDeviceSecure) {
            result.success(true)
            return
        }
        @Suppress("DEPRECATION")
        val authIntent = km.createConfirmDeviceCredentialIntent("Cloud Torrent", reason)
        if (authIntent == null) {
            result.success(true)
            return
        }
        pendingAuthResult = result
        @Suppress("DEPRECATION")
        startActivityForResult(authIntent, REQ_DEVICE_AUTH)
    }

    private fun launchQrScanner(result: MethodChannel.Result) {
        try {
            val intent = Intent("com.google.zxing.client.android.SCAN").apply {
                putExtra("SCAN_MODE", "QR_CODE_MODE")
            }
            if (intent.resolveActivity(packageManager) != null) {
                pendingQrResult = result
                @Suppress("DEPRECATION")
                startActivityForResult(intent, REQ_QR_SCAN)
                return
            }
        } catch (_: Throwable) {
        }
        result.success(null)
    }

    private fun buildClampedAspectRatio(width: Int, height: Int): Rational {
        if (width <= 0 || height <= 0) return Rational(16, 9)
        val ratio = width.toDouble() / height.toDouble()
        val clamped = ratio.coerceIn(0.45, 2.35)
        return Rational((clamped * 1000).toInt(), 1000)
    }

    private fun applyAutoPipParams() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) return
        if (!packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)) return
        try {
            val params = PictureInPictureParams.Builder()
                .setAspectRatio(buildClampedAspectRatio(videoWidth, videoHeight))
                .setAutoEnterEnabled(autoPipEnabled)
                .build()
            setPictureInPictureParams(params)
        } catch (_: Throwable) {
        }
    }

    private fun enterPipInternal(width: Int, height: Int): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return false
        if (!packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)) return false
        return try {
            val builder = PictureInPictureParams.Builder()
                .setAspectRatio(buildClampedAspectRatio(width, height))
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                builder.setAutoEnterEnabled(autoPipEnabled)
            }
            enterPictureInPictureMode(builder.build())
        } catch (_: Throwable) {
            false
        }
    }
}
