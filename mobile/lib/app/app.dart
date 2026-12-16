import 'dart:async';

import 'package:app_links/app_links.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../core/i18n/app_strings.dart';
import '../core/models/server_profile.dart';
import '../core/platform/native_bridge.dart';
import '../core/utils/formatters.dart';
import '../features/servers/server_connect_screen.dart';
import '../features/shell/app_shell.dart';
import 'app_controller.dart';
import 'theme.dart';

class CloudTorrentApp extends StatefulWidget {
  const CloudTorrentApp({
    super.key,
    required this.controller,
    this.enableDeepLinks = true,
  });

  final AppController controller;
  final bool enableDeepLinks;

  static bool isInsecurePublicHttpUrl(String rawUrl) {
    final uri = Uri.tryParse(rawUrl.trim());
    if (uri == null || uri.scheme.toLowerCase() != 'http') return false;
    final host = uri.host.toLowerCase();
    if (host.isEmpty ||
        host == 'localhost' ||
        host.endsWith('.local') ||
        host.endsWith('.lan') ||
        host.endsWith('.home.arpa') ||
        host == '127.0.0.1' ||
        host == '::1' ||
        host.startsWith('10.') ||
        host.startsWith('192.168.')) {
      return false;
    }
    final m = RegExp(r'^172\.(\d+)\.').firstMatch(host);
    if (m != null) {
      final octet = int.tryParse(m.group(1) ?? '') ?? 0;
      if (octet >= 16 && octet <= 31) return false;
    }
    return true;
  }

  @override
  State<CloudTorrentApp> createState() => _CloudTorrentAppState();
}

class _CloudTorrentAppState extends State<CloudTorrentApp> with WidgetsBindingObserver {
  // Build ThemeData once instead of reallocating two full theme trees on every state poll.
  static final ThemeData _lightTheme = buildCinemaLightTheme();
  static final ThemeData _darkTheme = buildCinemaDarkTheme();

