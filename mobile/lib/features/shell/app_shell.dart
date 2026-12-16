import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../app/app_controller.dart';
import '../../app/theme.dart';
import '../../core/i18n/app_strings.dart';
import '../audio/mini_audio_bar.dart';
import '../downloads/downloads_screen.dart';
import '../media_library/media_library_screen.dart';
import '../movies/discover_screen.dart';
import '../offline/offline_screen.dart';
import '../search/resource_search_screen.dart';
import '../settings/settings_screen.dart';

class AppShell extends StatefulWidget {
  const AppShell({super.key, required this.controller});

  final AppController controller;

  @override
  State<AppShell> createState() => _AppShellState();
}

class _AppShellState extends State<AppShell> {
  int _index = 0;
  // Lazily mount tabs on first visit so unused screens do not fetch catalogs
  // or keep hidden subtrees alive at app startup (major battery & RAM win).
  final Set<int> _mountedTabs = {0};

  @override
  void initState() {
    super.initState();
    widget.controller.setActiveTabIndex(_index);
  }

  void _selectTab(int next) {
    if (_index == next) return;
    setState(() {
      _index = next;
      _mountedTabs.add(next);
    });
    widget.controller.setActiveTabIndex(next);
  }

  Widget _buildTabPage(int idx, String? serverId) {
    if (!_mountedTabs.contains(idx)) return const SizedBox.shrink();
    switch (idx) {
      case 0:
        return MediaLibraryScreen(key: ValueKey('media_$serverId'), controller: widget.controller);
      case 1:
        return DiscoverScreen(key: ValueKey('discover_$serverId'), controller: widget.controller);
      case 2:
        return ResourceSearchScreen(key: ValueKey('search_$serverId'), controller: widget.controller);
      case 3:
        return DownloadsScreen(key: ValueKey('downloads_$serverId'), controller: widget.controller);
      default:
        return SettingsScreen(key: ValueKey('settings_$serverId'), controller: widget.controller);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final wide = MediaQuery.sizeOf(context).width >= 760;
    final srv = widget.controller.activeServer;

    final destinations = [
      (icon: Icons.video_library_outlined, selected: Icons.video_library_rounded, label: s.tabMedia),
      (icon: Icons.movie_creation_outlined, selected: Icons.movie_creation_rounded, label: s.tabDiscover),
      (icon: Icons.travel_explore_outlined, selected: Icons.travel_explore_rounded, label: s.tabSearch),
      (icon: Icons.download_outlined, selected: Icons.download_rounded, label: s.tabDownloads),
      (icon: Icons.tune_outlined, selected: Icons.tune_rounded, label: s.tabSettings),
    ];

    final pages = [
      for (var i = 0; i < 5; i++) _buildTabPage(i, srv?.id),
    ];

    final appBar = AppBar(
      title: Row(
        children: [
          const Icon(Icons.play_circle_filled_rounded, color: CinemaColors.accent, size: 24),
          const SizedBox(width: 8),
          Flexible(
            child: Text(
              destinations[_index].label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
      actions: [
        if (srv != null)
          ValueListenableBuilder<int>(
            valueListenable: widget.controller.stateVersion,
            builder: (_, _, _) => Padding(
              padding: const EdgeInsets.only(right: 12),
              child: Chip(
                visualDensity: VisualDensity.compact,
                avatar: Icon(
                  Icons.circle,
                  size: 9,
                  color: widget.controller.connectionError == null
                      ? CinemaColors.success
                      : CinemaColors.warning,
                ),
                label: Text(
                  srv.hasLanUrl
                      ? '${srv.name} · ${widget.controller.isUsingLan ? 'LAN' : 'WAN'}'
                      : srv.name,
                  style: const TextStyle(fontSize: 12),
                ),
              ),
            ),
          ),
      ],
    );

    Widget buildContent() {
      return Column(
        children: [
          ValueListenableBuilder<int>(
            valueListenable: widget.controller.stateVersion,
            builder: (context, _, _) {
              final warnings = widget.controller.appState?.warnings ?? const <String>[];
              final connErr = widget.controller.connectionError;
              if (connErr != null) {
                return Material(
                  color: CinemaColors.warning.withValues(alpha: 0.18),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
                    child: Row(
                      children: [
                        const Icon(Icons.cloud_off_rounded, size: 18, color: CinemaColors.warning),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            s.serverUnreachable,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600),
                          ),
                        ),
                        if (widget.controller.offline.completedItems.isNotEmpty)
                          TextButton(
                            onPressed: () {
                              unawaited(
                                Navigator.of(context).push(
                                  MaterialPageRoute<void>(
                                    builder: (_) => OfflineDownloadsScreen(controller: widget.controller),
                                  ),
                                ),
                              );
                            },
                            child: Text(s.offlineDownloads),
                          ),
                        TextButton(
                          onPressed: () => unawaited(widget.controller.refreshState()),
                          child: Text(s.retry),
                        ),
                      ],
                    ),
                  ),
                );
              }
              if (warnings.isNotEmpty) {
                return Material(
                  color: CinemaColors.warning.withValues(alpha: 0.14),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 6),
                    child: Row(
                      children: [
                        const Icon(Icons.warning_amber_rounded, size: 16, color: CinemaColors.warning),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            warnings.map(s.translateServerMessage).join(' · '),
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(fontSize: 12),
                          ),
                        ),
                      ],
                    ),
                  ),
                );
              }
              return const SizedBox.shrink();
            },
          ),
          Expanded(child: IndexedStack(index: _index, children: pages)),
          MiniAudioBar(audio: widget.controller.audio),
        ],
      );
    }

    Widget buildDownloadsIcon(IconData iconData) {
      return ValueListenableBuilder<int>(
        valueListenable: widget.controller.stateVersion,
        builder: (_, _, _) {
          final activeCount = (widget.controller.appState?.torrents ?? const [])
              .where((t) => !t.isCompleted && t.started)
              .length;
          return activeCount > 0
              ? Badge.count(count: activeCount, child: Icon(iconData))
              : Icon(iconData);
        },
      );
    }

    if (wide) {
      return Scaffold(
        appBar: appBar,
        body: Row(
          children: [
            NavigationRail(
              selectedIndex: _index,
              onDestinationSelected: _selectTab,
              labelType: NavigationRailLabelType.all,
              destinations: [
                for (var i = 0; i < destinations.length; i++)
                  NavigationRailDestination(
                    icon: i == 3 ? buildDownloadsIcon(destinations[i].icon) : Icon(destinations[i].icon),
                    selectedIcon: i == 3 ? buildDownloadsIcon(destinations[i].selected) : Icon(destinations[i].selected),
                    label: Text(destinations[i].label),
                  ),
              ],
            ),
            const VerticalDivider(width: 1),
            Expanded(child: buildContent()),
          ],
        ),
      );
    }

    return Scaffold(
      appBar: appBar,
      body: buildContent(),
      bottomNavigationBar: DecoratedBox(
        decoration: const BoxDecoration(
          border: Border(top: BorderSide(color: CinemaColors.darkBorder, width: 1)),
        ),
        child: NavigationBar(
          selectedIndex: _index,
          onDestinationSelected: _selectTab,
          destinations: [
            for (var i = 0; i < destinations.length; i++)
              NavigationDestination(
                icon: i == 3 ? buildDownloadsIcon(destinations[i].icon) : Icon(destinations[i].icon),
                selectedIcon: i == 3 ? buildDownloadsIcon(destinations[i].selected) : Icon(destinations[i].selected),
                label: destinations[i].label,
              ),
          ],
        ),
      ),
    );
  }
}
