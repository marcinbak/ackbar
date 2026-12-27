import 'dart:convert';
import 'dart:io';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/network/api_client.dart';

void main() {
  group('ApiClient Unit Tests', () {
    test('getSessions returns parsed sessions on 200 OK', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions'));
        expect(request.method, equals('GET'));

        final body = jsonEncode([
          {
            'id': 'claude-code:local:1234',
            'agent': 'claude-code',
            'host': 'local',
            'native_id': '1234',
            'state': 1,
            'activity': 'Working on feature',
            'context_pct': 45,
          },
          {
            'id': 'antigravity:devbox:5678',
            'agent': 'antigravity',
            'host': 'devbox',
            'native_id': '5678',
            'state': 2,
            'blocked': {
              'kind': 'question',
              'reason': 'Confirm action',
            },
          },
        ]);

        return http.Response(body, 200,
            headers: {'content-type': 'application/json'});
      });

      final api = ApiClient(client: mockClient);
      final sessions = await api.getSessions('127.0.0.1:7777');

      expect(sessions.length, equals(2));
      expect(sessions[0].id, equals('claude-code:local:1234'));
      expect(sessions[0].agentDisplayName, equals('Claude Code'));
      expect(sessions[0].state, equals(SessionState.working));
      expect(sessions[1].id, equals('antigravity:devbox:5678'));
      expect(sessions[1].isBlocked, isTrue);
    });

    test('getSessions returns empty list on HTTP error or exception', () async {
      final mockClient = MockClient((request) async {
        return http.Response('Internal Server Error', 500);
      });

      final api = ApiClient(client: mockClient);
      final sessions = await api.getSessions('http://localhost:7777');

      expect(sessions, isEmpty);
    });

    test(
        'respondToSession sends POST request with correct payload and optional request_id',
        () async {
      final recorded = <Map<String, dynamic>>[];
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/respond'));
        expect(request.method, equals('POST'));
        expect(request.headers['Content-Type'], contains('application/json'));

        recorded.add(jsonDecode(request.body) as Map<String, dynamic>);
        return http.Response(jsonEncode({'status': 'ok'}), 200);
      });

      final api = ApiClient(client: mockClient);
      final success = await api.respondToSession(
        'http://127.0.0.1:7777',
        id: 'claude-code:local:1234',
        action: 'allow',
        value: 'flutter pub add',
      );
      expect(success, isTrue);
      expect(recorded.first['id'], equals('claude-code:local:1234'));
      expect(recorded.first['action'], equals('allow'));
      expect(recorded.first['value'], equals('flutter pub add'));
      expect(recorded.first.containsKey('request_id'), isFalse);

      final successWithReq = await api.respondToSession(
        'http://127.0.0.1:7777',
        id: 'claude-code:local:1234',
        action: 'answer',
        value: 'Postgres',
        requestId: ' req-42 ',
      );
      expect(successWithReq, isTrue);
      expect(recorded.last['request_id'], equals('req-42'));
    });

    test('respondToSession returns false on non-200 response', () async {
      final mockClient = MockClient((request) async {
        return http.Response('Bad Request', 400);
      });

      final api = ApiClient(client: mockClient);
      final success = await api.respondToSession(
        'http://127.0.0.1:7777',
        id: 'session-1',
        action: 'deny',
        value: 'blocked',
      );

      expect(success, isFalse);
    });

    test('controlSession dispatches POST with query parameters', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/control'));
        expect(request.method, equals('POST'));
        expect(request.url.queryParameters['id'], equals('sess-42'));
        expect(request.url.queryParameters['action'], equals('rename'));
        expect(request.url.queryParameters['new_name'], equals('New Title'));

        return http.Response(jsonEncode({'success': true}), 200);
      });

      final api = ApiClient(client: mockClient);
      final ok = await api.controlSession(
        'http://127.0.0.1:7777/',
        'sess-42',
        'rename',
        params: {'new_name': 'New Title'},
      );

      expect(ok, isTrue);
    });

    test(
        'controlSession handles lifecycle actions like restart, kill, and delete',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.queryParameters['action'], equals('restart'));
        return http.Response('', 200);
      });

      final api = ApiClient(client: mockClient);
      final ok = await api.controlSession(
          'http://127.0.0.1:7777', 'sess-1', 'restart');
      expect(ok, isTrue);
    });

    test(
        'handoverSession sends POST to /v1/sessions/handover with expected JSON body',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/handover'));
        expect(request.method, equals('POST'));
        expect(request.headers['Content-Type'], contains('application/json'));

        final body = jsonDecode(request.body) as Map<String, dynamic>;
        expect(body['id'], equals('claude-code:local:session-100'));
        expect(body['strategy'], equals('in_place'));
        expect(body['custom_instruction'], equals('Focus on unit tests'));

        return http.Response(
            jsonEncode({
              'status': 'handover_initiated',
              'id': 'claude-code:local:session-100'
            }),
            202);
      });

      final api = ApiClient(client: mockClient);
      final ok = await api.handoverSession(
        'http://127.0.0.1:7777',
        'claude-code:local:session-100',
        strategy: 'in_place',
        customInstruction: 'Focus on unit tests',
      );
      expect(ok, isTrue);
    });

    test('getHosts returns list of HostRecord objects', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/hosts'));
        final body = jsonEncode([
          {
            'name': 'local',
            'url': 'http://127.0.0.1:7777',
            'online': true,
            'latency_ms': 1,
            'tailscale_ip': '100.82.14.101',
          },
          {
            'name': 'devbox',
            'url': 'http://127.0.0.1:7778',
            'online': true,
            'latency_ms': 25,
            'tailscale_ip': '100.95.42.204',
          },
        ]);
        return http.Response(body, 200);
      });

      final api = ApiClient(client: mockClient);
      final hosts = await api.getHosts('http://127.0.0.1:7777');

      expect(hosts.length, equals(2));
      expect(hosts[0].name, equals('local'));
      expect(hosts[0].isLocal, isTrue);
      expect(hosts[1].name, equals('devbox'));
      expect(hosts[1].tailscaleIp, equals('100.95.42.204'));
    });

    test('getNodes returns decoded project tree nodes', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/nodes'));
        expect(request.url.queryParameters['federated'], equals('true'));
        final body = jsonEncode([
          {
            'path': 'Personal/Ackbar',
            'project_dir': '/home/dev4u/Personal/ackbar',
            'git_url': 'https://github.com/marcinbak/ackbar.git',
            'created_at': '2026-11-01T10:00:00Z',
            'updated_at': '2026-11-01T10:00:00Z',
          },
          {
            'path': 'Work/ProjectY',
            'project_dir': '/home/dev4u/Work/ProjectY',
            'created_at': '2026-11-01T10:00:00Z',
            'updated_at': '2026-11-01T10:00:00Z',
          },
        ]);
        return http.Response(body, 200);
      });

      final api = ApiClient(client: mockClient);
      final nodes = await api.getNodes('http://127.0.0.1:7777');

      expect(nodes, isNotNull);
      expect(nodes!.length, equals(2));
      expect(nodes[0].path, equals('Personal/Ackbar'));
      expect(nodes[0].projectDir, equals('/home/dev4u/Personal/ackbar'));
      expect(
          nodes[0].gitUrl, equals('https://github.com/marcinbak/ackbar.git'));
    });

    test('getTasks returns work board tasks', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/tasks'));
        expect(request.url.queryParameters['federated'], equals('true'));
        final body = jsonEncode([
          {
            'id': 'task-1',
            'title': 'Feature Alignment',
            'group_name': 'Personal',
            'status': 'IN_PROGRESS',
            'substatus': 'working',
            'created_at': '2026-11-01T10:00:00Z',
            'updated_at': '2026-11-01T10:00:00Z',
          }
        ]);
        return http.Response(body, 200);
      });

      final api = ApiClient(client: mockClient);
      final tasks = await api.getTasks('http://127.0.0.1:7777');

      expect(tasks, isNotNull);
      expect(tasks!.length, equals(1));
      expect(tasks[0].id, equals('task-1'));
      expect(tasks[0].title, equals('Feature Alignment'));
    });

    test(
        'getWorkspacesOrNull sends include_tree=true&federated=true by default and supports federated=false',
        () async {
      final recordedParams = <Map<String, String>>[];
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/workspaces'));
        recordedParams.add(request.url.queryParameters);
        return http.Response(
          jsonEncode([
            {
              'id': 'ws_1',
              'name': 'Personal',
              'projects': [
                {'id': 'prj_1', 'workspace_id': 'ws_1', 'name': 'ackbar'}
              ],
            }
          ]),
          200,
        );
      });

      final api = ApiClient(client: mockClient);
      final workspaces = await api.getWorkspacesOrNull('http://127.0.0.1:7777');
      expect(workspaces, isNotNull);
      expect(workspaces!.length, equals(1));
      expect(workspaces.first.id, equals('ws_1'));
      expect(recordedParams.last['include_tree'], equals('true'));
      expect(recordedParams.last['federated'], equals('true'));

      await api.getWorkspacesOrNull(
        'http://127.0.0.1:7777',
        includeTree: false,
        federated: false,
      );
      expect(recordedParams.last['include_tree'], equals('false'));
      expect(recordedParams.last['federated'], equals('false'));
    });

    test('mergeTaskPR posts to /v1/tasks/merge-pr', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/tasks/merge-pr'));
        final decoded = jsonDecode(request.body);
        expect(decoded['task_id'], equals('task-1'));
        expect(decoded['method'], equals('squash'));
        return http.Response('{"status":"merged"}', 200);
      });

      final api = ApiClient(client: mockClient);
      final ok =
          await api.mergeTaskPR('http://127.0.0.1:7777', taskId: 'task-1');
      expect(ok, isTrue);
    });

    test('summarizeSpeech posts to /v1/sessions/summarize-speech', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/summarize-speech'));
        final decoded = jsonDecode(request.body);
        expect(decoded['session_id'], equals('sess-1'));
        expect(decoded['message_index'], equals(2));
        expect(decoded['content'], equals('# Title\nSome content'));
        return http.Response(
            jsonEncode({
              'spoken_text': 'Title. Some content.',
              'suggested_chips': ['View Code', 'Done'],
              'tier': 'structural',
              'cached': false,
            }),
            200);
      });

      final api = ApiClient(client: mockClient);
      final res = await api.summarizeSpeech(
        'http://127.0.0.1:7777',
        sessionId: 'sess-1',
        messageIndex: 2,
        content: '# Title\nSome content',
      );
      expect(res, isNotNull);
      expect(res!['spoken_text'], equals('Title. Some content.'));
      expect(res['suggested_chips'], equals(['View Code', 'Done']));
    });

    test(
        'getDocuments extracts nativeId from compound ID and returns document paths',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/8492/documents'));
        final body = jsonEncode(['PLAN.md', 'WALKTHROUGH.md']);
        return http.Response(body, 200);
      });

      final api = ApiClient(client: mockClient);
      final docs = await api.getDocuments(
          'http://127.0.0.1:7777', 'claude-code:local:8492');

      expect(docs.length, equals(2));
      expect(docs, contains('PLAN.md'));
      expect(docs, contains('WALKTHROUGH.md'));
    });

    test(
        'getPlanContent queries /v1/documents/content with query params and returns string body',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/documents/content'));
        expect(request.url.queryParameters['session_id'], equals('8492'));
        expect(request.url.queryParameters['filename'], equals('PLAN.md'));

        return http.Response(
            '# Implementation Plan\n\n- Step 1\n- Step 2', 200);
      });

      final api = ApiClient(client: mockClient);
      final content =
          await api.getPlanContent('http://127.0.0.1:7777', '8492', 'PLAN.md');

      expect(content, contains('# Implementation Plan'));
    });

    test('getTranscript queries /v1/sessions/transcript with id and format',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/transcript'));
        expect(request.url.queryParameters['id'],
            equals('claude-code:local:8492'));
        expect(request.url.queryParameters['format'], equals('markdown'));
        return http.Response('# Transcript\nUser: Hello\nAgent: Hi', 200);
      });

      final api = ApiClient(client: mockClient);
      final transcript = await api.getTranscript(
          'http://127.0.0.1:7777', 'claude-code:local:8492');

      expect(transcript, contains('# Transcript'));
      expect(transcript, contains('Agent: Hi'));
    });

    test('checkHostHealth measures latency and returns decoded version map',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/version'));
        return http.Response(
            jsonEncode({'version': 'v0.2.1', 'uptime': '4d 12h'}), 200);
      });

      final api = ApiClient(client: mockClient);
      final health = await api.checkHostHealth('http://127.0.0.1:7777');

      expect(health, isNotNull);
      expect(health!['version'], equals('v0.2.1'));
      expect(health.containsKey('latency_ms'), isTrue);
    });

    test('purgeSessions dispatches POST to /v1/maintenance/purge', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/maintenance/purge'));
        expect(request.method, equals('POST'));
        return http.Response(jsonEncode({'purged': 3}), 200);
      });

      final api = ApiClient(client: mockClient);
      final ok = await api.purgeSessions('http://127.0.0.1:7777');

      expect(ok, isTrue);
    });

    test('getSubagents returns parsed SubagentInfo list on 200 OK', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/subagents'));
        expect(request.url.queryParameters['id'], equals('sess-100'));
        return http.Response(
          jsonEncode({
            'session_id': 'sess-100',
            'running_count': 2,
            'subagents': [
              {
                'id': 'sub-1',
                'name': 'Researcher',
                'role': 'research',
                'prompt': 'Examine files',
                'state': 'running',
                'started_at': '2026-09-18T10:00:00Z',
              },
              {
                'id': 'sub-2',
                'name': 'Self',
                'role': 'self',
                'prompt': 'Run tests',
                'state': 'running',
                'started_at': '2026-09-18T10:01:00Z',
              },
            ],
          }),
          200,
          headers: {'content-type': 'application/json'},
        );
      });

      final api = ApiClient(client: mockClient);
      final subagents =
          await api.getSubagents('http://127.0.0.1:7777', 'sess-100');

      expect(subagents.length, equals(2));
      expect(subagents[0].id, equals('sub-1'));
      expect(subagents[0].name, equals('Researcher'));
      expect(subagents[0].isRunning, isTrue);
      expect(subagents[1].id, equals('sub-2'));
      expect(subagents[1].prompt, equals('Run tests'));
    });

    test('getSubagents returns empty list on HTTP error', () async {
      final mockClient = MockClient((request) async {
        return http.Response('Not Found', 404);
      });

      final api = ApiClient(client: mockClient);
      final subagents =
          await api.getSubagents('http://127.0.0.1:7777', 'sess-unknown');

      expect(subagents, isEmpty);
    });

    test(
        'spawnSession dispatches POST to /v1/sessions/spawn with correct payload',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/spawn'));
        expect(request.method, equals('POST'));
        expect(request.headers['Content-Type'], contains('application/json'));

        final body = jsonDecode(request.body) as Map<String, dynamic>;
        expect(body['agent'], equals('claude-code'));
        expect(body['cwd'], equals('/home/user/project'));
        expect(body['host'], equals('gpu-box'));
        expect(body['engine_type'], equals('tmux'));
        expect(body['name'], equals('My Feature'));
        expect(body['prompt'], equals('Run go test'));

        return http.Response(
          jsonEncode({
            'status': 'spawned',
            'session_id': 'sess-uuid-99',
            'id': 'claude-code:gpu-box:sess-uuid-99',
            'host': 'gpu-box',
            'engine_type': 'tmux',
          }),
          200,
        );
      });

      final api = ApiClient(client: mockClient);
      final res = await api.spawnSession(
        'http://127.0.0.1:7777',
        agent: 'claude-code',
        cwd: '/home/user/project',
        host: 'gpu-box',
        name: 'My Feature',
        prompt: 'Run go test',
      );

      expect(res, isNotNull);
      expect(res!['status'], equals('spawned'));
      expect(res['session_id'], equals('sess-uuid-99'));
      expect(res['id'], equals('claude-code:gpu-box:sess-uuid-99'));
    });

    test(
        'spawnSession omits cwd when empty and forwards workspace/project/subproject IDs',
        () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/sessions/spawn'));
        final body = jsonDecode(request.body) as Map<String, dynamic>;
        expect(body.containsKey('cwd'), isFalse);
        expect(body['workspace_id'], equals('ws_mode'));
        expect(body['project_id'], equals('prj_ngl'));
        expect(body['subproject_id'], equals('sub_ios'));
        expect(body['node_path'], equals('Modemobile/ngl-app/ios'));
        return http.Response(
          jsonEncode({
            'status': 'spawned',
            'session_id': 'sess-managed-1',
            'id': 'claude-code:local:sess-managed-1',
            'cwd': '/Users/dev/Ackbar/workspaces/Modemobile/ngl-app/ios',
          }),
          200,
        );
      });

      final api = ApiClient(client: mockClient);
      final res = await api.spawnSession(
        'http://127.0.0.1:7777',
        agent: 'claude-code',
        cwd: '',
        nodePath: 'Modemobile/ngl-app/ios',
        workspaceId: 'ws_mode',
        projectId: 'prj_ngl',
        subprojectId: 'sub_ios',
      );

      expect(res, isNotNull);
      expect(res!['cwd'],
          equals('/Users/dev/Ackbar/workspaces/Modemobile/ngl-app/ios'));
    });

    test('spawnSession returns null on 500 error or failure', () async {
      final mockClient = MockClient((request) async {
        return http.Response('Internal Server Error', 500);
      });

      final api = ApiClient(client: mockClient);
      final res = await api.spawnSession(
        'http://127.0.0.1:7777',
        agent: 'antigravity',
        cwd: '/bad/path',
      );

      expect(res, isNull);
    });

    test('getAgentsDiscovery returns parsed agent discovery list', () async {
      final mockClient = MockClient((request) async {
        expect(request.url.path, equals('/v1/agents/discovery'));
        expect(request.method, equals('GET'));
        return http.Response(
          jsonEncode([
            {
              'agent': 'claude-code',
              'display_name': 'Claude Code',
              'installed': true
            },
            {
              'agent': 'antigravity',
              'display_name': 'Google Antigravity',
              'installed': true
            },
          ]),
          200,
        );
      });

      final api = ApiClient(client: mockClient);
      final agents = await api.getAgentsDiscovery('http://127.0.0.1:7777');

      expect(agents.length, equals(2));
      expect(agents[0]['agent'], equals('claude-code'));
      expect(agents[1]['agent'], equals('antigravity'));
    });

    test('uploadFile sends multipart POST to /v1/uploads and parses response',
        () async {
      final tmpDir = Directory.systemTemp.createTempSync('ackbar_upload_test_');
      addTearDown(() => tmpDir.deleteSync(recursive: true));
      final sampleFile = File('${tmpDir.path}/photo.heic')
        ..writeAsBytesSync(const [1, 2, 3, 4]);

      Uri? capturedUri;
      String? capturedMethod;
      String? capturedAuth;
      String? capturedToken;
      String? capturedContentType;
      List<int>? capturedBodyBytes;

      final mockClient = MockClient.streaming((request, bodyStream) async {
        capturedUri = request.url;
        capturedMethod = request.method;
        capturedAuth = request.headers['Authorization'];
        capturedToken = request.headers['X-Ackbar-Token'];
        capturedContentType =
            request.headers['Content-Type'] ?? request.headers['content-type'];
        capturedBodyBytes =
            await bodyStream.fold<List<int>>(<int>[], (a, b) => [...a, ...b]);
        final body = jsonEncode({
          'status': 'ok',
          'path': '/tmp/ackbar-uploads/photo_2026.heic',
          'filename': 'photo_2026.heic',
          'size': 4,
          'host': 'local',
        });
        return http.StreamedResponse(Stream.value(utf8.encode(body)), 200);
      });

      final api = ApiClient(client: mockClient);
      final res = await api.uploadFile(
        'http://127.0.0.1:7777/',
        filePath: sampleFile.path,
        fileName: 'IMG_001.heic',
        sessionId: 'claude-code:local:s1',
        authToken: 'secret-token',
      );

      expect(capturedMethod, equals('POST'));
      expect(capturedUri?.path, equals('/v1/uploads'));
      expect(capturedUri?.queryParameters['host'], equals('local'));
      expect(capturedUri?.queryParameters['session_id'],
          equals('claude-code:local:s1'));
      expect(capturedAuth, equals('Bearer secret-token'));
      expect(capturedToken, equals('secret-token'));
      expect(capturedContentType, contains('multipart/form-data'));
      final rawBody = utf8.decode(capturedBodyBytes!, allowMalformed: true);
      expect(rawBody, contains('name="file"'));
      expect(rawBody, contains('filename="IMG_001.heic"'));
      expect(res['path'], equals('/tmp/ackbar-uploads/photo_2026.heic'));
      expect(res['filename'], equals('photo_2026.heic'));
      expect(res['size'], equals(4));
    });

    test('uploadFile passes explicit host and throws ApiHttpException on error',
        () async {
      final tmpDir = Directory.systemTemp.createTempSync('ackbar_upload_err_');
      addTearDown(() => tmpDir.deleteSync(recursive: true));
      final sampleFile = File('${tmpDir.path}/bad.bin')
        ..writeAsBytesSync(const [9, 8]);

      Uri? capturedUri;
      final mockClient = MockClient.streaming((request, _) async {
        capturedUri = request.url;
        return http.StreamedResponse(
          Stream.value(utf8.encode("Invalid file extension '.bin'")),
          400,
        );
      });

      final api = ApiClient(client: mockClient);
      await expectLater(
        () => api.uploadFile(
          'http://127.0.0.1:7777',
          filePath: sampleFile.path,
          host: 'Legion',
        ),
        throwsA(
          isA<ApiHttpException>()
              .having((e) => e.statusCode, 'statusCode', 400)
              .having((e) => e.message, 'message',
                  contains("Invalid file extension '.bin'")),
        ),
      );
      expect(capturedUri?.queryParameters['host'], equals('Legion'));
      expect(capturedUri?.queryParameters.containsKey('session_id'), isFalse);
    });

    test('dispose cleans up resources safely', () {
      final mockClient = MockClient((request) async => http.Response('', 200));
      final api = ApiClient(client: mockClient);
      expect(() => api.dispose(), returnsNormally);
    });
  });
}
