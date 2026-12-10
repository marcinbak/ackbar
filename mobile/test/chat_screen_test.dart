import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_fonts/google_fonts.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';
import 'package:ackbar_mobile/core/network/sse_client.dart';
import 'package:ackbar_mobile/core/providers/fleet_providers.dart';
import 'package:ackbar_mobile/core/theme/app_theme.dart';
import 'package:ackbar_mobile/features/chat/presentation/chat_screen.dart';
import 'package:ackbar_mobile/features/terminal/presentation/terminal_screen.dart';
import 'package:ackbar_mobile/features/transcript/presentation/transcript_screen.dart';

HostRecord dynamicHostRecord() => HostRecord(
      name: 'Legion',
      url: 'http://100.64.0.1:7777',
      authToken: 'secret-host-token',
      online: false,
      createdAt: DateTime.utc(2026, 10, 31),
    );

Session _makeHeadlessSession({
  String id = 'claude-code:local:sess-headless-1',
  String nativeId = 'sess-headless-1',
  SessionState state = SessionState.idle,
}) {
  final now = DateTime.utc(2026, 3, 28, 12, 0, 0);
  return Session(
    id: id,
    agent: 'claude-code',
    host: 'local',
    nativeId: nativeId,
    cwd: '/workspace/ackbar',
    state: state,
    startedAt: now,
    lastEventAt: now,
    managed: true,
    engineType: 'headless',
    name: 'Headless Test Session',
  );
}

class FakeHostsNotifier extends StateNotifier<List<HostRecord>>
    implements HostsNotifier {
  FakeHostsNotifier([List<HostRecord> initial = const []]) : super(initial);
  @override
  void setHosts(List<HostRecord> hosts) => state = hosts;
  @override
  void addHost(HostRecord host) => state = [...state, host];
  @override
  void updateHost(HostRecord updatedHost) => state =
      state.map((h) => h.name == updatedHost.name ? updatedHost : h).toList();
  @override
  void removeHost(String name) =>
      state = state.where((h) => h.name != name).toList();
  @override
  Future<void> refreshHosts() async {}
}

class MockSSEClient extends SSEClient {
  @override
  Stream<Session> subscribeHost(
    HostRecord host, {
    void Function(HostRecord host)? onHostReconnected,
    bool? includeArchived,
    bool? includeDone,
  }) =>
      const Stream.empty();

  @override
  Stream<Session> subscribeMultipleHosts(
    List<HostRecord> hosts, {
    bool includeOffline = false,
    void Function(HostRecord host)? onHostReconnected,
    bool? includeArchived,
    bool? includeDone,
  }) =>
      const Stream.empty();
}

Future<void> _pumpUntilUploadSettles(WidgetTester tester) async {
  for (var i = 0; i < 6; i++) {
    await tester
        .runAsync(() => Future<void>.delayed(const Duration(milliseconds: 20)));
    await tester.pump();
  }
}

class _FakeChatAttachmentPicker extends ChatAttachmentPicker {
  final PickedAttachmentFile? galleryResult;
  final PickedAttachmentFile? cameraResult;
  final PickedAttachmentFile? fileResult;

  const _FakeChatAttachmentPicker({
    this.galleryResult,
    this.cameraResult,
    this.fileResult,
  });

  @override
  Future<PickedAttachmentFile?> pickFromGallery() async => galleryResult;

  @override
  Future<PickedAttachmentFile?> pickFromCamera() async => cameraResult;

  @override
  Future<PickedAttachmentFile?> pickFile() async => fileResult;
}

