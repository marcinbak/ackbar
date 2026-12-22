import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';

import '../../../core/models/chat_stream_event.dart';
import '../../../core/models/checklist_item.dart';
import '../../../core/models/host.dart';
import '../../../core/models/session.dart';
import '../../../core/models/subagent.dart';
import '../../../core/models/transcript.dart';
import '../../../core/network/api_client.dart';
import '../../../core/network/chat_stream_client.dart';

class HeadlessChatStreamController extends ChangeNotifier {
  final ApiClient _apiClient;
  final ChatStreamClient _chatStreamClient;
  final Random _random;

  Session _session;
  Session? _lastExternalSession;
  HostRecord _host;
  int _sessionEpoch = 0, _assistantCountAtSend = 0, _messageCountAtSend = 0;

  TranscriptData? _transcriptData;
  bool _isLoading = false,
      _isRefreshing = false,
      _isSending = false,
      _awaitingTurnCompletion = false,
      _streamResolvedBlock = false;
  String? _resolvedBlockKey;
  String? _errorMessage;
  TranscriptMessage? _pendingUserMessage;
  List<PromptQueueItemModel> _queueItems = const [];
  bool _queuePaused = false;
  List<SubagentInfo> _runningSubagents = const [];

  StreamSubscription<ChatStreamEvent>? _streamSub;
  Timer? _pollingTimer;
  bool _hasStreamConnected = false;
  bool _disposed = false;
  String _currentTurnId = '';

  HeadlessChatStreamController({
    required Session session,
    required HostRecord host,
    required ApiClient apiClient,
    ChatStreamClient? chatStreamClient,
    Random? random,
  })  : _session = session,
        _lastExternalSession = session,
        _host = host,
        _apiClient = apiClient,
        _chatStreamClient = chatStreamClient ??
            (apiClient.hasInjectedClient
                ? ChatStreamClient(client: apiClient.client)
                : ChatStreamClient()),
        _random = random ?? Random();

  Session get session => _session;
  HostRecord get host => _host;
  int get sessionEpoch => _sessionEpoch;
  TranscriptData? get transcriptData => _transcriptData;
  bool get isLoading => _isLoading;
  bool get isSending => _isSending;
  bool get awaitingTurnCompletion => _awaitingTurnCompletion;
  bool get streamResolvedBlock => _streamResolvedBlock;
  String? get errorMessage => _errorMessage;
  TranscriptMessage? get pendingUserMessage => _pendingUserMessage;
  List<PromptQueueItemModel> get queueItems => _queueItems;
  bool get queuePaused => _queuePaused;
  List<SubagentInfo> get runningSubagents => _runningSubagents;

  void init() {
    _loadInitialTranscript();
    _startPolling();
  }

  String _blockIdentityKey(Blocked b) {
    final reqId = b.requestId?.trim() ?? '';
    if (reqId.isNotEmpty) {
      return 'req:$reqId:${b.kind.name}';
    }
    return '${b.kind.name}|${b.since.toUtc().toIso8601String()}|${b.question ?? ''}|${b.command ?? ''}|${b.reason}|${b.options.join(',')}';
  }

  Blocked? _activeBlockedSnapshot() =>
      _session.blocked ??
      _transcriptData?.inFlightTurn?.blocked ??
      (_lastExternalSession?.state == SessionState.blocked
          ? _lastExternalSession?.blocked
          : null);

  void _clearStreamResolvedState() {
    _streamResolvedBlock = false;
    _resolvedBlockKey = null;
  }

  TranscriptData _stripResolvedInFlightBlock(TranscriptData data) {
    final inFlight = data.inFlightTurn;
    if (!_streamResolvedBlock ||
        _resolvedBlockKey == null ||
        inFlight?.blocked == null) {
      return data;
    }
    final incomingKey = _blockIdentityKey(inFlight!.blocked!);
    if (_resolvedBlockKey == incomingKey) {
      return data.copyWith(
        inFlightTurn: inFlight.copyWith(
          active: _session.state == SessionState.working,
          clearBlocked: true,
        ),
      );
    }
    return data;
  }

