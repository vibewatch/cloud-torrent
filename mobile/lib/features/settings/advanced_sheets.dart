import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../../core/utils/formatters.dart';
import '../../core/widgets/cinema_widgets.dart';

class FamilyProfilesSheet extends StatefulWidget {
  const FamilyProfilesSheet({super.key, required this.controller});

  final AppController controller;

  @override
  State<FamilyProfilesSheet> createState() => _FamilyProfilesSheetState();
}

class _FamilyProfilesSheetState extends State<FamilyProfilesSheet> {
  List<Map<String, dynamic>> _profiles = const [];
  bool _loading = true;
  final _nameCtrl = TextEditingController();
  final _pinCtrl = TextEditingController();
  String _role = 'viewer';
  String? _status;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _pinCtrl.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final list = await widget.controller.client!.listProfiles();
      if (mounted) setState(() { _profiles = list; _loading = false; });
    } catch (e) {
      if (mounted) setState(() { _status = e.toString(); _loading = false; });
    }
  }

  Future<void> _select(Map<String, dynamic> p) async {
    final id = p['id']?.toString() ?? 'default';
    final hasPin = p['hasPin'] == true;
    if (hasPin && id != widget.controller.activeProfileId) {
      final pinCtrl = TextEditingController();
      final ok = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: Text('${p['name']} PIN'),
          content: TextField(controller: pinCtrl, obscureText: true, keyboardType: TextInputType.number),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx, false), child: Text(AppStrings.of(ctx).cancel)),
            FilledButton(
              onPressed: () async {
                final verified = await widget.controller.client!.verifyProfilePin(id, pinCtrl.text.trim());
                if (ctx.mounted) Navigator.pop(ctx, verified);
              },
              child: Text(AppStrings.of(ctx).confirm),
            ),
          ],
        ),
      );
      pinCtrl.dispose();
      if (ok != true) return;
    } else if (id != widget.controller.activeProfileId) {
      // Obtain a server-signed profile token even when no PIN is configured so
      // non-admin sessions stay cleanly synchronized with the backend.
      final verified = await widget.controller.client?.verifyProfilePin(id, '') ?? false;
      if (!verified) return;
    }
    await widget.controller.setActiveProfile(id);
    if (mounted) setState(() => _status = 'Active: ${p['name']}');
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return SafeArea(
      child: Padding(
        padding: EdgeInsets.fromLTRB(18, 18, 18, MediaQuery.viewInsetsOf(context).bottom + 18),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              CinemaSheetHeader(title: s.familyProfiles),
              const SizedBox(height: 10),
              if (_loading)
                const Center(child: Padding(padding: EdgeInsets.all(16), child: CircularProgressIndicator()))
              else
                for (final p in _profiles)
                  ListTile(
                    dense: true,
                    leading: Text(p['avatar']?.toString() ?? '🍿', style: const TextStyle(fontSize: 22)),
                    title: Text('${p['name']} (${p['role']})${p['hasPin'] == true ? ' 🔒' : ''}'),
                    trailing: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        if (p['id'] == widget.controller.activeProfileId)
                          const Icon(Icons.check_circle_rounded, color: CinemaColors.accent),
                        if (p['id'] != 'default')
                          IconButton(
                            icon: const Icon(Icons.delete_outline_rounded, size: 18),
                            onPressed: () async {
                              await widget.controller.client!.deleteProfile(p['id'].toString());
                              if (widget.controller.activeProfileId == p['id']) {
                                await widget.controller.setActiveProfile('default');
                              }
                              await _load();
                            },
                          ),
                      ],
                    ),
                    onTap: () => unawaited(_select(p)),
                  ),
              const Divider(),
              TextField(controller: _nameCtrl, decoration: InputDecoration(labelText: s.isZh ? '新成员名称' : 'New profile name')),
              const SizedBox(height: 8),
              Wrap(
                spacing: 8,
                children: [
                  for (final r in const ['viewer', 'kid', 'admin'])
                    ChoiceChip(label: Text(r), selected: _role == r, onSelected: (_) => setState(() => _role = r)),
                ],
              ),
              const SizedBox(height: 8),
              TextField(controller: _pinCtrl, obscureText: true, keyboardType: TextInputType.number, decoration: InputDecoration(labelText: s.isZh ? '可选 PIN 码' : 'Optional PIN')),
              const SizedBox(height: 10),
              FilledButton(
                onPressed: () async {
                  if (_nameCtrl.text.trim().isEmpty) return;
                  try {
                    await widget.controller.client!.saveProfile(
                      name: _nameCtrl.text.trim(),
                      role: _role,
                      avatar: _role == 'kid' ? '🧸' : _role == 'admin' ? '🎬' : '🍿',
                      pin: _pinCtrl.text.trim().isEmpty ? null : _pinCtrl.text.trim(),
                    );
                    _nameCtrl.clear();
                    _pinCtrl.clear();
                    await _load();
                  } catch (e) {
                    setState(() => _status = e.toString());
                  }
                },
                child: Text(s.add),
              ),
              if (_status != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(_status!)),
            ],
          ),
        ),
      ),
    );
  }
}

