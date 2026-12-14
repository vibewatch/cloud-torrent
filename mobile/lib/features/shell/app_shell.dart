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

  @override
  Widget build(BuildContext context) {
    final s = AppStrings.of(context);
    final wide = MediaQuery.sizeOf(context).width >= 760;
    final srv = widget.controller.activeServer;
    final activeCount = (widget.controller.appState?.torrents ?? const [])
        .where((t) => !t.isCompleted && t.started)
        .length;

    final destinations = [
      (icon: Icons.video_library_outlined, selected: Icons.video_library_rounded, label: s.tabMedia),
      (icon: Icons.movie_creation_outlined, selected: Icons.movie_creation_rounded, label: s.tabDiscover),
      (icon: Icons.travel_explore_outlined, selected: Icons.travel_explore_rounded, label: s.tabSearch),
      (icon: Icons.download_outlined, selected: Icons.download_rounded, label: s.tabDownloads),
      (icon: Icons.tune_outlined, selected: Icons.tune_rounded, label: s.tabSettings),
    ];

    final pages = [
      MediaLibraryScreen(key: ValueKey('media_${srv?.id}'), controller: widget.controller),
      DiscoverScreen(key: ValueKey('discover_${srv?.id}'), controller: widget.controller),
      ResourceSearchScreen(key: ValueKey('search_${srv?.id}'), controller: widget.controller),
      DownloadsScreen(key: ValueKey('downloads_${srv?.id}'), controller: widget.controller),
      SettingsScreen(key: ValueKey('settings_${srv?.id}'), controller: widget.controller),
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
          Padding(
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
      ],
    );

    Widget buildContent() {
      final warnings = widget.controller.appState?.warnings ?? const <String>[];
      final connErr = widget.controller.connectionError;
      return Column(
        children: [
          if (connErr != null)
            Material(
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
            )
          else if (warnings.isNotEmpty)
            Material(
              color: CinemaColors.warning.withValues(alpha: 0.14),
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 6),
                child: Row(
                  children: [
                    const Icon(Icons.warning_amber_rounded, size: 16, color: CinemaColors.warning),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(warnings.first, maxLines: 2, overflow: TextOverflow.ellipsis, style: const TextStyle(fontSize: 12)),
                    ),
                  ],
                ),
              ),
            ),
          Expanded(child: IndexedStack(index: _index, children: pages)),
          MiniAudioBar(audio: widget.controller.audio),
        ],
      );
    }

    if (wide) {
      return Scaffold(
        appBar: appBar,
        body: Row(
          children: [
            NavigationRail(
              selectedIndex: _index,
              onDestinationSelected: (i) => setState(() => _index = i),
              labelType: NavigationRailLabelType.all,
              destinations: [
                for (var i = 0; i < destinations.length; i++)
                  NavigationRailDestination(
                    icon: i == 3 && activeCount > 0
                        ? Badge.count(count: activeCount, child: Icon(destinations[i].icon))
                        : Icon(destinations[i].icon),
                    selectedIcon: i == 3 && activeCount > 0
                        ? Badge.count(count: activeCount, child: Icon(destinations[i].selected))
                        : Icon(destinations[i].selected),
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
          onDestinationSelected: (i) => setState(() => _index = i),
          destinations: [
            for (var i = 0; i < destinations.length; i++)
              NavigationDestination(
                icon: i == 3 && activeCount > 0
                    ? Badge.count(count: activeCount, child: Icon(destinations[i].icon))
                    : Icon(destinations[i].icon),
                selectedIcon: i == 3 && activeCount > 0
                    ? Badge.count(count: activeCount, child: Icon(destinations[i].selected))
                    : Icon(destinations[i].selected),
                label: destinations[i].label,
              ),
          ],
        ),
      ),
    );
  }
}