  bool _sessionsMatchForSync(Session? a, Session b) {
    if (a == null) return false;
    return a.id == b.id &&
        a.state == b.state &&
        a.blocked?.kind == b.blocked?.kind &&
        a.blocked?.requestId == b.blocked?.requestId &&
        a.blocked?.command == b.blocked?.command &&
        a.blocked?.question == b.blocked?.question &&
        a.blocked?.reason == b.blocked?.reason &&
        a.blocked?.since == b.blocked?.since &&
        a.blocked?.resetAt == b.blocked?.resetAt &&
        listEquals(a.blocked?.options, b.blocked?.options) &&
        a.model == b.model &&
        a.resolvedModel == b.resolvedModel &&
        a.effort == b.effort &&
        a.resolvedEffort == b.resolvedEffort &&
        a.permissionMode == b.permissionMode;
  }

  void updateSession(Session updated, {bool notify = true}) {
    if (_sessionsMatchForSync(_lastExternalSession, updated)) {
      return;
    }
    _lastExternalSession = updated;
    if (updated.state == SessionState.working ||
        updated.state == SessionState.idle ||
        updated.state == SessionState.ended ||
        updated.state == SessionState.failed) {
      _clearStreamResolvedState();
      if (_transcriptData?.inFlightTurn?.blocked != null) {
        _transcriptData = _transcriptData!.copyWith(
          inFlightTurn: _transcriptData!.inFlightTurn!.copyWith(
            active: updated.state == SessionState.working,
            clearBlocked: true,
          ),
        );
      }
      _session = updated;
    } else if (updated.state == SessionState.blocked &&
        updated.blocked != null) {
      final incomingKey = _blockIdentityKey(updated.blocked!);
      final sameAsResolved = _streamResolvedBlock &&
          _resolvedBlockKey != null &&
          _resolvedBlockKey == incomingKey;
      if (sameAsResolved) {
        _session = updated.copyWith(state: _session.state, clearBlocked: true);
      } else {
        _clearStreamResolvedState();
        _session = updated;
      }
    } else {
      _session = updated;
    }
    if (notify) notifyListeners();
  }

  void markBlockResolved([Blocked? resolvedBlock, bool markWorking = true]) {
    final resolved = resolvedBlock ?? _activeBlockedSnapshot();
    final nextKey =
        resolved != null ? _blockIdentityKey(resolved) : _resolvedBlockKey;
    _resolvedBlockKey = nextKey;
    _streamResolvedBlock = nextKey != null;
    _awaitingTurnCompletion = markWorking;
    _session = _session.copyWith(
      state: markWorking ? SessionState.working : SessionState.idle,
      clearBlocked: true,
    );
    if (_transcriptData?.inFlightTurn != null) {
      _transcriptData = _transcriptData!.copyWith(
        inFlightTurn: _transcriptData!.inFlightTurn!.copyWith(
          active: markWorking,
          clearBlocked: true,
        ),
      );
    }
    notifyListeners();
  }

  void _reconcileSessionFromTranscript(TranscriptData fetched) {
    final inFlight = fetched.inFlightTurn;
    if (inFlight == null) {
      if (_lastExternalSession?.state != SessionState.blocked) {
        _clearStreamResolvedState();
      }
      if (_session.state == SessionState.blocked || _session.blocked != null) {
        _session = _session.copyWith(
          state: SessionState.idle,
          clearBlocked: true,
        );
      }
      return;
    }
    if (inFlight.turnId.isNotEmpty && _currentTurnId.isEmpty) {
      _currentTurnId = inFlight.turnId;
    }
    if (inFlight.blocked != null) {
      final incomingKey = _blockIdentityKey(inFlight.blocked!);
      final sameAsResolved = _streamResolvedBlock &&
          _resolvedBlockKey != null &&
          _resolvedBlockKey == incomingKey;
      if (!sameAsResolved) {
        _clearStreamResolvedState();
        _awaitingTurnCompletion = false;
        _pendingUserMessage = null;
        _session = _session.copyWith(
          state: SessionState.blocked,
          blocked: inFlight.blocked,
        );
      }
    } else {
      if (_lastExternalSession?.state != SessionState.blocked) {
        _clearStreamResolvedState();
      }
      if (!inFlight.active) {
        _awaitingTurnCompletion = false;
      }
      if (_session.state == SessionState.blocked || _session.blocked != null) {
        _session = _session.copyWith(
          state: inFlight.active ? SessionState.working : SessionState.idle,
          clearBlocked: true,
        );
      }
    }
  }