class StorageGuardianSheet extends StatefulWidget {
  const StorageGuardianSheet({super.key, required this.controller});

  final AppController controller;

  @override
  State<StorageGuardianSheet> createState() => _StorageGuardianSheetState();
}

class _StorageGuardianSheetState extends State<StorageGuardianSheet> {
  Map<String, dynamic>? _data;
  final Set<String> _selected = {};
  bool _loading = true;
  String? _status;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    setState(() => _loading = true);
    try {
      final resp = await widget.controller.client!.getStorageOverview();
      if (mounted) setState(() { _data = resp; _loading = false; });
    } catch (e) {
      if (mounted) setState(() { _status = e.toString(); _loading = false; });
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final roots = (_data?['roots'] as List?)?.whereType<Map<String, dynamic>>().toList() ?? const [];
    final watchedOld = (_data?['watchedOld'] as List?)?.whereType<Map<String, dynamic>>().toList() ?? const [];
    final unimported = (_data?['unimportedDownloads'] as List?)?.whereType<Map<String, dynamic>>().toList() ?? const [];
    final candidates = [...watchedOld, ...unimported];

    return SafeArea(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              CinemaSheetHeader(title: s.storageGuardian),
              const SizedBox(height: 10),
              if (_loading)
                const Center(child: Padding(padding: EdgeInsets.all(16), child: CircularProgressIndicator()))
              else ...[
                for (final r in roots) ...[
                  Text('${r['name']} · ${formatBytes((r['freeBytes'] as num?)?.toInt() ?? 0)} free / ${formatBytes((r['totalBytes'] as num?)?.toInt() ?? 0)}',
                      style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 13)),
                  const SizedBox(height: 4),
                  LinearProgressIndicator(
                    value: (((r['usedPct'] as num?)?.toDouble() ?? 0) / 100.0).clamp(0.0, 1.0),
                    color: r['lowSpace'] == true ? CinemaColors.danger : CinemaColors.accent,
                  ),
                  const SizedBox(height: 10),
                ],
                for (final c in candidates.take(20))
                  CheckboxListTile(
                    dense: true,
                    value: _selected.contains(c['itemId']?.toString()),
                    onChanged: (v) {
                      final id = c['itemId']?.toString() ?? '';
                      setState(() {
                        if (v == true) {
                          _selected.add(id);
                        } else {
                          _selected.remove(id);
                        }
                      });
                    },
                    title: Text(c['title']?.toString() ?? '', maxLines: 1, overflow: TextOverflow.ellipsis),
                    subtitle: Text('${c['reason']} · ${formatBytes((c['size'] as num?)?.toInt() ?? 0)}'),
                  ),
                if (candidates.isNotEmpty)
                  FilledButton(
                    onPressed: _selected.isEmpty
                        ? null
                        : () async {
                            try {
                              final res = await widget.controller.client!.runStorageCleanup(_selected.toList());
                              _selected.clear();
                              _status = 'Freed ${formatBytes((res['freedBytes'] as num?)?.toInt() ?? 0)}';
                              await _load();
                            } catch (e) {
                              setState(() => _status = e.toString());
                            }
                          },
                    child: Text('${s.delete} (${_selected.length})'),
                  ),
                const SizedBox(height: 8),
                OutlinedButton.icon(
                  onPressed: () async {
                    try {
                      final prev = await widget.controller.client!.previewJunk();
                      final items = (prev['items'] as List?)?.whereType<Map<String, dynamic>>().toList() ?? const [];
                      if (items.isEmpty) {
                        setState(() => _status = s.isZh ? '未发现残留垃圾或空目录' : 'No leftover junk or empty folders found');
                        return;
                      }
                      final res = await widget.controller.client!.cleanJunk(
                        items.map((e) => e['path'].toString()).toList(),
                      );
                      setState(() => _status = 'Swept ${(res['deleted'] as List?)?.length ?? 0} item(s), freed ${formatBytes((res['freedBytes'] as num?)?.toInt() ?? 0)}');
                      await _load();
                    } catch (e) {
                      setState(() => _status = e.toString());
                    }
                  },
                  icon: const Icon(Icons.cleaning_services_outlined, size: 18),
                  label: Text(s.sweepJunk),
                ),
              ],
              if (_status != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(_status!)),
            ],
          ),
        ),
      ),
    );
  }
}

