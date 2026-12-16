import AVFoundation
import AVKit
import Flutter
import LocalAuthentication
import MediaPlayer
import Network
import UIKit
import UserNotifications

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  private var platformChannel: FlutterMethodChannel?
  private var pathMonitor: NWPathMonitor?
  private var currentNetworkType: String = "wifi"
  private var bgTaskId: UIBackgroundTaskIdentifier = .invalid
  private var remoteCommandsBound = false
  private var audioSessionActive = false

  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    startPathMonitor()
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  override func applicationDidEnterBackground(_ application: UIApplication) {
    // Stop network path observer while suspended so the radio/CPU is not woken needlessly.
    pathMonitor?.cancel()
    pathMonitor = nil
    super.applicationDidEnterBackground(application)
  }

  override func applicationWillEnterForeground(_ application: UIApplication) {
    startPathMonitor()
    super.applicationWillEnterForeground(application)
  }

  private func startPathMonitor() {
    guard pathMonitor == nil else { return }
    let monitor = NWPathMonitor()
    monitor.pathUpdateHandler = { [weak self] path in
      if path.status != .satisfied {
        self?.currentNetworkType = "none"
      } else if path.usesInterfaceType(.wifi) {
        self?.currentNetworkType = "wifi"
      } else if path.usesInterfaceType(.wiredEthernet) {
        self?.currentNetworkType = "ethernet"
      } else if path.usesInterfaceType(.cellular) {
        self?.currentNetworkType = "cellular"
      } else {
        self?.currentNetworkType = "wifi"
      }
    }
    monitor.start(queue: DispatchQueue.global(qos: .utility))
    pathMonitor = monitor
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    let channel = FlutterMethodChannel(
      name: "org.vibewatch.cloud_torrent_mobile/platform",
      binaryMessenger: engineBridge.applicationRegistrar.messenger()
    )
    platformChannel = channel
    channel.setMethodCallHandler { [weak self] call, result in
      self?.handleMethodCall(call, result: result)
    }
  }

  private func topViewController() -> UIViewController? {
    let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
    let root = scenes.flatMap { $0.windows }.first(where: { $0.isKeyWindow })?.rootViewController
    var current = root
    while let presented = current?.presentedViewController {
      current = presented
    }
    return current
  }

  private func handleMethodCall(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    let args = call.arguments as? [String: Any]
    switch call.method {
    case "isPipSupported":
      result(AVPictureInPictureController.isPictureInPictureSupported())
    case "enterPip", "setAutoPip":
      result(false)
    case "consumePendingSharedText", "consumePendingTorrentFile", "pickTorrentFile":
      result(nil)
    case "getBrightness":
      result(Double(UIScreen.main.brightness))
    case "setBrightness":
      let level = (args?["level"] as? Double) ?? 0.5
      UIScreen.main.brightness = CGFloat(min(max(level, 0.05), 1.0))
      result(nil)
    case "getVolume":
      result(Double(AVAudioSession.sharedInstance().outputVolume))
    case "setVolume":
      result(nil)
    case "getNetworkType":
      result(currentNetworkType)
    case "openExternalVideo":
      let urlStr = (args?["url"] as? String) ?? ""
      guard let url = URL(string: urlStr) else {
        result(false)
        return
      }
      UIApplication.shared.open(url, options: [:]) { ok in
        result(ok)
      }
    case "shareText":
      let text = (args?["text"] as? String) ?? ""
      DispatchQueue.main.async { [weak self] in
        guard let vc = self?.topViewController() else {
          result(false)
          return
        }
        let sheet = UIActivityViewController(activityItems: [text], applicationActivities: nil)
        sheet.popoverPresentationController?.sourceView = vc.view
        vc.present(sheet, animated: true)
        result(true)
      }
    case "updateOfflineDownloadNotification":
      let active = (args?["active"] as? Bool) ?? false
      if active && bgTaskId == .invalid {
        bgTaskId = UIApplication.shared.beginBackgroundTask(withName: "CloudTorrentOffline") { [weak self] in
          if let id = self?.bgTaskId, id != .invalid {
            UIApplication.shared.endBackgroundTask(id)
            self?.bgTaskId = .invalid
          }
        }
      } else if !active && bgTaskId != .invalid {
        UIApplication.shared.endBackgroundTask(bgTaskId)
        bgTaskId = .invalid
      }
      result(nil)
    case "updateMediaSession":
      let active = (args?["active"] as? Bool) ?? false
      let title = (args?["title"] as? String) ?? ""
      let artist = (args?["artist"] as? String) ?? "Cloud Torrent"
      let playing = (args?["playing"] as? Bool) ?? false
      let posMs = (args?["positionMs"] as? NSNumber)?.doubleValue ?? 0
      let durMs = (args?["durationMs"] as? NSNumber)?.doubleValue ?? 0
      updateNowPlaying(active: active, title: title, artist: artist, playing: playing, posSec: posMs / 1000.0, durSec: durMs / 1000.0)
      result(nil)
    case "showNotification":
      let title = (args?["title"] as? String) ?? "Cloud Torrent"
      let body = (args?["body"] as? String) ?? ""
      let center = UNUserNotificationCenter.current()
      center.requestAuthorization(options: [.alert, .sound]) { granted, _ in
        guard granted else { return }
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        let req = UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil)
        center.add(req, withCompletionHandler: nil)
      }
      result(true)
    case "authenticateBiometric":
      let reason = (args?["reason"] as? String) ?? "Unlock Cloud Torrent"
      let ctx = LAContext()
      var err: NSError?
      if ctx.canEvaluatePolicy(.deviceOwnerAuthentication, error: &err) {
        ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, _ in
          DispatchQueue.main.async { result(ok) }
        }
      } else {
        result(true)
      }
    case "showAirPlayPicker":
      DispatchQueue.main.async {
        let picker = AVRoutePickerView(frame: .zero)
        for sub in picker.subviews {
          if let btn = sub as? UIButton {
            btn.sendActions(for: .touchUpInside)
            result(true)
            return
          }
        }
        result(false)
      }
    case "scanQrCode":
      DispatchQueue.main.async { [weak self] in
        guard let vc = self?.topViewController() else {
          result(nil)
          return
        }
        let scanner = NativeQrScannerController { code in
          result(code)
        }
        vc.present(scanner, animated: true)
      }
    default:
      result(FlutterMethodNotImplemented)
    }
  }

  private func updateNowPlaying(active: Bool, title: String, artist: String, playing: Bool, posSec: Double, durSec: Double) {
    if !active {
      MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
      if audioSessionActive {
        audioSessionActive = false
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
      }
      return
    }
    if !audioSessionActive {
      try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
      try? AVAudioSession.sharedInstance().setActive(true)
      audioSessionActive = true
    }
    if !remoteCommandsBound {
      remoteCommandsBound = true
      let cmd = MPRemoteCommandCenter.shared()
      cmd.playCommand.addTarget { [weak self] _ in
        self?.platformChannel?.invokeMethod("onMediaCommand", arguments: "play")
        return .success
      }
      cmd.pauseCommand.addTarget { [weak self] _ in
        self?.platformChannel?.invokeMethod("onMediaCommand", arguments: "pause")
        return .success
      }
      cmd.nextTrackCommand.addTarget { [weak self] _ in
        self?.platformChannel?.invokeMethod("onMediaCommand", arguments: "next")
        return .success
      }
      cmd.previousTrackCommand.addTarget { [weak self] _ in
        self?.platformChannel?.invokeMethod("onMediaCommand", arguments: "previous")
        return .success
      }
    }
    MPNowPlayingInfoCenter.default().nowPlayingInfo = [
      MPMediaItemPropertyTitle: title,
      MPMediaItemPropertyArtist: artist,
      MPMediaItemPropertyPlaybackDuration: max(0, durSec),
      MPNowPlayingInfoPropertyElapsedPlaybackTime: max(0, posSec),
      MPNowPlayingInfoPropertyPlaybackRate: playing ? 1.0 : 0.0,
    ]
  }
}