  void rotateToSession(Session nextSession, HostRecord host) {
    _sessionEpoch++;
    _streamSub?.cancel();
    _streamSub = null;
    _hasStreamConnected = false;
    _currentTurnId = '';
    _pendingUserMessage = null;
    _awaitingTurnCompletion = false;
    _clearStreamResolvedState();
    _transcriptData = null;
    _queueItems = const [];
    _runningSubagents = const [];
    _session = nextSession;
    _lastExternalSession = nextSession;
    _host = host;

    notifyListeners();
    _loadInitialTranscript();
  }

  void _startPolling() {
    _pollingTimer?.cancel();
    _pollingTimer = Timer.periodic(const Duration(seconds: 3), (_) {
      loadSubagents();
      if (!_session.isHeadless || !_hasStreamConnected) {
        refreshTranscriptSilently();
      }
    });
  }

  void _connectStream() {
    _streamSub?.cancel();
    _streamSub = null;
    final epoch = _sessionEpoch;
    final initialTurnId = _transcriptData?.inFlightTurn?.turnId ?? '';
    final initialAfterSeq = _transcriptData?.inFlightTurn?.lastSeq ?? 0;

    _streamSub = _chatStreamClient
        .connect(
      _host,
      _session.id,
      initialTurnId: initialTurnId,
      initialAfterSeq: initialAfterSeq,
    )
        .listen((evt) {
      if (epoch != _sessionEpoch) return;
      _onStreamEvent(evt);
    }, onError: (_) {});
  }

