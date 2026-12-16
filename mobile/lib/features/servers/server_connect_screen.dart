import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/models/server_profile.dart';
import '../../core/network/api_client.dart';
import '../../core/platform/native_bridge.dart';
import '../../core/utils/formatters.dart';
import '../offline/offline_screen.dart';

class ServerConnectScreen extends StatefulWidget {
  const ServerConnectScreen({
    super.key,
    required this.controller,
    this.allowDismiss = false,
  });

  final AppController controller;
  final bool allowDismiss;

  @override
  State<ServerConnectScreen> createState() => _ServerConnectScreenState();
}

class _ServerConnectScreenState extends State<ServerConnectScreen> {
  final _nameCtrl = TextEditingController();
  final _urlCtrl = TextEditingController();
  final _lanUrlCtrl = TextEditingController();
  final _userCtrl = TextEditingController();
  final _passCtrl = TextEditingController();
  final _tokenCtrl = TextEditingController();
  String _pendingPairingCode = '';
  bool _obscurePass = true;
  bool _testing = false;
  String? _editingId;
  String? _errorText;

  @override
  void dispose() {
    _nameCtrl.dispose();
    _urlCtrl.dispose();
    _lanUrlCtrl.dispose();
    _userCtrl.dispose();
    _passCtrl.dispose();
    _tokenCtrl.dispose();
    super.dispose();
  }

