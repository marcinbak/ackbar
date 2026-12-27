import 'dart:convert';
import 'package:http/http.dart' as http;
import '../models/chat_stream_event.dart';
import '../models/host.dart';
import '../models/session.dart';
import '../models/subagent.dart';
import '../models/transcript.dart';
import '../models/tree_node.dart';
import '../models/work_task.dart';
import '../models/workspace.dart';
import '../models/note.dart';

class ApiHttpException implements Exception {
  final int statusCode;
  final String message;

  const ApiHttpException(this.statusCode, this.message);

  @override
  String toString() => 'ApiHttpException($statusCode): $message';
}

class SessionRespondResult {
  final bool ok;
  final String status;
  final String mode;
  final String state;

  const SessionRespondResult({
    required this.ok,
    this.status = '',
    this.mode = '',
    this.state = '',
  });

  bool get isDismissedIdle =>
      status == 'dismissed' || (mode != 'stdio_control' && state == 'idle');
}

/// HTTP Client communicating with ackbard daemon control plane endpoints.
class ApiClient {
  final http.Client _client;
  final bool hasInjectedClient;

  http.Client get client => _client;

  ApiClient({http.Client? client})
      : hasInjectedClient = client != null,
        _client = client ?? http.Client();

  http.Client get rawClient => _client;

  String _cleanUrl(String base) {
    var u = base.trim();
    if (!u.startsWith('http://') && !u.startsWith('https://')) {
      u = 'http://$u';
    }
    return u.endsWith('/') ? u.substring(0, u.length - 1) : u;
  }

  Uri buildEndpointUri(
    String baseUrl,
    String path, [
    Map<String, String>? queryParameters,
  ]) {
    final clean = _cleanUrl(baseUrl);
    final p = path.startsWith('/') ? path : '/$path';
    final uri = Uri.parse('$clean$p');
    if (queryParameters != null && queryParameters.isNotEmpty) {
      return uri.replace(queryParameters: queryParameters);
    }
    return uri;
  }

  Map<String, String> buildAuthHeaders(
    String? authToken, {
    bool jsonContent = false,
  }) {
    return _headers(
      authToken,
      jsonContent ? const {'Content-Type': 'application/json'} : null,
    );
  }

  Map<String, String> _headers(
      [String? authToken, Map<String, String>? extra]) {
    final h = <String, String>{};
    if (authToken != null && authToken.isNotEmpty) {
      h['Authorization'] = 'Bearer $authToken';
      h['X-Ackbar-Token'] = authToken;
    }
    if (extra != null) {
      h.addAll(extra);
    }
    return h;
  }