  void _onStreamEvent(ChatStreamEvent evt) {
    _hasStreamConnected = true;
    switch (evt.type) {
      case ChatStreamEventType.status:
      case ChatStreamEventType.sessionInit:
        break;
      case ChatStreamEventType.queueUpdate:
        _queueItems = evt.queueItems;
        _queuePaused = evt.queuePaused;
        notifyListeners();
        break;
      case ChatStreamEventType.subagentsUpdate:
        _runningSubagents = evt.subagents
            .map(
              (s) => SubagentInfo(
                id: s['id']?.toString() ?? '',
                name: s['name']?.toString() ?? '',
                role: s['role']?.toString(),
                prompt: s['prompt']?.toString() ?? '',
                state: s['state']?.toString() ?? 'running',
                startedAt:
                    DateTime.tryParse(s['started_at']?.toString() ?? '') ??
                        DateTime.now(),
              ),
            )
            .where((s) => s.isRunning)
            .toList();
        notifyListeners();
        break;
      case ChatStreamEventType.turnStart:
        _currentTurnId = evt.turnId;
        _awaitingTurnCompletion = true;
        if (_lastExternalSession?.state != SessionState.blocked) {
          _clearStreamResolvedState();
        }
        if (_session.state == SessionState.blocked ||
            _session.blocked != null) {
          _session = _session.copyWith(
            state: SessionState.working,
            clearBlocked: true,
          );
        }
        if (_transcriptData?.inFlightTurn?.blocked != null) {
          _transcriptData = _transcriptData!.copyWith(
            inFlightTurn: _transcriptData!.inFlightTurn!.copyWith(
              active: true,
              clearBlocked: true,
            ),
          );
        }
        final msgs = List<TranscriptMessage>.from(
          _transcriptData?.messages ?? [],
        );

        if (_pendingUserMessage != null &&
            _pendingUserMessage!.turnId != evt.turnId) {
          final prevTurnId = _pendingUserMessage!.turnId;
          _pendingUserMessage = _pendingUserMessage!.copyWith(
            turnId: evt.turnId,
          );
          final userIdx = msgs.lastIndexWhere(
            (m) =>
                m.isUser &&
                (m.turnId == prevTurnId ||
                    (m.inFlight && m.content == _pendingUserMessage!.content)),
          );
          if (userIdx >= 0) {
            msgs[userIdx] = msgs[userIdx].copyWith(turnId: evt.turnId);
          }
        } else if (_pendingUserMessage == null &&
            evt.text.trim().isNotEmpty &&
            !msgs.any((m) => m.isUser && m.turnId == evt.turnId)) {
          msgs.add(
            TranscriptMessage(
              role: 'user',
              content: evt.text,
              turnId: evt.turnId,
              inFlight: true,
              timestamp: evt.timestamp,
            ),
          );
        }

        final idx = msgs.indexWhere(
          (m) => m.isAssistant && m.turnId == evt.turnId,
        );
        if (idx >= 0) {
          msgs[idx] = msgs[idx].copyWith(inFlight: true);
        } else {
          msgs.add(
            TranscriptMessage(
              role: 'assistant',
              content: '',
              turnId: evt.turnId,
              inFlight: true,
              timestamp: evt.timestamp,
            ),
          );
        }
        _updateMessages(msgs);
        break;
      case ChatStreamEventType.textDelta:
        if (evt.text.isEmpty) return;
        final msgs = List<TranscriptMessage>.from(
          _transcriptData?.messages ?? [],
        );
        final idx = _findOrCreateAssistant(msgs, evt.turnId, evt.timestamp);
        final existing = msgs[idx];
        msgs[idx] = existing.copyWith(
          content: existing.content + evt.text,
          inFlight: true,
        );
        _updateMessages(msgs);
        break;
      case ChatStreamEventType.thoughtDelta:
        if (evt.thinking.isEmpty) return;
        final msgs = List<TranscriptMessage>.from(
          _transcriptData?.messages ?? [],
        );
        final idx = _findOrCreateAssistant(msgs, evt.turnId, evt.timestamp);
        final existing = msgs[idx];
        msgs[idx] = existing.copyWith(
          thinking: (existing.thinking ?? '') + evt.thinking,
          inFlight: true,
        );
        _updateMessages(msgs);
        break;
      case ChatStreamEventType.toolStart:
        final msgs = List<TranscriptMessage>.from(
          _transcriptData?.messages ?? [],
        );
        final idx = _findOrCreateAssistant(msgs, evt.turnId, evt.timestamp);
        final existing = msgs[idx];
        final tools = List<String>.from(existing.toolCalls)
          ..add(evt.formatToolCallSummary());
        final nextChecklist = evt.checklistCleared
            ? const <ChecklistItem>[]
            : (evt.checklist.isNotEmpty ? evt.checklist : null);
        msgs[idx] = existing.copyWith(
          toolCalls: tools,
          checklist: nextChecklist,
          checklistCleared: evt.checklistCleared
              ? true
              : (evt.checklist.isNotEmpty ? false : null),
          inFlight: true,
        );
        _updateMessages(msgs);
        break;
      case ChatStreamEventType.checklistUpdate:
        if (!evt.checklistCleared && evt.checklist.isEmpty) break;
        final msgs = List<TranscriptMessage>.from(
          _transcriptData?.messages ?? [],
        );
        final idx = _findOrCreateAssistant(msgs, evt.turnId, evt.timestamp);
        final existing = msgs[idx];
        final nextChecklist =
            evt.checklistCleared ? const <ChecklistItem>[] : evt.checklist;
        msgs[idx] = existing.copyWith(
          checklist: nextChecklist,
          checklistCleared: evt.checklistCleared,
          inFlight: true,
        );
        _updateMessages(msgs);
        break;
      case ChatStreamEventType.toolResult:
        break;
      case ChatStreamEventType.interactiveBlock:
        _awaitingTurnCompletion = false;
        _pendingUserMessage = null;
        _clearStreamResolvedState();
        if (_transcriptData != null) {
          final msgs = _transcriptData!.messages
              .map((m) => m.inFlight ? m.copyWith(inFlight: false) : m)
              .toList();
          _transcriptData = _transcriptData!.copyWith(
            messages: msgs,
            inFlightTurn:
                evt.blocked != null && _transcriptData!.inFlightTurn != null
                    ? _transcriptData!.inFlightTurn!.copyWith(
                        active: false,
                        blocked: evt.blocked,
                      )
                    : _transcriptData!.inFlightTurn,
          );
        }
        if (evt.blocked != null) {
          _session = _session.copyWith(
            state: SessionState.blocked,
            blocked: evt.blocked,
          );
        }
        notifyListeners();
        break;
      case ChatStreamEventType.controlResolved:
        final resolved = _activeBlockedSnapshot();
        final nextKey =
            resolved != null ? _blockIdentityKey(resolved) : _resolvedBlockKey;
        _resolvedBlockKey = nextKey;
        _streamResolvedBlock = nextKey != null;
        _awaitingTurnCompletion = true;
        _session = _session.copyWith(
          state: SessionState.working,
          clearBlocked: true,
        );
        if (_transcriptData?.inFlightTurn != null) {
          _transcriptData = _transcriptData!.copyWith(
            inFlightTurn: _transcriptData!.inFlightTurn!.copyWith(
              active: true,
              clearBlocked: true,
            ),
          );
        }
        notifyListeners();
        break;
      case ChatStreamEventType.turnComplete:
      case ChatStreamEventType.done:
      case ChatStreamEventType.turnCancelled:
      case ChatStreamEventType.error:
        _awaitingTurnCompletion = false;
        _pendingUserMessage = null;
        final wasBlocked =
            _session.state == SessionState.blocked || _session.blocked != null;
        if (wasBlocked) {
          _session = _session.copyWith(
            state: SessionState.idle,
            clearBlocked: true,
          );
        }
        if (_transcriptData != null) {
          final msgs = _transcriptData!.messages
              .map((m) => m.inFlight ? m.copyWith(inFlight: false) : m)
              .toList();
          if (_transcriptData!.inFlightTurn?.blocked != null) {
            _transcriptData = _transcriptData!.copyWith(
              inFlightTurn: _transcriptData!.inFlightTurn!.copyWith(
                active: false,
                clearBlocked: true,
              ),
            );
          }
          _updateMessages(msgs);
        } else if (wasBlocked) {
          notifyListeners();
        }
        refreshTranscriptSilently();
        break;
      default:
        break;
    }
  }