class WatchSyncSheet extends StatefulWidget {
  const WatchSyncSheet({super.key, required this.controller});

  final AppController controller;

  @override
  State<WatchSyncSheet> createState() => _WatchSyncSheetState();
}

class _WatchSyncSheetState extends State<WatchSyncSheet> {
  final _traktIdCtrl = TextEditingController();
  final _traktTokenCtrl = TextEditingController();
  final _doubanCtrl = TextEditingController();
  bool _connected = false;
  String? _status;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _traktIdCtrl.dispose();
    _traktTokenCtrl.dispose();
    _doubanCtrl.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final cfg = await widget.controller.client!.getSyncConfig();
      if (!mounted) return;
      setState(() {
        _traktIdCtrl.text = cfg['traktClientId']?.toString() ?? '';
        _doubanCtrl.text = cfg['doubanUserId']?.toString() ?? '';
        _connected = cfg['traktConnected'] == true;
      });
    } catch (_) {}
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return SafeArea(
      child: Padding(
        padding: EdgeInsets.fromLTRB(18, 18, 18, MediaQuery.viewInsetsOf(context).bottom + 18),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              CinemaSheetHeader(title: s.watchSync),
              const SizedBox(height: 10),
              TextField(controller: _traktIdCtrl, decoration: InputDecoration(labelText: s.traktClientId)),
              const SizedBox(height: 8),
              TextField(
                controller: _traktTokenCtrl,
                obscureText: true,
                decoration: InputDecoration(labelText: s.traktAccessToken, hintText: _connected ? '••••••' : ''),
              ),
              const SizedBox(height: 8),
              TextField(controller: _doubanCtrl, decoration: InputDecoration(labelText: s.doubanUserId)),
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: FilledButton(
                      onPressed: () async {
                        try {
                          await widget.controller.client!.saveSyncConfig(
                            traktClientId: _traktIdCtrl.text.trim(),
                            traktAccessToken: _traktTokenCtrl.text.trim().isEmpty ? null : _traktTokenCtrl.text.trim(),
                            doubanUserId: _doubanCtrl.text.trim(),
                          );
                          _traktTokenCtrl.clear();
                          await _load();
                          setState(() => _status = s.save);
                        } catch (e) {
                          setState(() => _status = e.toString());
                        }
                      },
                      child: Text(s.save),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: OutlinedButton(
                      onPressed: !_connected
                          ? null
                          : () async {
                              try {
                                await widget.controller.client!.pushTraktHistory();
                                setState(() => _status = s.traktSyncComplete);
                              } catch (e) {
                                setState(() => _status = e.toString());
                              }
                            },
                      child: Text(s.pushTrakt),
                    ),
                  ),
                ],
              ),
              if (_status != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(_status!)),
            ],
          ),
        ),
      ),
    );
  }
}

class FleetNodesSheet extends StatefulWidget {
  const FleetNodesSheet({super.key, required this.controller});

  final AppController controller;

  @override
  State<FleetNodesSheet> createState() => _FleetNodesSheetState();
}

class _FleetNodesSheetState extends State<FleetNodesSheet> {
  List<Map<String, dynamic>> _nodes = const [];
  bool _loading = true;
  final _nameCtrl = TextEditingController();
  final _urlCtrl = TextEditingController();
  String? _status;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _urlCtrl.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final list = await widget.controller.client!.getFleetOverview();
      if (mounted) setState(() { _nodes = list; _loading = false; });
    } catch (e) {
      if (mounted) setState(() { _status = e.toString(); _loading = false; });
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return SafeArea(
      child: Padding(
        padding: EdgeInsets.fromLTRB(18, 18, 18, MediaQuery.viewInsetsOf(context).bottom + 18),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              CinemaSheetHeader(title: s.fleetNodes),
              const SizedBox(height: 10),
              if (_loading)
                const Center(child: Padding(padding: EdgeInsets.all(16), child: CircularProgressIndicator()))
              else
                for (final n in _nodes)
                  ListTile(
                    dense: true,
                    leading: Icon(Icons.circle, size: 10, color: n['online'] == true ? CinemaColors.success : CinemaColors.danger),
                    title: Text('${n['name']} ${n['version'] != null ? '· v${n['version']}' : ''}'),
                    subtitle: Text(
                      n['online'] == true
                          ? '${n['torrents']} transfers · ${formatBytes((n['freeBytes'] as num?)?.toInt() ?? 0)} free'
                          : (n['error']?.toString() ?? 'Offline'),
                    ),
                    trailing: IconButton(
                      icon: const Icon(Icons.delete_outline_rounded, size: 18),
                      onPressed: () async {
                        await widget.controller.client!.deleteFleetNode(n['id'].toString());
                        await _load();
                      },
                    ),
                  ),
              const Divider(),
              TextField(controller: _nameCtrl, decoration: InputDecoration(labelText: s.nodeNameHint)),
              const SizedBox(height: 8),
              TextField(controller: _urlCtrl, decoration: InputDecoration(labelText: s.nodeUrlHint)),
              const SizedBox(height: 10),
              FilledButton(
                onPressed: () async {
                  if (_urlCtrl.text.trim().isEmpty) return;
                  try {
                    await widget.controller.client!.saveFleetNode(
                      name: _nameCtrl.text.trim(),
                      baseUrl: _urlCtrl.text.trim(),
                    );
                    _nameCtrl.clear();
                    _urlCtrl.clear();
                    await _load();
                  } catch (e) {
                    setState(() => _status = e.toString());
                  }
                },
                child: Text(s.add),
              ),
              if (_status != null) Padding(padding: const EdgeInsets.only(top: 8), child: Text(_status!)),
            ],
          ),
        ),
      ),
    );
  }
}