  Future<void> _scanQrPairing() async {
    final s = AppStrings.of(context);
    final raw = await NativePlatformBridge.instance.scanQrCode();
    if (!mounted) return;
    if (raw == null || raw.trim().isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(s.qrUnavailableHint)));
      return;
    }
    final parsed = ServerProfile.tryParsePairingUri(raw);
    if (parsed != null) {
      _populateForEdit(parsed);
      _editingId = null;
      return;
    }
    final normalized = normalizeServerUrl(raw);
    if (normalized != null) {
      setState(() => _urlCtrl.text = normalized);
    } else {
      setState(() => _errorText = s.invalidServerUrl);
    }
  }

  Future<void> _importPairingLink() async {
    final s = AppStrings.of(context);
    final ctrl = TextEditingController();
    final clip = await Clipboard.getData(Clipboard.kTextPlain);
    if (clip?.text != null && clip!.text!.trim().startsWith('cloudtorrent://')) {
      ctrl.text = clip.text!.trim();
    }
    if (!mounted) {
      ctrl.dispose();
      return;
    }
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(s.pairViaUri),
        content: TextField(
          controller: ctrl,
          maxLines: 3,
          decoration: const InputDecoration(hintText: 'cloudtorrent://connect?url=https://...'),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx), child: Text(s.cancel)),
          FilledButton(
            onPressed: () {
              final parsed = ServerProfile.tryParsePairingUri(ctrl.text);
              if (parsed == null) {
                setState(() => _errorText = s.invalidServerUrl);
                Navigator.pop(ctx);
                return;
              }
              _populateForEdit(parsed);
              _editingId = null;
              Navigator.pop(ctx);
            },
            child: Text(s.confirm),
          ),
        ],
      ),
    );
    ctrl.dispose();
  }

  void _populateForEdit(ServerProfile profile) {
    setState(() {
      _editingId = profile.id;
      _nameCtrl.text = profile.name;
      _urlCtrl.text = profile.baseUrl;
      _lanUrlCtrl.text = profile.lanUrl;
      _userCtrl.text = profile.username;
      _passCtrl.text = profile.password;
      _tokenCtrl.text = profile.bearerToken;
      _pendingPairingCode = profile.pairingCode;
      _errorText = null;
    });
  }

  Future<void> _submit() async {
    final s = AppStrings.of(context);
    final normalized = normalizeServerUrl(_urlCtrl.text);
    if (normalized == null) {
      setState(() => _errorText = s.invalidServerUrl);
      return;
    }
    final rawLan = _lanUrlCtrl.text.trim();
    final normalizedLan = rawLan.isEmpty ? '' : (normalizeServerUrl(rawLan) ?? '');
    setState(() {
      _testing = true;
      _errorText = null;
    });

    final id = _editingId ?? 'srv_${DateTime.now().microsecondsSinceEpoch}';
    final draft = ServerProfile(
      id: id,
      name: _nameCtrl.text.trim().isEmpty ? Uri.parse(normalized).host : _nameCtrl.text.trim(),
      baseUrl: normalized,
      lanUrl: normalizedLan,
      username: _userCtrl.text.trim(),
      password: _passCtrl.text,
      bearerToken: _tokenCtrl.text.trim(),
      pairingCode: _pendingPairingCode,
    );

    try {
      final resolved = await widget.controller.resolvePairingProfile(draft);
      final state = await widget.controller.testServer(resolved);
      final verified = resolved.copyWith(
        name: _nameCtrl.text.trim().isEmpty && state.title.isNotEmpty
            ? state.title
            : resolved.name,
        serverTitle: state.title,
        serverVersion: state.version,
      );
      await widget.controller.saveAndActivateServer(verified);
      if (!mounted) return;
      if (widget.allowDismiss && Navigator.of(context).canPop()) {
        Navigator.of(context).pop();
      }
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _errorText = e.isUnauthorized ? s.authRequiredError : '${s.serverUnreachable} (${e.message})';
      });
    } catch (_) {
      if (!mounted) return;
      setState(() => _errorText = s.serverUnreachable);
    } finally {
      if (mounted) {
        setState(() => _testing = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final theme = Theme.of(context);
    final servers = widget.controller.servers;
    final activeId = widget.controller.activeServer?.id;

    return Scaffold(
      appBar: widget.allowDismiss
          ? AppBar(title: Text(s.switchServer))
          : null,
      body: SafeArea(
        child: Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 520),
            child: ListView(
              padding: const EdgeInsets.fromLTRB(20, 24, 20, 32),
              children: [
                if (!widget.allowDismiss) ...[
                  Row(
                    children: [
                      Container(
                        width: 48,
                        height: 48,
                        decoration: BoxDecoration(
                          color: CinemaColors.accent.withValues(alpha: 0.16),
                          borderRadius: BorderRadius.circular(14),
                          border: Border.all(color: CinemaColors.accent.withValues(alpha: 0.4)),
                        ),
                        child: const Icon(Icons.play_circle_filled_rounded, color: CinemaColors.accent, size: 28),
                      ),
                      const SizedBox(width: 14),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              s.appTitle,
                              style: theme.textTheme.headlineSmall?.copyWith(fontWeight: FontWeight.w800),
                            ),
                            Text(
                              s.connectServer,
                              style: theme.textTheme.bodyMedium?.copyWith(
                                color: theme.colorScheme.onSurface.withValues(alpha: 0.68),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 14),
                  Text(
                    s.connectSubtitle,
                    style: theme.textTheme.bodyMedium?.copyWith(
                      color: theme.colorScheme.onSurface.withValues(alpha: 0.76),
                      height: 1.45,
                    ),
                  ),
                  const SizedBox(height: 24),
                ],
                if (servers.isNotEmpty) ...[
                  Text(
                    s.savedServers,
                    style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                  ),
                  const SizedBox(height: 10),
                  for (final srv in servers) ...[
                    Card(
                      child: ListTile(
                        contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 4),
                        leading: Icon(
                          srv.id == activeId ? Icons.dns_rounded : Icons.dns_outlined,
                          color: srv.id == activeId ? CinemaColors.accent : null,
                        ),
                        title: Row(
                          children: [
                            Flexible(
                              child: Text(
                                srv.name,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: const TextStyle(fontWeight: FontWeight.w600),
                              ),
                            ),
                            if (srv.id == activeId) ...[
                              const SizedBox(width: 8),
                              Container(
                                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                                decoration: BoxDecoration(
                                  color: CinemaColors.success.withValues(alpha: 0.16),
                                  borderRadius: BorderRadius.circular(6),
                                ),
                                child: Text(
                                  s.activeBadge,
                                  style: const TextStyle(
                                    fontSize: 11,
                                    fontWeight: FontWeight.w600,
                                    color: CinemaColors.success,
                                  ),
                                ),
                              ),
                            ],
                          ],
                        ),
                        subtitle: Text(
                          srv.serverVersion != null && srv.serverVersion!.isNotEmpty
                              ? '${srv.baseUrl} · v${srv.serverVersion}'
                              : srv.baseUrl,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                        onTap: () async {
                          await widget.controller.selectServer(srv.id);
                          if (context.mounted && widget.allowDismiss && Navigator.of(context).canPop()) {
                            Navigator.of(context).pop();
                          }
                        },
                        trailing: PopupMenuButton<String>(
                          onSelected: (action) async {
                            if (action == 'edit') {
                              _populateForEdit(srv);
                            } else if (action == 'delete') {
                              await widget.controller.removeServer(srv.id);
                            }
                          },
                          itemBuilder: (_) => [
                            PopupMenuItem(value: 'edit', child: Text(s.editServer)),
                            PopupMenuItem(value: 'delete', child: Text(s.deleteServer)),
                          ],
                        ),
                      ),
                    ),
                    const SizedBox(height: 8),
                  ],
                  const SizedBox(height: 16),
                ],
                Card(
                  child: Padding(
                    padding: const EdgeInsets.all(18),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Row(
                          children: [
                            Expanded(
                              child: Text(
                                _editingId == null ? s.addServer : s.editServer,
                                style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700),
                              ),
                            ),
                            TextButton.icon(
                              onPressed: _scanQrPairing,
                              icon: const Icon(Icons.qr_code_scanner_rounded, size: 18),
                              label: Text(s.scanQrCode),
                            ),
                            TextButton.icon(
                              onPressed: _importPairingLink,
                              icon: const Icon(Icons.qr_code_2_rounded, size: 18),
                              label: Text(s.pairViaUri),
                            ),
                          ],
                        ),
                        const SizedBox(height: 14),
                        TextField(
                          controller: _urlCtrl,
                          keyboardType: TextInputType.url,
                          autocorrect: false,
                          textInputAction: TextInputAction.next,
                          onChanged: (_) {
                            if (_errorText != null) setState(() => _errorText = null);
                          },
                          decoration: InputDecoration(
                            labelText: s.serverUrl,
                            hintText: s.serverUrlHint,
                            prefixIcon: const Icon(Icons.link_rounded),
                          ),
                        ),
                        const SizedBox(height: 12),
                        TextField(
                          controller: _lanUrlCtrl,
                          keyboardType: TextInputType.url,
                          autocorrect: false,
                          textInputAction: TextInputAction.next,
                          decoration: InputDecoration(
                            labelText: s.lanUrlOptional,
                            hintText: 'http://192.168.1.10:3000',
                            prefixIcon: const Icon(Icons.wifi_rounded),
                          ),
                        ),
                        const SizedBox(height: 12),
                        TextField(
                          controller: _nameCtrl,
                          textInputAction: TextInputAction.next,
                          decoration: InputDecoration(
                            labelText: s.serverName,
                            hintText: s.serverNameHint,
                            prefixIcon: const Icon(Icons.label_outline_rounded),
                          ),
                        ),
                        const SizedBox(height: 12),
                        TextField(
                          controller: _userCtrl,
                          autocorrect: false,
                          textInputAction: TextInputAction.next,
                          decoration: InputDecoration(
                            labelText: s.usernameOptional,
                            prefixIcon: const Icon(Icons.person_outline_rounded),
                          ),
                        ),
                        const SizedBox(height: 12),
                        TextField(
                          controller: _passCtrl,
                          obscureText: _obscurePass,
                          textInputAction: TextInputAction.next,
                          decoration: InputDecoration(
                            labelText: s.passwordOptional,
                            prefixIcon: const Icon(Icons.lock_outline_rounded),
                            suffixIcon: IconButton(
                              icon: Icon(_obscurePass ? Icons.visibility_outlined : Icons.visibility_off_outlined),
                              onPressed: () => setState(() => _obscurePass = !_obscurePass),
                            ),
                          ),
                        ),
                        const SizedBox(height: 12),
                        TextField(
                          controller: _tokenCtrl,
                          obscureText: _obscurePass,
                          autocorrect: false,
                          textInputAction: TextInputAction.done,
                          onSubmitted: (_) => _submit(),
                          decoration: InputDecoration(
                            labelText: s.deviceTokenOptional,
                            hintText: 'ct_dev_...',
                            prefixIcon: const Icon(Icons.vpn_key_outlined),
                          ),
                        ),
                        if (_errorText != null) ...[
                          const SizedBox(height: 12),
                          Container(
                            padding: const EdgeInsets.all(12),
                            decoration: BoxDecoration(
                              color: theme.colorScheme.error.withValues(alpha: 0.14),
                              borderRadius: BorderRadius.circular(10),
                              border: Border.all(color: theme.colorScheme.error.withValues(alpha: 0.4)),
                            ),
                            child: Text(
                              _errorText!,
                              style: TextStyle(color: theme.colorScheme.error, fontSize: 13),
                            ),
                          ),
                        ],
                        const SizedBox(height: 18),
                        FilledButton.icon(
                          onPressed: _testing ? null : _submit,
                          icon: _testing
                              ? const SizedBox(
                                  width: 16,
                                  height: 16,
                                  child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                                )
                              : const Icon(Icons.bolt_rounded),
                          label: Text(_testing ? s.testingConnection : s.testAndSave),
                        ),
                      ],
                    ),
                  ),
                ),
                if (widget.controller.offline.completedItems.isNotEmpty) ...[
                  const SizedBox(height: 16),
                  OutlinedButton.icon(
                    onPressed: () {
                      unawaited(
                        Navigator.of(context).push(
                          MaterialPageRoute<void>(
                            builder: (_) => OfflineDownloadsScreen(controller: widget.controller),
                          ),
                        ),
                      );
                    },
                    icon: const Icon(Icons.offline_pin_rounded, color: CinemaColors.success),
                    label: Text('${s.offlineDownloads} (${widget.controller.offline.completedItems.length})'),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}
