import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/transcript.dart';
import 'package:ackbar_mobile/core/services/external_url_launcher.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/features/transcript/presentation/transcript_turn_bubble.dart';

Widget _wrapBubble(Widget child, {ExternalUrlLauncher? launcher}) {
  return ProviderScope(
    overrides: [
      if (launcher != null)
        externalUrlLauncherProvider.overrideWithValue(launcher),
    ],
    child: MaterialApp(
      theme: AppTheme.darkTheme,
      home: Scaffold(
        body: SingleChildScrollView(child: child),
      ),
    ),
  );
}

bool _hasBoldSpan(InlineSpan span, String text) {
  if (span is TextSpan) {
    if (span.text == text && span.style?.fontWeight == FontWeight.w700) {
      return true;
    }
    if (span.children != null) {
      for (final child in span.children!) {
        if (_hasBoldSpan(child, text)) return true;
      }
    }
  }
  return false;
}

Future<void> _tapRichTextSubstring(WidgetTester tester, String target) async {
  final finder = find.descendant(
    of: find.byType(SelectionArea),
    matching: find.byType(RichText),
  );
  for (final element in finder.evaluate()) {
    final renderObj = element.renderObject;
    if (renderObj is! RenderParagraph) continue;
    final plain = renderObj.text.toPlainText();
    final start = plain.indexOf(target);
    if (start == -1) continue;
    final boxes = renderObj.getBoxesForSelection(
      TextSelection(baseOffset: start, extentOffset: start + target.length),
    );
    expect(boxes, isNotEmpty);
    final rect = boxes.first.toRect();
    // Avoid exact glyph boundaries where RenderParagraph's half-open hit test can miss after float round-tripping.
    final localPoint = Offset(
      rect.left + math.min(4.0, rect.width / 2),
      rect.center.dy,
    );
    await tester.tapAt(renderObj.localToGlobal(localPoint));
    await tester.pumpAndSettle();
    return;
  }
  fail('Could not find rendered RichText substring: $target');
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  GoogleFonts.config.allowRuntimeFetching = false;

  final testSession = Session(
    id: 'antigravity:local:test-sess-1',
    agent: 'antigravity',
    host: 'local',
    nativeId: 'test-sess-1',
    cwd: '/tmp',
    state: SessionState.working,
    startedAt: DateTime.utc(2026, 11, 1),
    lastEventAt: DateTime.utc(2026, 11, 1),
  );

  TranscriptMessage makeMsg(String role, String content) => TranscriptMessage(
        role: role,
        content: content,
        timestamp: DateTime.utc(2026, 11, 1, 12, 0, 0),
      );

  testWidgets(
      'Assistant TranscriptTurnBubble renders markdown bold without literal asterisks',
      (tester) async {
    const rawContent =
        'Point 3 controls **what shopping, pricing, and technical build data** in the app.';

    await tester.pumpWidget(
      _wrapBubble(
        TranscriptTurnBubble(
          message: makeMsg('assistant', rawContent),
          index: 0,
          session: testSession,
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byType(SelectionArea), findsOneWidget);
    expect(find.textContaining('**'), findsNothing);
    expect(
      find.textContaining('what shopping, pricing, and technical build data',
          findRichText: true),
      findsOneWidget,
    );

    final richTexts = tester.widgetList<RichText>(
      find.descendant(
        of: find.byType(SelectionArea),
        matching: find.byType(RichText),
      ),
    );
    final hasBold = richTexts.any((rt) => _hasBoldSpan(
          rt.text,
          'what shopping, pricing, and technical build data',
        ));
    expect(hasBold, isTrue);
  });

  testWidgets(
      'User TranscriptTurnBubble renders markdown bold without literal asterisks',
      (tester) async {
    const rawContent =
        'Point 3 controls **what shopping, pricing, and technical build data** in the app.';

    await tester.pumpWidget(
      _wrapBubble(
        TranscriptTurnBubble(
          message: makeMsg('user', rawContent),
          index: 0,
          session: testSession,
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.byType(SelectionArea), findsOneWidget);
    expect(find.textContaining('**'), findsNothing);
    expect(
      find.textContaining('what shopping, pricing, and technical build data',
          findRichText: true),
      findsOneWidget,
    );

    final richTexts = tester.widgetList<RichText>(
      find.descendant(
        of: find.byType(SelectionArea),
        matching: find.byType(RichText),
      ),
    );
    final hasBold = richTexts.any((rt) => _hasBoldSpan(
          rt.text,
          'what shopping, pricing, and technical build data',
        ));
    expect(hasBold, isTrue);
  });

  group('Markdown link taps', () {
    testWidgets('opens link-only cell inside formatted table', (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async {},
      );
      const md = '| Item | Link |\n'
          '| --- | --- |\n'
          '| PR | [Open PR](https://github.com/org/repo/pull/1) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Open PR');
      expect(tester.takeException(), isNull);
      expect(opened, ['https://github.com/org/repo/pull/1']);
    });

    testWidgets('opens http link in mixed-text table cell', (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async {},
      );
      const md = '| Note |\n'
          '| --- |\n'
          '| See [Docs](http://127.0.0.1:8080/docs) here |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Docs');
      expect(tester.takeException(), isNull);
      expect(opened, ['http://127.0.0.1:8080/docs']);
    });

    testWidgets('opens bare autolink URL inside table cell', (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async {},
      );
      const md = '| URL |\n'
          '| --- |\n'
          '| https://example.com/status |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'https://example.com/status');
      expect(tester.takeException(), isNull);
      expect(opened, ['https://example.com/status']);
    });

    testWidgets('opens code-styled link inside table cell', (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async {},
      );
      const md = '| File |\n'
          '| --- |\n'
          '| [`main.dart`](https://github.com/org/repo/blob/main/main.dart) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'main.dart');
      expect(tester.takeException(), isNull);
      expect(opened, ['https://github.com/org/repo/blob/main/main.dart']);
    });

    testWidgets('copies file:// link in table cell without invoking opener',
        (tester) async {
      final opened = <String>[];
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '| File |\n'
          '| --- |\n'
          '| [Spec](file:///Users/dev/spec.md) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Spec');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(copied, ['file:///Users/dev/spec.md']);
      expect(find.text('Copied file link to clipboard'), findsOneWidget);
    });

    testWidgets(
        'copies single-slash file: URI in table cell without invoking opener',
        (tester) async {
      final opened = <String>[];
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '| File |\n'
          '| --- |\n'
          '| [Spec](file:/Users/dev/spec.md) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Spec');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(copied, ['file:/Users/dev/spec.md']);
      expect(find.text('Copied file link to clipboard'), findsOneWidget);
    });

    testWidgets(
        'copies filename:line reference in table cell without invoking opener',
        (tester) async {
      final opened = <String>[];
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '| Location |\n'
          '| --- |\n'
          '| [main.dart:42](main.dart:42) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'main.dart:42');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(copied, ['main.dart:42']);
      expect(find.text('Copied link to clipboard'), findsOneWidget);
    });

    testWidgets(
        'copies filename:line-range reference in table cell without invoking opener',
        (tester) async {
      final opened = <String>[];
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '| Range |\n'
          '| --- |\n'
          '| [main.dart:10-20](main.dart:10-20) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'main.dart:10-20');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(copied, ['main.dart:10-20']);
      expect(find.text('Copied link to clipboard'), findsOneWidget);
    });

    testWidgets('shows error snackbar when clipboard write throws',
        (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async => throw Exception('clipboard unavailable'),
      );
      const md = '| File |\n'
          '| --- |\n'
          '| [Spec](file:/Users/dev/spec.md) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Spec');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(find.text('Failed to copy link'), findsOneWidget);
    });

    testWidgets('blocks unsafe javascript link without launching or copying',
        (tester) async {
      final opened = <String>[];
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '[Click](javascript:alert(1))';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Click');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(copied, isEmpty);
      expect(find.text('Blocked unsafe link'), findsOneWidget);
    });

    testWidgets('blocks http URL with userInfo without launching or copying',
        (tester) async {
      final opened = <String>[];
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '[Auth](http://user:pass@example.com)';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Auth');
      expect(tester.takeException(), isNull);
      expect(opened, isEmpty);
      expect(copied, isEmpty);
      expect(find.text('Blocked unsafe link'), findsOneWidget);
    });

    testWidgets('copies link fallback when native opener returns false',
        (tester) async {
      final copied = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (_) async => false,
        clipboardWriter: (text) async => copied.add(text),
      );
      const md = '| Item | Link |\n'
          '| --- | --- |\n'
          '| Docs | [Open Docs](https://example.com/docs) |';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('assistant', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'Open Docs');
      expect(tester.takeException(), isNull);
      expect(copied, ['https://example.com/docs']);
      expect(find.text('Link copied to clipboard'), findsOneWidget);
    });

    testWidgets('opens link tapped inside user bubble', (tester) async {
      final opened = <String>[];
      final launcher = ExternalUrlLauncher(
        nativeOpener: (url) async {
          opened.add(url);
          return true;
        },
        clipboardWriter: (_) async {},
      );
      const md = 'Review [PR #2](https://github.com/org/repo/pull/2)';

      await tester.pumpWidget(
        _wrapBubble(
          TranscriptTurnBubble(
            message: makeMsg('user', md),
            index: 0,
            session: testSession,
          ),
          launcher: launcher,
        ),
      );
      await tester.pumpAndSettle();

      await _tapRichTextSubstring(tester, 'PR #2');
      expect(tester.takeException(), isNull);
      expect(opened, ['https://github.com/org/repo/pull/2']);
    });
  });
}
