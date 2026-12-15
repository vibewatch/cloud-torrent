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

  @override
  State<CloudTorrentApp> createState() => _CloudTorrentAppState();
}

class _CloudTorrentAppState extends State<CloudTorrentApp> with WidgetsBindingObserver {
  // Build ThemeData once instead of reallocating two full theme trees on every state poll.
  static final ThemeData _lightTheme = buildCinemaLightTheme();
  static final ThemeData _darkTheme = buildCinemaDarkTheme();

  final _messengerKey = GlobalKey<ScaffoldMessengerState>();
  StreamSubscription<Uri>? _linkSub;
  StreamSubscription<String>? _sharedSub;
  StreamSubscription<PickedTorrentFile>? _torrentSub;
  String? _lastPromptedClipboard;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    if (widget.enableDeepLinks) {
      unawaited(_initDeepLinks());
      unawaited(_initSharedText());
      unawaited(_checkClipboardLink());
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
    final api = widget.controller.client;
    if (api == null) return;
    try {
      await api.uploadTorrentBytes(file.bytes);
      unawaited(widget.controller.refreshState());
      final s = AppStrings.forLocale(widget.controller.locale);
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text('${s.torrentUploaded}: ${file.name}')));
    } catch (e) {
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  Future<void> _handleSharedText(String rawText) async {
    final paired = ServerProfile.tryParsePairingUri(rawText);
    if (paired != null) {
      await _handleUri(Uri.parse(rawText.trim()));
      return;
    }
    final link = extractTransferLinkFromText(rawText);
    if (link == null) return;
    try {
      final handled = await widget.controller.handleIncomingLink(link);
      if (handled) {
        final s = AppStrings.forLocale(widget.controller.locale);
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.sharedLinkAdded)));
      }
    } catch (e) {
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(e.toString())));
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
    final raw = uri.toString();
    final paired = ServerProfile.tryParsePairingUri(raw);
    if (paired != null) {
      try {
        final state = await widget.controller.testServer(paired);
        await widget.controller.saveAndActivateServer(
          paired.copyWith(serverTitle: state.title, serverVersion: state.version),
        );
        final s = AppStrings.forLocale(widget.controller.locale);
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text('${s.connectedTo}: ${paired.name}')));
      } catch (e) {
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(e.toString())));
      }
      return;
    }
    if (!isSupportedTransferLink(raw)) return;
    try {
      final handled = await widget.controller.handleIncomingLink(raw);
      if (handled) {
        final s = AppStrings.forLocale(widget.controller.locale);
        _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(s.deepLinkAdded)));
      }
    } catch (e) {
      _messengerKey.currentState?.showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  @override
  void dispose() {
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