private final class NativeQrScannerController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
  private let onResult: (String?) -> Void
  private let session = AVCaptureSession()
  private var delivered = false

  init(onResult: @escaping (String?) -> Void) {
    self.onResult = onResult
    super.init(nibName: nil, bundle: nil)
    modalPresentationStyle = .fullScreen
  }

  required init?(coder: NSCoder) { fatalError() }

  override func viewDidLoad() {
    super.viewDidLoad()
    view.backgroundColor = .black
    guard let dev = AVCaptureDevice.default(for: .video),
          let input = try? AVCaptureDeviceInput(device: dev),
          session.canAddInput(input) else {
      finish(nil)
      return
    }
    session.addInput(input)
    let output = AVCaptureMetadataOutput()
    if session.canAddOutput(output) {
      session.addOutput(output)
      output.setMetadataObjectsDelegate(self, queue: DispatchQueue.main)
      output.metadataObjectTypes = [.qr]
    }
    let preview = AVCaptureVideoPreviewLayer(session: session)
    preview.frame = view.bounds
    preview.videoGravity = .resizeAspectFill
    view.layer.addSublayer(preview)

    let close = UIButton(type: .system)
    close.setTitle("Cancel", for: .normal)
    close.setTitleColor(.white, for: .normal)
    close.backgroundColor = UIColor.black.withAlphaComponent(0.6)
    close.layer.cornerRadius = 18
    close.frame = CGRect(x: 20, y: 54, width: 92, height: 36)
    close.addTarget(self, action: #selector(cancelTap), for: .touchUpInside)
    view.addSubview(close)

    DispatchQueue.global(qos: .userInitiated).async { [weak self] in
      self?.session.startRunning()
    }
  }

  override func viewWillDisappear(_ animated: Bool) {
    super.viewWillDisappear(animated)
    if session.isRunning {
      session.stopRunning()
    }
  }

  @objc private func cancelTap() {
    finish(nil)
  }

  func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject], from connection: AVCaptureConnection) {
    if let obj = metadataObjects.first as? AVMetadataMachineReadableCodeObject, let val = obj.stringValue {
      finish(val)
    }
  }

  private func finish(_ code: String?) {
    guard !delivered else { return }
    delivered = true
    session.stopRunning()
    dismiss(animated: true) { [onResult] in
      onResult(code)
    }
  }
}
