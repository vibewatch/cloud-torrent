import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import 'app/app.dart';
import 'app/app_controller.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // Cap Flutter's decoded image cache to avoid GPU/RAM churn when scrolling large poster walls.
  PaintingBinding.instance.imageCache.maximumSize = 120;
  PaintingBinding.instance.imageCache.maximumSizeBytes = 60 << 20;
  MediaKit.ensureInitialized();

  final controller = AppController();
  await controller.init();

  runApp(CloudTorrentApp(controller: controller));
}