  int _findOrCreateAssistant(
    List<TranscriptMessage> msgs,
    String turnId,
    DateTime ts,
  ) {
    final tid = turnId.isNotEmpty ? turnId : _currentTurnId;
    final idx = msgs.lastIndexWhere(
      (m) =>
          m.isAssistant && (m.inFlight || (tid.isNotEmpty && m.turnId == tid)),
    );
    if (idx >= 0) return idx;
    msgs.add(
      TranscriptMessage(
        role: 'assistant',
        content: '',
        turnId: tid,
        inFlight: true,
        timestamp: ts,
      ),
    );
    return msgs.length - 1;
  }

  void _updateMessages(List<TranscriptMessage> msgs) {
    if (_transcriptData == null) {
      _transcriptData = TranscriptData(
        sessionId: _session.id,
        nativeId: _session.nativeId,
        agent: _session.agent,
        title: _session.displayTitle,
        cwd: _session.cwd,
        messages: msgs,
        rawMarkdown: '',
      );
    } else {
      _transcriptData = _transcriptData!.copyWith(messages: msgs);
    }
    notifyListeners();
  }

  Future<void> _loadInitialTranscript() async {
    final epoch = _sessionEpoch;
    _isLoading = true;
    _errorMessage = null;
    notifyListeners();
    try {
      final fetched = await _fetchData();
      if (epoch != _sessionEpoch) return;
      _reconcileSessionFromTranscript(fetched);
      _transcriptData = _stripResolvedInFlightBlock(fetched);
      _isLoading = false;
      notifyListeners();
      loadSubagents();
      if (_session.isHeadless && _streamSub == null) _connectStream();
    } catch (_) {
      if (epoch != _sessionEpoch) return;
      _isLoading = false;
      _errorMessage =
          'Unable to load transcript from host. Tap Retry to try again.';
      notifyListeners();
      if (_session.isHeadless && _streamSub == null) _connectStream();
    }
  }

