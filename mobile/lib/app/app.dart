import 'dart:async';

import 'package:app_links/app_links.dart';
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
  final _messengerKey = GlobalKey<ScaffoldMessengerState>();
  StreamSubscription<Uri>? _linkSub;
  StreamSubscription<String>? _sharedSub;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    if (widget.enableDeepLinks) {
      unawaited(_initDeepLinks());
      unawaited(_initSharedText());
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final active = state == AppLifecycleState.resumed;
    widget.controller.setAppForeground(active);
  }

  Future<void> _initSharedText() async {
    final bridge = NativePlatformBridge.instance;
    bridge.ensureInitialized();
    _sharedSub = bridge.sharedTextStream.listen((text) {
      unawaited(_handleSharedText(text));
    });
    final pending = await bridge.consumePendingSharedText();
    if (pending != null && pending.isNotEmpty) {
      unawaited(_handleSharedText(pending));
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
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.controller,
      builder: (context, _) {
        final ctrl = widget.controller;
        return MaterialApp(
          title: 'Cloud Torrent',
          debugShowCheckedModeBanner: false,
          scaffoldMessengerKey: _messengerKey,
          theme: buildCinemaLightTheme(),
          darkTheme: buildCinemaDarkTheme(),
          themeMode: ctrl.themeMode,
          locale: ctrl.locale,
          localizationsDelegates: GlobalMaterialLocalizations.delegates,
          supportedLocales: const [Locale('en'), Locale('zh')],
          home: !ctrl.initialized
              ? const Scaffold(
                  body: Center(child: CircularProgressIndicator(color: CinemaColors.accent)),
                )
              : ctrl.activeServer == null
                  ? ServerConnectScreen(controller: ctrl)
                  : AppShell(controller: ctrl),
        );
      },
    );
  }
}