class SecurityAuditSheet extends StatefulWidget {
  const SecurityAuditSheet({super.key, required this.controller});

  final AppController controller;

  @override
  State<SecurityAuditSheet> createState() => _SecurityAuditSheetState();
}

class _SecurityAuditSheetState extends State<SecurityAuditSheet> {
  List<Map<String, dynamic>> _events = const [];
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final list = await widget.controller.client!.getAuditLog();
      if (mounted) setState(() { _events = list; _loading = false; });
    } catch (_) {
      if (mounted) setState(() => _loading = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return SafeArea(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            CinemaSheetHeader(title: s.securityAuditLog),
            const SizedBox(height: 10),
            if (_loading)
              const Center(child: Padding(padding: EdgeInsets.all(16), child: CircularProgressIndicator()))
            else if (_events.isEmpty)
              Padding(padding: const EdgeInsets.all(12), child: Text(s.isZh ? '暂无安全审计记录' : 'No audit events recorded yet'))
            else
              Flexible(
                child: ListView.builder(
                  shrinkWrap: true,
                  itemCount: _events.length > 30 ? 30 : _events.length,
                  itemBuilder: (_, idx) {
                    final ev = _events[idx];
                    return ListTile(
                      dense: true,
                      title: Text(ev['action']?.toString() ?? '', style: const TextStyle(fontWeight: FontWeight.w600)),
                      subtitle: Text('${ev['time']} · ${ev['ip']} · ${ev['profile']}'),
                    );
                  },
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class TransferHistorySheet extends StatefulWidget {
  const TransferHistorySheet({super.key, required this.controller});

  final AppController controller;

  @override
  State<TransferHistorySheet> createState() => _TransferHistorySheetState();
}

class _TransferHistorySheetState extends State<TransferHistorySheet> {
  List<Map<String, dynamic>> _items = const [];
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final list = await widget.controller.client!.getTransferHistory();
      if (mounted) setState(() { _items = list; _loading = false; });
    } catch (_) {
      if (mounted) setState(() => _loading = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    return SafeArea(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(child: Text(s.transferHistory, style: AppTextStyles.sheetTitle)),
                if (_items.isNotEmpty)
                  TextButton(
                    onPressed: () async {
                      await widget.controller.client!.clearTransferHistory();
                      await _load();
                    },
                    child: Text(s.delete),
                  ),
              ],
            ),
            const SizedBox(height: 8),
            if (_loading)
              const Center(child: Padding(padding: EdgeInsets.all(16), child: CircularProgressIndicator()))
            else if (_items.isEmpty)
              Padding(padding: const EdgeInsets.all(12), child: Text(s.noDownloads))
            else
              Flexible(
                child: ListView.builder(
                  shrinkWrap: true,
                  itemCount: _items.length > 40 ? 40 : _items.length,
                  itemBuilder: (_, idx) {
                    final it = _items[idx];
                    return ListTile(
                      dense: true,
                      leading: Icon(
                        it['outcome'] == 'completed' ? Icons.check_circle_outline_rounded : Icons.swap_horiz_rounded,
                        color: it['outcome'] == 'completed' ? CinemaColors.success : CinemaColors.accent,
                        size: 18,
                      ),
                      title: Text(it['name']?.toString() ?? '', maxLines: 1, overflow: TextOverflow.ellipsis),
                      subtitle: Text('${it['outcome']} · ${formatBytes((it['size'] as num?)?.toInt() ?? 0)}'),
                    );
                  },
                ),
              ),
          ],
        ),
      ),
    );
  }
}