  Future<void> loadTranscript() => _loadInitialTranscript();

  bool _hasAssistantPayload(TranscriptMessage m) =>
      m.content.trim().isNotEmpty ||
      (m.thinking != null && m.thinking!.trim().isNotEmpty) ||
      m.toolCalls.isNotEmpty ||
      m.checklist.isNotEmpty ||
      m.checklistCleared;

  List<TranscriptMessage> _preserveUnflushedAssistant(
    List<TranscriptMessage> merged,
  ) {
    final prevMsgs = _transcriptData?.messages ?? const <TranscriptMessage>[];
    if (prevMsgs.isEmpty) return merged;

    TranscriptMessage? live;
    for (var i = prevMsgs.length - 1; i >= 0; i--) {
      final m = prevMsgs[i];
      if (m.isUser) break;
      if (m.isAssistant &&
          (m.inFlight ||
              (_currentTurnId.isNotEmpty && m.turnId == _currentTurnId))) {
        if (_hasAssistantPayload(m)) {
          live = m;
        }
        break;
      }
    }
    if (live == null) return merged;

    final liveTurnId = live.turnId ?? '';
    final liveTrimmed = live.content.trim();

    // If a settled pre-question bubble is already persisted immediately before a later user
    // message (e.g. mid-turn Q&A answer), never merge it into or re-append it after the
    // post-answer segment. Guard exactMatch so an identical earlier-turn reply (e.g. "Done.")
    // cannot swallow a newly settled reply on the current turn before it flushes to disk.
    final lastMergedUserIdx = merged.lastIndexWhere((m) => m.isUser);
    if (!live.inFlight && lastMergedUserIdx > 0) {
      final hasPostUserAssistant =
          merged.skip(lastMergedUserIdx + 1).any((m) => m.isAssistant);
      final userIsClearlyAfterLive = merged[lastMergedUserIdx]
          .timestamp
          .isAfter(live.timestamp.add(const Duration(seconds: 2)));
      for (var i = lastMergedUserIdx - 1; i >= 0; i--) {
        final m = merged[i];
        if (m.isUser) break;
        if (!m.isAssistant) continue;
        final mTurnId = m.turnId ?? '';
        final sameTurnId = liveTurnId.isNotEmpty && mTurnId == liveTurnId;
        final conflictingTurnIds = liveTurnId.isNotEmpty &&
            mTurnId.isNotEmpty &&
            mTurnId != liveTurnId;
        final mTrimmed = m.content.trim();
        final exactMatch = !conflictingTurnIds &&
            liveTrimmed.isNotEmpty &&
            mTrimmed == liveTrimmed;
        if (sameTurnId ||
            (exactMatch && (hasPostUserAssistant || userIsClearlyAfterLive))) {
          return merged;
        }
      }
    }

    int matchIdx = -1;
    for (var i = merged.length - 1; i >= 0; i--) {
      final m = merged[i];
      if (m.isUser) break;
      if (!m.isAssistant) continue;
      if (liveTurnId.isNotEmpty && m.turnId == liveTurnId) {
        matchIdx = i;
        break;
      }
      if (m.inFlight) {
        matchIdx = i;
        break;
      }
      final mTrimmed = m.content.trim();
      if (liveTrimmed.isNotEmpty &&
          mTrimmed.isNotEmpty &&
          (liveTrimmed.startsWith(mTrimmed) ||
              mTrimmed.startsWith(liveTrimmed))) {
        matchIdx = i;
        break;
      }
    }

    if (matchIdx >= 0) {
      final existing = merged[matchIdx];
      final nextContent = live.content.length > existing.content.length
          ? live.content
          : existing.content;
      final nextThinking =
          (live.thinking?.length ?? 0) > (existing.thinking?.length ?? 0)
              ? live.thinking
              : existing.thinking;
      final nextTools = live.toolCalls.length > existing.toolCalls.length
          ? live.toolCalls
          : existing.toolCalls;
      final nextChecklistCleared =
          existing.checklistCleared || live.checklistCleared;
      final nextChecklist = nextChecklistCleared
          ? const <ChecklistItem>[]
          : (live.checklist.length > existing.checklist.length
              ? live.checklist
              : existing.checklist);
      final updated = existing.copyWith(
        content: nextContent,
        thinking: nextThinking,
        toolCalls: nextTools,
        checklist: nextChecklist,
        checklistCleared: nextChecklistCleared,
        turnId: (existing.turnId != null && existing.turnId!.isNotEmpty)
            ? existing.turnId
            : live.turnId,
        inFlight: existing.inFlight || live.inFlight,
      );
      final out = List<TranscriptMessage>.from(merged);
      out[matchIdx] = updated;
      return out;
    }

    // Do not re-append a settled bubble if a newer turn's user message already follows it on disk,
    // allowing a 2s grace window for same-turn JSONL write skew.
    if (!live.inFlight &&
        lastMergedUserIdx >= 0 &&
        (liveTurnId.isEmpty ||
            merged[lastMergedUserIdx].turnId != liveTurnId) &&
        merged[lastMergedUserIdx].timestamp.isAfter(
              live.timestamp.add(const Duration(seconds: 2)),
            )) {
      return merged;
    }

    // Do not re-append a stale local bubble if disk has already advanced to a newer turn.
    if (merged.isNotEmpty &&
        merged.last.timestamp.isAfter(
          live.timestamp.add(const Duration(seconds: 2)),
        ) &&
        (liveTurnId.isEmpty || merged.last.turnId != liveTurnId)) {
      return merged;
    }

    return [...merged, live];
  }

