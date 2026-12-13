package org.vibewatch.cloud_torrent_mobile

import android.app.PictureInPictureParams
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.os.Build
import android.util.Rational
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

class MainActivity : FlutterActivity() {
    private val channelName = "org.vibewatch.cloud_torrent_mobile/platform"
    private var platformChannel: MethodChannel? = null
    private var autoPipEnabled: Boolean = false
    private var videoWidth: Int = 16
    private var videoHeight: Int = 9
    private var pendingSharedText: String? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        captureSharedIntent(intent)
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
                else -> result.notImplemented()
            }
        }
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

    private fun captureSharedIntent(intent: Intent?) {
        val text = extractSharedText(intent)
        if (!text.isNullOrBlank()) {
            pendingSharedText = text
        }
    }

    private fun extractSharedText(intent: Intent?): String? {
        if (intent?.action != Intent.ACTION_SEND) return null
        if (intent.type?.startsWith("text/") != true) return null
        return intent.getStringExtra(Intent.EXTRA_TEXT)?.trim()
    }

    private fun buildClampedAspectRatio(width: Int, height: Int): Rational {
        if (width <= 0 || height <= 0) return Rational(16, 9)
        val ratio = width.toDouble() / height.toDouble()
        // Android strictly requires aspect ratio within [0.418410, 2.390000].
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