  /// GET /v1/sessions: Retrieve all active and recorded sessions from a host.
  /// Returns null if the HTTP request fails, times out, or returns a non-200 status.
  Future<List<Session>?> getSessionsOrNull(
    String hostUrl, {
    String? authToken,
    String? hostName,
    bool? includeArchived,
    bool? includeDone,
  }) async {
    final queryParams = <String, String>{};
    if (includeArchived != null) {
      queryParams['include_archived'] = includeArchived.toString();
    }
    if (includeDone != null) {
      queryParams['include_done'] = includeDone.toString();
    }
    final uri = buildEndpointUri(
      hostUrl,
      '/v1/sessions',
      queryParams.isEmpty ? null : queryParams,
    );
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 10));
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is! List) return <Session>[];
        final normalizedHost = (hostName != null && hostName.trim().isNotEmpty)
            ? hostName.trim()
            : null;
        return decoded.map((item) {
          final map = Map<String, dynamic>.from(item as Map<String, dynamic>);
          if (normalizedHost != null) {
            map['host'] = normalizedHost;
          }
          return Session.fromJson(map);
        }).toList();
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// GET /v1/sessions: Retrieve all active and recorded sessions from a host
  Future<List<Session>> getSessions(
    String hostUrl, {
    String? authToken,
    String? hostName,
    bool? includeArchived,
    bool? includeDone,
  }) async {
    return await getSessionsOrNull(
          hostUrl,
          authToken: authToken,
          hostName: hostName,
          includeArchived: includeArchived,
          includeDone: includeDone,
        ) ??
        [];
  }

  /// POST /v1/sessions/respond: Answer prompts, allow/deny permissions for a session
  Future<bool> respondToSession(
    String hostUrl, {
    required String id,
    required String action,
    required String value,
    String? requestId,
    String? authToken,
  }) =>
      respondToSessionDetailed(
        hostUrl,
        id: id,
        action: action,
        value: value,
        requestId: requestId,
        authToken: authToken,
      ).then((r) => r.ok);

  /// POST /v1/sessions/respond returning daemon response metadata.
  Future<SessionRespondResult> respondToSessionDetailed(
    String hostUrl, {
    required String id,
    required String action,
    required String value,
    String? requestId,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/respond');
    final trimmedRequestId = requestId?.trim();
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode({
              'id': id,
              'action': action,
              'value': value,
              if (trimmedRequestId != null && trimmedRequestId.isNotEmpty)
                'request_id': trimmedRequestId,
            }),
          )
          .timeout(const Duration(seconds: 5));
      if (response.statusCode != 200) {
        return const SessionRespondResult(ok: false);
      }
      var status = '';
      var mode = '';
      var state = '';
      if (response.body.trim().isNotEmpty) {
        try {
          final decoded = jsonDecode(response.body);
          if (decoded is Map) {
            status = decoded['status']?.toString() ?? '';
            mode = decoded['mode']?.toString() ?? '';
            state = decoded['state']?.toString() ?? '';
          }
        } catch (_) {}
      }
      return SessionRespondResult(
        ok: true,
        status: status,
        mode: mode,
        state: state,
      );
    } catch (_) {
      return const SessionRespondResult(ok: false);
    }
  }

  /// POST /v1/sessions/control: Execute control lifecycle actions (restart, kill, delete, archive, rename, move)
  Future<bool> controlSession(
    String hostUrl,
    String sessionID,
    String action, {
    Map<String, String>? params,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final queryParams = {
      'id': sessionID,
      'action': action,
      if (params != null) ...params,
    };
    final uri = Uri.parse('$clean/v1/sessions/control')
        .replace(queryParameters: queryParams);
    final timeout = action == 'delete'
        ? const Duration(seconds: 15)
        : const Duration(seconds: 5);
    try {
      final response = await _client
          .post(uri, headers: _headers(authToken))
          .timeout(timeout);
      return response.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  /// POST /v1/sessions/control?id=...&action=read: Mark session state as read
  Future<bool> markSessionRead(String hostUrl, String sessionID,
      {String? authToken}) async {
    return controlSession(hostUrl, sessionID, 'read', authToken: authToken);
  }

  /// POST /v1/sessions/handover: Trigger automated session handover and context rotation
  Future<bool> handoverSession(
    String hostUrl,
    String sessionID, {
    String strategy = 'in_place',
    String? customInstruction,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/handover');
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode({
              'id': sessionID,
              'strategy': strategy,
              if (customInstruction != null && customInstruction.isNotEmpty)
                'custom_instruction': customInstruction,
            }),
          )
          .timeout(const Duration(seconds: 5));
      return response.statusCode == 200 || response.statusCode == 202;
    } catch (_) {
      return false;
    }
  }

  /// GET /v1/hosts: Retrieve configured remote hosts from the daemon
  Future<List<HostRecord>> getHosts(String hostUrl, {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/hosts');
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 4));
      if (response.statusCode == 200) {
        final List<dynamic> decoded = jsonDecode(response.body);
        return decoded
            .map((item) => HostRecord.fromJson(item as Map<String, dynamic>))
            .toList();
      }
      return [];
    } catch (_) {
      return [];
    }
  }

  /// GET /v1/sessions/{id}/documents: Retrieve list of markdown/proposal documents
  Future<List<String>> getDocuments(String hostUrl, String sessionID,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    var nativeId = sessionID;
    final parts = sessionID.split(':');
    if (parts.length == 3) {
      nativeId = parts[2];
    }
    final uri = Uri.parse('$clean/v1/sessions/$nativeId/documents');
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 4));
      if (response.statusCode == 200) {
        final List<dynamic> decoded = jsonDecode(response.body);
        return decoded.map((e) => e.toString()).toList();
      }
      return [];
    } catch (_) {
      return [];
    }
  }

  /// GET /v1/documents/content: Fetch specific plan or document file content
  Future<String> getPlanContent(
      String hostUrl, String sessionId, String filename,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/documents/content').replace(
      queryParameters: {
        'session_id': sessionId,
        'filename': filename,
      },
    );
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 5));
      if (response.statusCode == 200) {
        return response.body;
      }
      return '';
    } catch (_) {
      return '';
    }
  }

  /// GET /v1/sessions/transcript: Retrieve live/historic agent conversation transcript (markdown/ansi).
  /// Returns null if the request fails, times out, or returns a non-200 status.
  Future<String?> getTranscriptOrNull(String hostUrl, String sessionId,
      {String format = 'markdown', String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/transcript').replace(
      queryParameters: {
        'id': sessionId,
        'format': format,
      },
    );
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 10));
      if (response.statusCode == 200) {
        return response.body;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// GET /v1/sessions/transcript: Retrieve live/historic agent conversation transcript (markdown/ansi)
  Future<String> getTranscript(String hostUrl, String sessionId,
      {String format = 'markdown', String? authToken}) async {
    return await getTranscriptOrNull(
          hostUrl,
          sessionId,
          format: format,
          authToken: authToken,
        ) ??
        '';
  }

  /// GET /v1/sessions/transcript: Retrieve structured transcript data for rich chat stream UI
  Future<TranscriptData?> getStructuredTranscript(
      String hostUrl, String sessionId,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/transcript').replace(
      queryParameters: {
        'id': sessionId,
        'format': 'json',
      },
    );
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 10));
      if (response.statusCode == 200) {
        final Map<String, dynamic> decoded = jsonDecode(response.body);
        return TranscriptData.fromJson(decoded);
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// GET /v1/version: Healthcheck and version check for a host
  Future<Map<String, dynamic>?> checkHostHealth(String hostUrl,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/version');
    final stopwatch = Stopwatch()..start();
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 5));
      stopwatch.stop();
      if (response.statusCode == 200) {
        final Map<String, dynamic> decoded = jsonDecode(response.body);
        decoded['latency_ms'] = stopwatch.elapsedMilliseconds;
        return decoded;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// POST /v1/maintenance/purge: Purge and re-sync dead sessions
  Future<bool> purgeSessions(String hostUrl, {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/maintenance/purge');
    try {
      final response = await _client
          .post(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 6));
      return response.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  /// POST /v1/uploads: Upload an image or file attachment for a session
  Future<Map<String, dynamic>> uploadFile(
    String hostUrl, {
    required String filePath,
    String? fileName,
    String? sessionId,
    String? host,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final queryParams = <String, String>{
      'host': (host != null && host.trim().isNotEmpty) ? host.trim() : 'local',
      if (sessionId != null && sessionId.trim().isNotEmpty)
        'session_id': sessionId.trim(),
    };
    final uri =
        Uri.parse('$clean/v1/uploads').replace(queryParameters: queryParams);
    final request = http.MultipartRequest('POST', uri);
    request.headers.addAll(_headers(authToken));
    request.files.add(
      await http.MultipartFile.fromPath(
        'file',
        filePath,
        filename: (fileName != null && fileName.trim().isNotEmpty)
            ? fileName.trim()
            : null,
      ),
    );
    final streamed =
        await _client.send(request).timeout(const Duration(seconds: 60));
    final response = await http.Response.fromStream(streamed);
    if (response.statusCode != 200) {
      throw ApiHttpException(response.statusCode, response.body);
    }
    final decoded = jsonDecode(response.body);
    if (decoded is Map<String, dynamic>) {
      return decoded;
    }
    if (decoded is Map) {
      return Map<String, dynamic>.from(decoded);
    }
    throw ApiHttpException(response.statusCode, 'Invalid upload response');
  }

  /// POST /v1/sessions/prompt: Dispatch a user prompt to a headless or tmux session
  Future<bool> sendPrompt(
    String hostUrl,
    String sessionId,
    String prompt, {
    String? authToken,
    String? clientTurnId,
  }) async {
    final result = await sendPromptDetailed(
      hostUrl,
      sessionId,
      prompt,
      authToken: authToken,
      clientTurnId: clientTurnId,
    );
    return result.ok;
  }

  /// POST /v1/sessions/prompt: Detailed prompt submission returning status and deduplication metadata
  Future<PromptDispatchResult> sendPromptDetailed(
    String hostUrl,
    String sessionId,
    String prompt, {
    String? authToken,
    String? clientTurnId,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/prompt');
    final payload = <String, dynamic>{
      'session_id': sessionId,
      'prompt': prompt,
      if (clientTurnId != null && clientTurnId.trim().isNotEmpty)
        'client_turn_id': clientTurnId.trim(),
    };
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode(payload),
          )
          .timeout(const Duration(seconds: 10));

      if (response.statusCode == 200) {
        try {
          final Map<String, dynamic> json = jsonDecode(response.body);
          final status = json['status']?.toString() ?? 'ok';
          final id = json['id']?.toString();
          final deduplicated = json['deduplicated'] as bool? ?? false;
          final queueDepth = (json['queue_depth'] as num?)?.toInt();
          return PromptDispatchResult.success(
            status: status,
            id: id,
            deduplicated: deduplicated,
            queueDepth: queueDepth,
          );
        } catch (_) {
          return PromptDispatchResult.success(status: 'ok');
        }
      }
      return PromptDispatchResult.failure(
        'HTTP ${response.statusCode}: ${response.body}',
      );
    } catch (e) {
      return PromptDispatchResult.failure(e.toString());
    }
  }

  /// POST /v1/sessions/cancel: Cancel active turn for a session
  Future<bool> cancelTurn(String hostUrl, String sessionId,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/cancel');
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode({'session_id': sessionId}),
          )
          .timeout(const Duration(seconds: 5));
      return response.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  /// POST /v1/sessions/take-wheel: Seamless handoff from headless session into live tmux session
  Future<Map<String, dynamic>?> takeWheel(String hostUrl, String sessionId,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/take-wheel');
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode({'session_id': sessionId}),
          )
          .timeout(const Duration(seconds: 8));
      if (response.statusCode == 200) {
        return jsonDecode(response.body) as Map<String, dynamic>;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  Future<List<Workspace>?> getWorkspacesOrNull(
    String hostUrl, {
    String? authToken,
    bool includeTree = true,
    bool federated = true,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/workspaces').replace(
      queryParameters: {
        'include_tree': includeTree ? 'true' : 'false',
        'federated': federated ? 'true' : 'false',
      },
    );
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 8));
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is List) {
          return decoded
              .whereType<Map<String, dynamic>>()
              .map(Workspace.fromJson)
              .toList();
        }
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  Future<List<Workspace>> getWorkspaces(
    String hostUrl, {
    String? authToken,
    bool includeTree = true,
    bool federated = true,
  }) async {
    return await getWorkspacesOrNull(
          hostUrl,
          authToken: authToken,
          includeTree: includeTree,
          federated: federated,
        ) ??
        const [];
  }

  /// GET /v1/sessions/subagents: Retrieve active/completed subagents spawned by a session
  Future<List<SubagentInfo>> getSubagents(String hostUrl, String sessionId,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/subagents')
        .replace(queryParameters: {'id': sessionId});
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 5));
      if (response.statusCode == 200) {
        final Map<String, dynamic> decoded = jsonDecode(response.body);
        if (decoded['subagents'] is List) {
          final list = decoded['subagents'] as List;
          return list
              .map(
                  (item) => SubagentInfo.fromJson(item as Map<String, dynamic>))
              .toList();
        }
      }
      return [];
    } catch (_) {
      return [];
    }
  }

  /// GET /v1/nodes: Retrieve registered project tree nodes
  Future<List<TreeNode>?> getNodes(
    String hostUrl, {
    bool federated = true,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/nodes')
        .replace(queryParameters: {'federated': federated ? 'true' : 'false'});
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 8));
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is! List) return <TreeNode>[];
        return decoded
            .map((item) => TreeNode.fromJson(item as Map<String, dynamic>))
            .toList();
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// GET /v1/tasks: Retrieve tasks from work board
  Future<List<WorkTask>?> getTasks(
    String hostUrl, {
    bool federated = true,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/tasks')
        .replace(queryParameters: {'federated': federated ? 'true' : 'false'});
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 8));
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is! List) return <WorkTask>[];
        return decoded
            .map((item) => WorkTask.fromJson(item as Map<String, dynamic>))
            .toList();
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// POST /v1/tasks/merge-pr: Squash and merge a task PR
  Future<bool> mergeTaskPR(
    String hostUrl, {
    required String taskId,
    String method = 'squash',
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/tasks/merge-pr');
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode({
              'task_id': taskId,
              'method': method,
            }),
          )
          .timeout(const Duration(seconds: 15));
      return response.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  /// GET /v1/notes: Retrieve Keep-style notes
  Future<List<Note>?> getNotes(
    String hostUrl, {
    bool includeArchived = true,
    bool federated = true,
    String? workspaceId,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final queryParams = <String, String>{
      'include_archived': includeArchived ? 'true' : 'false',
      'federated': federated ? 'true' : 'false',
    };
    final cleanWs = workspaceId?.trim() ?? '';
    if (cleanWs.isNotEmpty) {
      queryParams['workspace_id'] = cleanWs;
    }
    final uri =
        Uri.parse('$clean/v1/notes').replace(queryParameters: queryParams);
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 8));
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is! List) return <Note>[];
        return decoded
            .whereType<Map<String, dynamic>>()
            .map(Note.fromJson)
            .toList();
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// POST /v1/notes: Create or update a note (idempotent by UUIDv4 id)
  Future<Note?> saveNote(
    String hostUrl,
    Note note, {
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/notes');
    try {
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode(note.toJson()),
          )
          .timeout(const Duration(seconds: 8));
      if (response.statusCode == 200) {
        final decoded = jsonDecode(response.body);
        if (decoded is Map<String, dynamic>) {
          return Note.fromJson(decoded);
        }
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// DELETE /v1/notes?id=<id>: Soft-delete a note
  Future<bool> deleteNote(
    String hostUrl,
    String id, {
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/notes').replace(queryParameters: {
      'id': id,
    });
    try {
      final response = await _client
          .delete(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 8));
      return response.statusCode == 200;
    } catch (_) {
      return false;
    }
  }

  /// POST /v1/sessions/summarize-speech: Produce structural/LLM spoken briefing
  Future<Map<String, dynamic>?> summarizeSpeech(
    String hostUrl, {
    required String sessionId,
    int? messageIndex,
    required String content,
    bool forceRefresh = false,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/summarize-speech');
    try {
      final payload = <String, dynamic>{
        'session_id': sessionId,
        if (messageIndex != null) 'message_index': messageIndex,
        'content': content,
        if (forceRefresh) 'force_refresh': true,
      };
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode(payload),
          )
          .timeout(const Duration(seconds: 10));
      if (response.statusCode == 200) {
        return jsonDecode(response.body) as Map<String, dynamic>;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// POST /v1/sessions/spawn: Spawn a new agent session (tmux or headless) on a host
  Future<Map<String, dynamic>?> spawnSession(
    String hostUrl, {
    String agent = 'claude-code',
    String cwd = '',
    String? host,
    String? nodePath,
    String? workspaceId,
    String? projectId,
    String? subprojectId,
    String? name,
    String? accountId,
    String engineType = 'tmux',
    String? prompt,
    bool isSupervisor = false,
    String? authToken,
  }) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/sessions/spawn');
    try {
      final cleanCwd = cwd.trim();
      final payload = <String, dynamic>{
        'agent': agent,
        if (cleanCwd.isNotEmpty) 'cwd': cleanCwd,
        if (host != null && host.isNotEmpty) 'host': host,
        if (nodePath != null && nodePath.isNotEmpty) 'node_path': nodePath,
        if (workspaceId != null && workspaceId.isNotEmpty)
          'workspace_id': workspaceId,
        if (projectId != null && projectId.isNotEmpty) 'project_id': projectId,
        if (subprojectId != null && subprojectId.isNotEmpty)
          'subproject_id': subprojectId,
        if (name != null && name.isNotEmpty) 'name': name,
        if (accountId != null && accountId.isNotEmpty) 'account_id': accountId,
        'engine_type': engineType,
        if (prompt != null && prompt.isNotEmpty) 'prompt': prompt,
        if (isSupervisor) 'is_supervisor': true,
      };
      final response = await _client
          .post(
            uri,
            headers: _headers(authToken, {'Content-Type': 'application/json'}),
            body: jsonEncode(payload),
          )
          .timeout(const Duration(seconds: 135));
      if (response.statusCode == 200) {
        return jsonDecode(response.body) as Map<String, dynamic>;
      }
      return null;
    } catch (_) {
      return null;
    }
  }

  /// GET /v1/agents/discovery: Retrieve installed agent CLI discovery results
  Future<List<Map<String, dynamic>>> getAgentsDiscovery(String hostUrl,
      {String? authToken}) async {
    final clean = _cleanUrl(hostUrl);
    final uri = Uri.parse('$clean/v1/agents/discovery');
    try {
      final response = await _client
          .get(uri, headers: _headers(authToken))
          .timeout(const Duration(seconds: 4));
      if (response.statusCode == 200) {
        final List<dynamic> decoded = jsonDecode(response.body);
        return decoded.cast<Map<String, dynamic>>();
      }
      return [];
    } catch (_) {
      return [];
    }
  }

  void dispose() {
    _client.close();
  }
}