  Future<void> refreshTranscriptSilently() async {
    final epoch = _sessionEpoch;
    if (_isRefreshing) return;
    _isRefreshing = true;
    try {
      final fetched = await _fetchData();
      if (epoch != _sessionEpoch) return;
      _reconcileSessionFromTranscript(fetched);

      var merged = fetched.messages;
      final assistantCount = merged.where((m) => m.isAssistant).length;
      if (_awaitingTurnCompletion &&
          assistantCount > _assistantCountAtSend &&
          _session.state != SessionState.working) {
        _awaitingTurnCompletion = false;
        _pendingUserMessage = null;
      }
      if (_pendingUserMessage != null) {
        final newMsgs = merged.length > _messageCountAtSend
            ? merged.sublist(_messageCountAtSend)
            : <TranscriptMessage>[];
        final exists = newMsgs.any(
          (m) =>
              m.isUser &&
              (m.content.trim() == _pendingUserMessage!.content.trim() ||
                  (m.turnId != null &&
                      m.turnId == _pendingUserMessage!.turnId)),
        );
        if (exists || assistantCount > _assistantCountAtSend) {
          _pendingUserMessage = null;
        } else {
          merged = [...merged, _pendingUserMessage!];
        }
      }
      merged = _preserveUnflushedAssistant(merged);
      final cleaned = _stripResolvedInFlightBlock(fetched);
      _transcriptData = cleaned.copyWith(messages: merged);
      _errorMessage = null;
      notifyListeners();
    } catch (_) {
    } finally {
      _isRefreshing = false;
    }
  }