  final _navigatorKey = GlobalKey<NavigatorState>();
  final _messengerKey = GlobalKey<ScaffoldMessengerState>();
  StreamSubscription<Uri>? _linkSub;
  StreamSubscription<String>? _sharedSub;
  StreamSubscription<PickedTorrentFile>? _torrentSub;
  String? _lastPromptedClipboard;
  Uri? _pendingUri;
  String? _pendingSharedText;
  PickedTorrentFile? _pendingTorrentFile;
  bool _confirmingExternalAction = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    widget.controller.chromeVersion.addListener(_onChromeChanged);
    if (widget.enableDeepLinks) {
      unawaited(_initDeepLinks());
      unawaited(_initSharedText());
      unawaited(_checkClipboardLink());
    }
  }

  void _onChromeChanged() {
    if (!widget.controller.isLocked) {
      unawaited(_drainPendingExternalActions());
    }
  }

  Future<void> _drainPendingExternalActions() async {
    if (!mounted || widget.controller.isLocked || _confirmingExternalAction) return;
    final pendingUri = _pendingUri;
    if (pendingUri != null) {
      _pendingUri = null;
      await _handleUri(pendingUri);
      return;
    }
    final pendingText = _pendingSharedText;
    if (pendingText != null) {
      _pendingSharedText = null;
      await _handleSharedText(pendingText);
      return;
    }
    final pendingFile = _pendingTorrentFile;
    if (pendingFile != null) {
      _pendingTorrentFile = null;
      await _handleIncomingTorrentFile(pendingFile);
    }
  }

  Future<bool> _confirmExternalDialog({
    required String title,
    required String body,
    required String confirmLabel,
    String? warningText,
  }) async {
    final ctx = _navigatorKey.currentContext;
    if (ctx == null || !ctx.mounted) return false;
    final s = AppStrings.forLocale(widget.controller.locale);
    _confirmingExternalAction = true;
    try {
      final result = await showDialog<bool>(
        context: ctx,
        barrierDismissible: false,
        builder: (dialogCtx) => AlertDialog(
          title: Text(title),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(body),
              if (warningText != null && warningText.isNotEmpty) ...[
                const SizedBox(height: 12),
                Text(
                  warningText,
                  style: const TextStyle(
                    color: CinemaColors.warning,
                    fontWeight: FontWeight.w600,
                    fontSize: 13,
                  ),
                ),
              ],
            ],
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(dialogCtx).pop(false),
              child: Text(s.cancel),
            ),
            FilledButton(
              onPressed: () => Navigator.of(dialogCtx).pop(true),
              child: Text(confirmLabel),
            ),
          ],
        ),
      );
      return result == true;
    } finally {
      _confirmingExternalAction = false;
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final active = state == AppLifecycleState.resumed;
    widget.controller.setAppForeground(active);
    if (state == AppLifecycleState.paused) {
      widget.controller.lockAppIfEnabled();
    } else if (active && widget.enableDeepLinks) {
      unawaited(_checkClipboardLink());
    }
  }

  Future<void> _checkClipboardLink() async {
    if (widget.controller.activeServer == null || widget.controller.isLocked) return;
    try {
      final clip = await Clipboard.getData(Clipboard.kTextPlain);
      final raw = clip?.text?.trim() ?? '';
      if (raw.isEmpty || raw == _lastPromptedClipboard) return;
      final paired = ServerProfile.tryParsePairingUri(raw);
      final transfer = paired == null ? extractTransferLinkFromText(raw) : null;
      if (paired == null && transfer == null) return;
      _lastPromptedClipboard = raw;
      if (!mounted) return;
      final s = AppStrings.forLocale(widget.controller.locale);
      _messengerKey.currentState?.showSnackBar(
        SnackBar(
          duration: const Duration(seconds: 6),
          content: Text(
            paired != null
                ? '${s.clipboardPairingFound}: ${paired.name}'
                : s.clipboardLinkFound,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
          action: SnackBarAction(
            label: paired != null ? s.connect : s.download,
            onPressed: () {
              unawaited(_handleSharedText(paired != null ? raw : transfer!));
            },
          ),
        ),
      );
    } catch (_) {}
  }

  Future<void> _initSharedText() async {
    final bridge = NativePlatformBridge.instance;
    bridge.ensureInitialized();
    _sharedSub = bridge.sharedTextStream.listen((text) {
      unawaited(_handleSharedText(text));
    });
    _torrentSub = bridge.incomingTorrentFileStream.listen((file) {
      unawaited(_handleIncomingTorrentFile(file));
    });
    final pending = await bridge.consumePendingSharedText();
    if (pending != null && pending.isNotEmpty) {
      unawaited(_handleSharedText(pending));
    }
    final pendingTorrent = await bridge.consumePendingTorrentFile();
    if (pendingTorrent != null) {
      unawaited(_handleIncomingTorrentFile(pendingTorrent));
    }
  }

  Future<void> _handleIncomingTorrentFile(PickedTorrentFile file) async {
    if (widget.controller.isLocked) {
      _pendingTorrentFile = file;
      final s = AppStrings.forLocale(widget.controller.locale);
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.unlockFirstHint)));
      return;
    }
    final api = widget.controller.client;
    if (api == null) return;
    final s = AppStrings.forLocale(widget.controller.locale);
    final approved = await _confirmExternalDialog(
      title: s.confirmAddTorrentTitle,
      body: s.confirmAddTorrentBody(file.name),
      confirmLabel: s.confirm,
    );
    if (!approved || !mounted) return;
    try {
      await api.uploadTorrentBytes(file.bytes);
      unawaited(widget.controller.refreshState());
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text('${s.torrentUploaded}: ${file.name}')));
    } catch (e) {
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.translateServerMessage(e.toString()))));
    }
  }

  Future<void> _handleSharedText(String rawText) async {
    if (widget.controller.isLocked) {
      _pendingSharedText = rawText;
      final s = AppStrings.forLocale(widget.controller.locale);
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.unlockFirstHint)));
      return;
    }
    final paired = ServerProfile.tryParsePairingUri(rawText);
    if (paired != null) {
      await _handleUri(Uri.parse(rawText.trim()));
      return;
    }
    final link = extractTransferLinkFromText(rawText);
    if (link == null) return;
    final s = AppStrings.forLocale(widget.controller.locale);
    final preview = link.length > 140 ? '${link.substring(0, 140)}…' : link;
    final approved = await _confirmExternalDialog(
      title: s.confirmAddLinkTitle,
      body: s.confirmAddLinkBody(preview),
      confirmLabel: s.download,
    );
    if (!approved || !mounted) return;
    try {
      final handled = await widget.controller.handleIncomingLink(link);
      if (handled) {
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.sharedLinkAdded)));
      }
    } catch (e) {
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.translateServerMessage(e.toString()))));
    }
  }

  Future<void> _initDeepLinks() async {
    try {
      final appLinks = AppLinks();
      final initial = await appLinks.getInitialLink();
      if (initial != null) {
        unawaited(_handleUri(initial));
      }
      _linkSub = appLinks.uriLinkStream.listen((uri) {
        unawaited(_handleUri(uri));
      });
    } catch (_) {
      // Ignore on unsupported test/desktop environments.
    }
  }

  Future<void> _handleUri(Uri uri) async {
    if (widget.controller.isLocked) {
      _pendingUri = uri;
      final s = AppStrings.forLocale(widget.controller.locale);
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.unlockFirstHint)));
      return;
    }
    final raw = uri.toString();
    final s = AppStrings.forLocale(widget.controller.locale);
    final paired = ServerProfile.tryParsePairingUri(raw);
    if (paired != null) {
      final warning = CloudTorrentApp.isInsecurePublicHttpUrl(paired.baseUrl) ? s.insecureHttpWarning : null;
      final approved = await _confirmExternalDialog(
        title: s.confirmPairServerTitle,
        body: s.confirmPairServerBody(paired.name, paired.baseUrl, paired.lanUrl),
        confirmLabel: s.connect,
        warningText: warning,
      );
      if (!approved || !mounted) return;
      try {
        final resolved = await widget.controller.resolvePairingProfile(paired);
        final state = await widget.controller.testServer(resolved);
        await widget.controller.saveAndActivateServer(
          resolved.copyWith(serverTitle: state.title, serverVersion: state.version),
        );
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text('${s.connectedTo}: ${resolved.name}')));
      } catch (e) {
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.translateServerMessage(e.toString()))));
      }
      return;
    }
    if (!isSupportedTransferLink(raw)) return;
    final preview = raw.length > 140 ? '${raw.substring(0, 140)}…' : raw;
    final approved = await _confirmExternalDialog(
      title: s.confirmAddLinkTitle,
      body: s.confirmAddLinkBody(preview),
      confirmLabel: s.download,
    );
    if (!approved || !mounted) return;
    try {
      final handled = await widget.controller.handleIncomingLink(raw);
      if (handled) {
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.deepLinkAdded)));
      }
    } catch (e) {
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.translateServerMessage(e.toString()))));
    }
  }

  @override
  void dispose() {
    widget.controller.chromeVersion.removeListener(_onChromeChanged);
    WidgetsBinding.instance.removeObserver(this);
    unawaited(_linkSub?.cancel());
    unawaited(_sharedSub?.cancel());
    unawaited(_torrentSub?.cancel());
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<int>(
      valueListenable: widget.controller.chromeVersion,
      builder: (context, _, _) {
        final ctrl = widget.controller;
        final s = AppStrings.forLocale(ctrl.locale);
        return MaterialApp(
          title: 'Cloud Torrent',
          debugShowCheckedModeBanner: false,
          navigatorKey: _navigatorKey,
          scaffoldMessengerKey: _messengerKey,
          theme: _lightTheme,
          darkTheme: _darkTheme,
          themeMode: ctrl.themeMode,
          locale: ctrl.locale,
          localizationsDelegates: GlobalMaterialLocalizations.delegates,
          supportedLocales: const [Locale('en'), Locale('zh')],
          home: !ctrl.initialized
              ? const Scaffold(
                  body: Center(child: CircularProgressIndicator(color: CinemaColors.accent)),
                )
              : ctrl.isLocked
                  ? Scaffold(
                      body: Center(
                        child: Padding(
                          padding: const EdgeInsets.all(28),
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              const Icon(Icons.lock_outline_rounded, size: 56, color: CinemaColors.accent),
                              const SizedBox(height: 16),
                              Text(s.appLockedTitle, style: const TextStyle(fontSize: 18, fontWeight: FontWeight.w700)),
                              const SizedBox(height: 16),
                              FilledButton.icon(
                                onPressed: () => unawaited(ctrl.unlockWithBiometrics(s.appLockedTitle)),
                                icon: const Icon(Icons.fingerprint_rounded),
                                label: Text(s.unlockNow),
                              ),
                            ],
                          ),
                        ),
                      ),
                    )
                  : ctrl.activeServer == null
                      ? ServerConnectScreen(controller: ctrl)
                      : AppShell(controller: ctrl),
        );
      },
    );
  }
}