Widget _wrapChatScreen(
  Session session, {
  required ApiClient api,
  required SSEClient sse,
  ChatAttachmentPicker attachmentPicker = const ChatAttachmentPicker(),
}) {
  return ProviderScope(
    overrides: [
      apiClientProvider.overrideWithValue(api),
      sseClientProvider.overrideWithValue(sse),
      chatAttachmentPickerProvider.overrideWithValue(attachmentPicker),
      hostsListProvider.overrideWith((_) => FakeHostsNotifier([
            HostRecord(
              name: 'local',
              url: 'http://127.0.0.1:7777',
              online: true,
              createdAt: DateTime.utc(2026, 1, 1),
            ),
          ])),
    ],
    child: MaterialApp(
      theme: AppTheme.darkTheme,
      home: ChatScreen(session: session),
    ),
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  GoogleFonts.config.allowRuntimeFetching = false;

  group('ChatScreen Interactive Headless Tests', () {
    testWidgets(
        'keeps Working indicator and Stop button visible after prompt returns 200 OK and handles cancellation',
        (tester) async {
      var promptSentCount = 0;
      var cancelCalled = false;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [
                {
                  'role': 'user',
                  'content': 'Initial prompt',
                  'timestamp': '2026-03-28T12:00:00Z',
                },
                {
                  'role': 'assistant',
                  'content': 'Initial reply',
                  'timestamp': '2026-03-28T12:00:02Z',
                },
              ],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/sessions/prompt') {
          promptSentCount++;
          return http.Response(jsonEncode({'status': 'running'}), 200);
        }
        if (request.url.path == '/v1/sessions/cancel') {
          cancelCalled = true;
          return http.Response(jsonEncode({'status': 'cancelled'}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(find.text('Initial reply'), findsOneWidget);
      expect(find.text('Working...'), findsNothing);
      expect(find.byIcon(Icons.arrow_upward_rounded), findsOneWidget);

      await tester.enterText(find.byType(TextField), 'Analyze the codebase');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(promptSentCount, equals(1));
      expect(find.text('Analyze the codebase'), findsOneWidget);
      expect(find.text('Working...'), findsOneWidget);
      expect(find.byIcon(Icons.stop_circle_rounded), findsOneWidget);

      await tester.tap(find.byIcon(Icons.stop_circle_rounded));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(cancelCalled, isTrue);
      expect(find.text('Working...'), findsNothing);
    });

    testWidgets(
        'polling silently refreshes transcript while working and clears working state on reply',
        (tester) async {
      var includeSecondReply = false;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [
                {
                  'role': 'user',
                  'content': 'First question',
                  'timestamp': '2026-03-28T12:00:00Z',
                },
                if (includeSecondReply)
                  {
                    'role': 'assistant',
                    'content': 'Streamed answer',
                    'timestamp': '2026-03-28T12:00:05Z',
                  },
              ],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/sessions/prompt') {
          return http.Response(jsonEncode({'status': 'running'}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'Second question');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(find.text('Working...'), findsOneWidget);

      includeSecondReply = true;
      await tester.pump(const Duration(seconds: 3));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(find.text('Streamed answer'), findsOneWidget);
      expect(find.text('Working...'), findsNothing);
    });

    testWidgets(
        'take the wheel button calls takeWheel and replaces with TerminalScreen',
        (tester) async {
      var takeWheelCalled = false;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/sessions/take-wheel') {
          takeWheelCalled = true;
          return http.Response(
            jsonEncode({'status': 'ok', 'tmux_name': 'ackbar-sess-headless-1'}),
            200,
          );
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      final takeWheelBtn = find.byKey(const Key('chat_take_wheel_button'));
      expect(takeWheelBtn, findsOneWidget);

      await tester.tap(takeWheelBtn);
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(takeWheelCalled, isTrue);
      expect(find.byType(TerminalScreen), findsOneWidget);
    });

    testWidgets(
        'view transcript button opens read-only TranscriptScreen without open session button',
        (tester) async {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [
                {
                  'role': 'user',
                  'content': 'Inspect transcript',
                  'timestamp': '2026-03-28T12:00:00Z',
                },
              ],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      final viewTranscriptBtn =
          find.byKey(const Key('chat_open_transcript_button'));
      expect(viewTranscriptBtn, findsOneWidget);

      await tester.tap(viewTranscriptBtn);
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(find.byType(TranscriptScreen), findsOneWidget);
      expect(find.byKey(const Key('transcript_open_session_button')),
          findsNothing);
    });

    testWidgets(
        'restores prompt text and shows error SnackBar when prompt dispatch fails with 500',
        (tester) async {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/sessions/prompt') {
          return http.Response('Server Error', 500);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'Failed command prompt');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      expect(find.text('Failed to dispatch prompt to agent'), findsOneWidget);
      final textField = tester.widget<TextField>(find.byType(TextField));
      expect(textField.controller?.text, equals('Failed command prompt'));
    });

    testWidgets(
        'mid-turn /model slash command dispatches config PATCH while isSending is true',
        (tester) async {
      final promptCompleter = Completer<http.Response>();
      String? patchedModel;

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/sessions/prompt') {
          return promptCompleter.future;
        }
        if (request.url.path.endsWith('/config')) {
          final decoded = jsonDecode(request.body) as Map<String, dynamic>;
          patchedModel = decoded['model']?.toString();
          return http.Response(
            jsonEncode({
              'id': 'claude-code:local:sess-headless-1',
              'agent': 'claude-code',
              'host': 'local',
              'native_id': 'sess-headless-1',
              'cwd': '/workspace/ackbar',
              'state': 1,
              'started_at': '2026-03-28T12:00:00Z',
              'last_event_at': '2026-03-28T12:00:00Z',
              'engine_type': 'headless',
              'model': patchedModel ?? '',
              'resolved_model': patchedModel ?? '',
            }),
            200,
            headers: {'content-type': 'application/json'},
          );
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'long running prompt');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump();

      await tester.enterText(
          find.byType(TextField), '/model claude-sonnet-4-6');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 200));

      expect(patchedModel, equals('claude-sonnet-4-6'));
      expect(find.text('Model set to claude-sonnet-4-6'), findsOneWidget);

      promptCompleter
          .complete(http.Response(jsonEncode({'status': 'running'}), 200));
      await tester.pump(const Duration(milliseconds: 200));
    });

    testWidgets(
        'hides attach button for non-headless tmux session and shows 3 picker options for headless',
        (tester) async {
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-1',
              'native_id': 'sess-1',
              'agent': 'claude-code',
              'title': 'Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();

      final tmuxSession = Session(
        id: 'claude-code:local:sess-tmux',
        agent: 'claude-code',
        host: 'local',
        nativeId: 'sess-tmux',
        cwd: '/workspace/ackbar',
        state: SessionState.idle,
        startedAt: DateTime.utc(2026, 3, 28),
        lastEventAt: DateTime.utc(2026, 3, 28),
        managed: true,
        engineType: 'tmux',
      );
      await tester.pumpWidget(_wrapChatScreen(tmuxSession, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.byKey(const ValueKey('chat_attach_button')), findsNothing);

      final headlessSession = _makeHeadlessSession();
      await tester.pumpWidget(_wrapChatScreen(
        headlessSession,
        api: api,
        sse: sse,
        attachmentPicker: const _FakeChatAttachmentPicker(),
      ));
      await tester.pump(const Duration(milliseconds: 400));

      final attachBtn = find.byKey(const ValueKey('chat_attach_button'));
      expect(attachBtn, findsOneWidget);
      await tester.tap(attachBtn);
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pump();

      expect(find.text('Photo Library'), findsOneWidget);
      expect(find.text('Take Photo'), findsOneWidget);
      expect(find.text('Choose File'), findsOneWidget);
    });

    testWidgets(
        'uploads attachment, disables send while uploading, formats prompt with text and without text, and clears chips',
        (tester) async {
      final tmpDir = Directory.systemTemp.createTempSync('ackbar_chat_att_');
      addTearDown(() => tmpDir.deleteSync(recursive: true));
      final imgFile = File('${tmpDir.path}/IMG_42.heic')
        ..writeAsBytesSync(const [1, 2, 3]);
      final docFile = File('${tmpDir.path}/trace.log')
        ..writeAsStringSync('panic: nil');

      var uploadCompleter = Completer<http.Response>();
      String nextRemotePath = '/tmp/ackbar-uploads/IMG_42_2026.heic';
      final sentPrompts = <String>[];

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/uploads') {
          return uploadCompleter.future;
        }
        if (request.url.path == '/v1/sessions/prompt') {
          final decoded = jsonDecode(request.body) as Map<String, dynamic>;
          sentPrompts.add(decoded['prompt']?.toString() ?? '');
          return http.Response(jsonEncode({'status': 'running'}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(
        session,
        api: api,
        sse: sse,
        attachmentPicker: _FakeChatAttachmentPicker(
          galleryResult: (path: imgFile.path, name: 'IMG_42.heic'),
          fileResult: (path: docFile.path, name: 'trace.log'),
        ),
      ));
      await tester.pump(const Duration(milliseconds: 500));

      // 1) Pick photo from library -> chip shows uploading, send button disabled while uploading
      await tester.tap(find.byKey(const ValueKey('chat_attach_button')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.byKey(const ValueKey('attach_option_gallery')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await _pumpUntilUploadSettles(tester);

      expect(find.text('IMG_42.heic'), findsOneWidget);
      final sendWhileUploading = tester.widget<IconButton>(
          find.widgetWithIcon(IconButton, Icons.arrow_upward_rounded));
      expect(sendWhileUploading.onPressed, isNull);

      uploadCompleter.complete(http.Response(
        jsonEncode({
          'status': 'ok',
          'path': nextRemotePath,
          'filename': 'IMG_42_2026.heic',
          'size': 3,
        }),
        200,
      ));
      await _pumpUntilUploadSettles(tester);
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump();

      // Send with empty text -> matches Web exact format
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 500));
      await tester.pump();

      expect(sentPrompts.length, equals(1));
      expect(
        sentPrompts.first,
        equals(
          'Please inspect the attached file(s).\n\n[Attached file: "/tmp/ackbar-uploads/IMG_42_2026.heic"]\nPlease inspect the attached file.',
        ),
      );
      expect(find.text('IMG_42.heic'), findsNothing);

      // 2) Now while session is working, pick a file + type text and send
      uploadCompleter = Completer<http.Response>();
      nextRemotePath = '/tmp/ackbar-uploads/trace_2026.log';
      await tester.tap(find.byKey(const ValueKey('chat_attach_button')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.byKey(const ValueKey('attach_option_file')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await _pumpUntilUploadSettles(tester);

      uploadCompleter.complete(http.Response(
        jsonEncode({
          'status': 'ok',
          'path': nextRemotePath,
          'filename': 'trace_2026.log',
          'size': 10,
        }),
        200,
      ));
      await _pumpUntilUploadSettles(tester);
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'Check the stack trace');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 500));
      await tester.pump();

      expect(sentPrompts.length, equals(2));
      expect(
        sentPrompts[1],
        equals(
          'Check the stack trace\n\n[Attached file: "/tmp/ackbar-uploads/trace_2026.log"]\nPlease inspect the attached file.',
        ),
      );
      expect(find.text('trace.log'), findsNothing);
    });

    testWidgets(
        'shows error chip and SnackBar on upload failure and allows removing attachment chip',
        (tester) async {
      final tmpDir = Directory.systemTemp.createTempSync('ackbar_chat_fail_');
      addTearDown(() => tmpDir.deleteSync(recursive: true));
      final camFile = File('${tmpDir.path}/snap.jpg')
        ..writeAsBytesSync(const [5, 6]);

      var promptSendCount = 0;
      final sentPrompts = <String>[];
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/uploads') {
          return http.Response('Upload rejected', 400);
        }
        if (request.url.path == '/v1/sessions/prompt') {
          promptSendCount++;
          final decoded = jsonDecode(request.body) as Map<String, dynamic>;
          sentPrompts.add(decoded['prompt']?.toString() ?? '');
          return http.Response(jsonEncode({'status': 'running'}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(
        session,
        api: api,
        sse: sse,
        attachmentPicker: _FakeChatAttachmentPicker(
          cameraResult: (path: camFile.path, name: 'snap.jpg'),
        ),
      ));
      await tester.pump(const Duration(milliseconds: 500));

      await tester.tap(find.byKey(const ValueKey('chat_attach_button')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.byKey(const ValueKey('attach_option_camera')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await _pumpUntilUploadSettles(tester);
      await tester.pump();

      expect(find.text('snap.jpg'), findsOneWidget);
      expect(find.byIcon(Icons.error_outline_rounded), findsOneWidget);
      expect(find.textContaining('Failed to upload snap.jpg'), findsOneWidget);

      // Sending while a failed attachment is present must block, keep chip/text, and warn.
      await tester.enterText(find.byType(TextField), 'Retry message');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pump();

      expect(promptSendCount, equals(0));
      expect(find.text('snap.jpg'), findsOneWidget);
      expect(
        find.text('Remove failed attachment(s) before sending'),
        findsOneWidget,
      );
      final field = tester.widget<TextField>(find.byType(TextField));
      expect(field.controller?.text, equals('Retry message'));

      await tester.tap(find.byIcon(Icons.close_rounded).first);
      await tester.pump();
      expect(find.text('snap.jpg'), findsNothing);

      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pump();
      expect(promptSendCount, equals(1));
      expect(sentPrompts.single, equals('Retry message'));
    });

    testWidgets(
        'hidden failed attachment does not block sending after session transitions from headless to tmux',
        (tester) async {
      final tmpDir = Directory.systemTemp.createTempSync('ackbar_chat_tmux_');
      addTearDown(() => tmpDir.deleteSync(recursive: true));
      final camFile = File('${tmpDir.path}/snap.jpg')
        ..writeAsBytesSync(const [5, 6]);

      final sentPrompts = <String>[];
      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': [],
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        if (request.url.path == '/v1/uploads') {
          return http.Response('Upload rejected', 400);
        }
        if (request.url.path == '/v1/sessions/prompt') {
          final decoded = jsonDecode(request.body) as Map<String, dynamic>;
          sentPrompts.add(decoded['prompt']?.toString() ?? '');
          return http.Response(jsonEncode({'status': 'running'}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(
        session,
        api: api,
        sse: sse,
        attachmentPicker: _FakeChatAttachmentPicker(
          cameraResult: (path: camFile.path, name: 'snap.jpg'),
        ),
      ));
      await tester.pump(const Duration(milliseconds: 500));

      await tester.tap(find.byKey(const ValueKey('chat_attach_button')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.byKey(const ValueKey('attach_option_camera')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await _pumpUntilUploadSettles(tester);
      await tester.pump();
      expect(find.text('snap.jpg'), findsOneWidget);

      final container = ProviderScope.containerOf(
        tester.element(find.byType(ChatScreen)),
      );
      container.read(fleetSessionsProvider.notifier).upsertSession(
            session.copyWith(engineType: 'tmux', tmuxName: 'ackbar-tmux'),
          );
      await tester.pump();
      expect(find.text('snap.jpg'), findsNothing);

      await tester.enterText(find.byType(TextField), 'Tmux prompt');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.arrow_upward_rounded));
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pump();

      expect(sentPrompts, equals(['Tmux prompt']));
    });

    testWidgets(
        'scrolling across jump-to-bottom threshold preserves offset and reaches latest message',
        (tester) async {
      final longMessages = List.generate(
        30,
        (i) => {
          'role': i.isEven ? 'user' : 'assistant',
          'content':
              'Message #$i ${List.filled(18, 'scroll content line').join(' ')}',
          'timestamp':
              '2026-03-28T12:00:${(i % 60).toString().padLeft(2, '0')}Z',
        },
      );

      final mockClient = MockClient((request) async {
        if (request.url.path == '/v1/sessions/transcript') {
          return http.Response(
            jsonEncode({
              'session_id': 'claude-code:local:sess-headless-1',
              'native_id': 'sess-headless-1',
              'agent': 'claude-code',
              'title': 'Headless Test Session',
              'cwd': '/workspace/ackbar',
              'messages': longMessages,
              'markdown': '',
            }),
            200,
          );
        }
        if (request.url.path == '/v1/sessions/subagents') {
          return http.Response(jsonEncode({'subagents': []}), 200);
        }
        return http.Response('[]', 200);
      });

      final api = ApiClient(client: mockClient);
      final sse = MockSSEClient();
      final session = _makeHeadlessSession(state: SessionState.idle);

      await tester.pumpWidget(_wrapChatScreen(session, api: api, sse: sse));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pump(const Duration(milliseconds: 400));

      final listFinder = find.byType(ListView);
      expect(listFinder, findsOneWidget);
      final controller = tester.widget<ListView>(listFinder).controller!;
      expect(controller.hasClients, isTrue);
      expect(controller.position.maxScrollExtent, greaterThan(600));

      controller.jumpTo(controller.position.maxScrollExtent - 500);
      await tester.pump();
      expect(find.byIcon(Icons.keyboard_arrow_down_rounded), findsOneWidget);
      expect(controller.offset, greaterThan(0));

      final targetNearBottom = controller.position.maxScrollExtent - 100;
      controller.jumpTo(targetNearBottom);
      await tester.pump();

      expect(find.byIcon(Icons.keyboard_arrow_down_rounded), findsNothing);
      expect(controller.offset, greaterThanOrEqualTo(targetNearBottom - 1));

      controller.jumpTo(controller.position.maxScrollExtent);
      await tester.pump();
      expect(find.textContaining('Message #29'), findsOneWidget);
    });
  });
}