  Future<TranscriptData> _fetchData() async {
    final structured = await _apiClient.getStructuredTranscript(
      _host.url,
      _session.id,
      authToken: _host.authToken,
    );
    if (structured != null &&
        (structured.messages.isNotEmpty || structured.inFlightTurn != null)) {
      return structured;
    }
    final rawMd = await _apiClient.getTranscriptOrNull(
      _host.url,
      _session.id,
      authToken: _host.authToken,
    );
    if (rawMd != null && rawMd.trim().isNotEmpty) {
      return TranscriptData.fromRawMarkdown(
        sessionId: _session.id,
        agent: _session.agent,
        title: _session.displayTitle,
        markdown: rawMd,
      );
    }
    if (structured == null && rawMd == null) {
      throw Exception(
        'Unable to load transcript from host. Tap Retry to try again.',
      );
    }
    return structured ??
        TranscriptData(
          sessionId: _session.id,
          nativeId: _session.nativeId,
          agent: _session.agent,
          title: _session.displayTitle,
          cwd: _session.cwd,
          messages: const [],
          rawMarkdown: '',
        );
  }

  bool _subagentsMatch(List<SubagentInfo> a, List<SubagentInfo> b) {
    if (a.length != b.length) return false;
    for (var i = 0; i < a.length; i++) {
      if (a[i].id != b[i].id ||
          a[i].name != b[i].name ||
          a[i].role != b[i].role ||
          a[i].prompt != b[i].prompt ||
          a[i].state != b[i].state) {
        return false;
      }
    }
    return true;
  }

  Future<void> loadSubagents() async {
    final epoch = _sessionEpoch;
    try {
      final list = await _apiClient.getSubagents(
        _host.url,
        _session.id,
        authToken: _host.authToken,
      );
      if (epoch != _sessionEpoch) return;
      final next = list.where((s) => s.isRunning).toList();
      if (_subagentsMatch(_runningSubagents, next)) return;
      _runningSubagents = next;
      notifyListeners();
    } catch (_) {}
  }

  Future<PromptDispatchResult> submitPrompt(String text) async {
    final trimmed = text.trim();
    if (trimmed.isEmpty || _isSending) {
      return PromptDispatchResult.failure('Empty or busy prompt');
    }

    final ms = DateTime.now().millisecondsSinceEpoch;
    final hex = _random.nextInt(0xFFFFFF).toRadixString(16).padLeft(6, '0');
    final clientTurnId = 'ct_${ms}_$hex';

    final userMsg = TranscriptMessage(
      role: 'user',
      content: trimmed,
      turnId: clientTurnId,
      inFlight: true,
      timestamp: DateTime.now(),
    );

    final prevMessages = _transcriptData?.messages ?? [];
    _assistantCountAtSend = prevMessages.where((m) => m.isAssistant).length;
    _messageCountAtSend = prevMessages.length;
    _pendingUserMessage = userMsg;
    _isSending = true;
    _awaitingTurnCompletion = true;
    _updateMessages([...prevMessages, userMsg]);

    PromptDispatchResult res = await _apiClient.sendPromptDetailed(
      _host.url,
      _session.id,
      trimmed,
      authToken: _host.authToken,
      clientTurnId: clientTurnId,
    );

    if (!res.ok) {
      res = await _apiClient.sendPromptDetailed(
        _host.url,
        _session.id,
        trimmed,
        authToken: _host.authToken,
        clientTurnId: clientTurnId,
      );
    }

    if (!res.ok) {
      _pendingUserMessage = null;
      _awaitingTurnCompletion = false;
      _isSending = false;
      _updateMessages(prevMessages);
      return res;
    }

    _isSending = false;
    notifyListeners();
    return res;
  }

  void cancelTurnLocally() {
    _awaitingTurnCompletion = false;
    _isSending = false;
    _pendingUserMessage = null;
    notifyListeners();
  }

  void onAppResumed() {
    refreshTranscriptSilently();
    loadSubagents();
    if (_session.isHeadless && _streamSub == null) _connectStream();
  }

  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _streamSub?.cancel();
    _pollingTimer?.cancel();
    _chatStreamClient.dispose();
    super.dispose();
  }
}
