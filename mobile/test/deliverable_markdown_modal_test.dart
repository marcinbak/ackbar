import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_markdown/flutter_markdown.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:ackbar_mobile/core/models/work_task.dart';
import 'package:ackbar_mobile/core/services/external_url_launcher.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/features/tasks/presentation/deliverable_markdown_modal.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  GoogleFonts.config.allowRuntimeFetching = false;

  testWidgets(
      'DeliverableMarkdownModal wraps Markdown in SelectionArea and opens table links',
      (tester) async {
    final opened = <String>[];
    final launcher = ExternalUrlLauncher(
      nativeOpener: (url) async {
        opened.add(url);
        return true;
      },
      clipboardWriter: (_) async {},
    );
    final deliverable = TaskDeliverable(
      id: 'del-1',
      taskId: 'task-1',
      kind: 'plan',
      title: 'Link Plan',
      contentMd: '| Ref | Link |\n'
          '| --- | --- |\n'
          '| PR | [View PR](https://github.com/org/repo/pull/42) |',
      createdAt: DateTime.utc(2026, 12, 23),
    );

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          externalUrlLauncherProvider.overrideWithValue(launcher),
        ],
        child: MaterialApp(
          theme: AppTheme.darkTheme,
          home: DeliverableMarkdownModal(deliverable: deliverable),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byType(SelectionArea), findsOneWidget);
    final md = tester.widget<Markdown>(find.byType(Markdown));
    expect(md.selectable, isFalse);

    final richFinder = find.descendant(
      of: find.byType(SelectionArea),
      matching: find.byType(RichText),
    );
    var tapped = false;
    for (final element in richFinder.evaluate()) {
      final renderObj = element.renderObject;
      if (renderObj is! RenderParagraph) continue;
      final plain = renderObj.text.toPlainText();
      final start = plain.indexOf('View PR');
      if (start == -1) continue;
      final boxes = renderObj.getBoxesForSelection(
        TextSelection(
          baseOffset: start,
          extentOffset: start + 'View PR'.length,
        ),
      );
      await tester.tapAt(renderObj.localToGlobal(boxes.first.toRect().center));
      await tester.pumpAndSettle();
      tapped = true;
      break;
    }

    expect(tapped, isTrue);
    expect(tester.takeException(), isNull);
    expect(opened, ['https://github.com/org/repo/pull/42']);
  });
}
