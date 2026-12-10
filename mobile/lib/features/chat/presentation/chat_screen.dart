import 'dart:async';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import '../../../core/layout/responsive_breakpoints.dart';
import '../../../core/models/headless_models.dart';
import '../../../core/models/session.dart';
import '../../../core/models/transcript.dart';
import '../../../core/network/api_client.dart';
import '../../../core/providers/fleet_providers.dart';
import '../../../core/providers/tablet_workspace_provider.dart';
import '../../../core/services/audio_companion_service.dart';
import '../../../core/theme/app_colors.dart';
import '../../../core/theme/app_spacing.dart';
import '../../../core/theme/app_typography.dart';
import '../../../core/utils/session_host_resolver.dart';
import '../../headless/presentation/headless_auth_card.dart';
import '../../headless/presentation/headless_config_sheet.dart';
import '../../headless/presentation/headless_question_card.dart';
import '../../terminal/presentation/terminal_screen.dart';
import '../../transcript/application/headless_chat_stream_controller.dart';
import '../../transcript/presentation/headless_autocomplete_strip.dart';
import '../../transcript/presentation/headless_command_dispatcher.dart';
import '../../transcript/presentation/subagents_dock.dart';
import 'chat_composer_bar.dart';
import 'chat_session_app_bar.dart';

typedef PickedAttachmentFile = ({String path, String name});

class ChatAttachmentPicker {
  const ChatAttachmentPicker();

  Future<PickedAttachmentFile?> pickFromGallery() async {
    final file = await ImagePicker().pickImage(source: ImageSource.gallery);
    if (file == null || file.path.isEmpty) return null;
    return (path: file.path, name: file.name);
  }

  Future<PickedAttachmentFile?> pickFromCamera() async {
    final file = await ImagePicker().pickImage(source: ImageSource.camera);
    if (file == null || file.path.isEmpty) return null;
    return (path: file.path, name: file.name);
  }

  Future<PickedAttachmentFile?> pickFile() async {
    final res = await FilePicker.platform.pickFiles();
    final file = res?.files.firstOrNull;
    final path = file?.path;
    if (path == null || path.isEmpty) return null;
    return (path: path, name: file!.name);
  }
}

final chatAttachmentPickerProvider = Provider<ChatAttachmentPicker>(
  (ref) => const ChatAttachmentPicker(),
);

class ChatScreen extends ConsumerStatefulWidget {
  final Session session;
  final bool isEmbedded;
  final IconData? leadingIcon;
  final Key? leadingKey;
  final VoidCallback? onLeadingAction;

  const ChatScreen({
    super.key,
    required this.session,
    this.isEmbedded = false,
    this.leadingIcon,
    this.leadingKey,
    this.onLeadingAction,
  });

  static Future<void> open(BuildContext context, Session session) {
    return Navigator.of(context).push(
      MaterialPageRoute(builder: (_) => ChatScreen(session: session)),
    );
  }

  @override
  ConsumerState<ChatScreen> createState() => _ChatScreenState();
}

class _ChatScreenState extends ConsumerState<ChatScreen>
    with WidgetsBindingObserver {
  late Session _activeSession = widget.session;
  final List<HeadlessEphemeralCardEntry> _ephemeralCards = [];
  final List<PendingChatAttachment> _pendingAttachments = [];
  int _attachmentSeq = 0;
  final ScrollController _scrollController = ScrollController();
  final TextEditingController _promptController = TextEditingController();
  final FocusNode _promptFocusNode = FocusNode();
  bool _showJumpToBottom = false;
  bool _isAutoScrolling = false;
  int _autoScrollGeneration = 0;
  bool _syncingDraft = false;
  String _lastTranscriptSignature = '';
  late final HeadlessChatStreamController _streamController;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _scrollController.addListener(_onScroll);
    _restoreDraft();
    _promptController.addListener(_onPromptChanged);
    final host = SessionHostResolver.resolveHostRecord(
        ref.read(hostsListProvider), _activeSession.host);
    _streamController = HeadlessChatStreamController(
      session: _activeSession,
      host: host,
      apiClient: ref.read(apiClientProvider),
    );
    _streamController.addListener(_onStreamUpdated);
    _streamController.init();
  }

  void _restoreDraft() {
    _syncingDraft = true;
    final draft = ref.read(tabletDraftPromptsProvider)[_activeSession.id] ?? '';
    _promptController.text = draft;
    _promptController.selection = TextSelection.collapsed(offset: draft.length);
    _syncingDraft = false;
  }

  void _onPromptChanged() {
    if (_syncingDraft || !mounted) return;
    ref
        .read(tabletDraftPromptsProvider.notifier)
        .setDraft(_activeSession.id, _promptController.text);
  }

  @override
  void didUpdateWidget(covariant ChatScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.session.id != widget.session.id &&
        _activeSession.id != widget.session.id) {
      _activeSession = widget.session;
      _pendingAttachments.clear();
      _showJumpToBottom = false;
      _lastTranscriptSignature = '';
      _restoreDraft();
      final h = SessionHostResolver.resolveHostRecord(
          ref.read(hostsListProvider), _activeSession.host);
      _streamController.rotateToSession(_activeSession, h);
    }
  }

  String _computeTranscriptScrollSignature() {
    final msgs = _streamController.transcriptData?.messages ?? const [];
    final pending = _streamController.pendingUserMessage;
    if (msgs.isEmpty && pending == null) return '';
    final last = msgs.isNotEmpty ? msgs.last : null;
    final checklistSig = last == null
        ? ''
        : '${last.checklistCleared}|${last.checklist.length}|'
            '${last.checklist.map((c) => '${c.status.name}:${c.displayLabel}').join(',')}';
    return '${msgs.length}|${last?.turnId ?? ''}|${last?.content.length ?? 0}|'
        '${last?.thinking?.length ?? 0}|${last?.toolCalls.length ?? 0}|'
        '$checklistSig|${pending?.turnId ?? ''}|${pending?.content.length ?? 0}';
  }

  void _onStreamUpdated() {
    if (!mounted) return;
    final nextSig = _computeTranscriptScrollSignature();
    final wasEmpty = _lastTranscriptSignature.isEmpty;
    final contentChanged = nextSig != _lastTranscriptSignature;
    _lastTranscriptSignature = nextSig;
    if (nextSig.isEmpty) _showJumpToBottom = false;
    setState(() {});
    if (contentChanged && nextSig.isNotEmpty && !_showJumpToBottom) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || _showJumpToBottom) return;
        if (wasEmpty) {
          _jumpToBottomAndSettle();
        } else {
          _scrollToBottom();
        }
      });
    }
  }

  void _handleSessionRotated(Session nextSession, String? notice) {
    if (!mounted) return;
    final prevId = _activeSession.id;
    setState(() {
      _activeSession = nextSession;
      _pendingAttachments.clear();
      _showJumpToBottom = false;
      _lastTranscriptSignature = '';
      _ephemeralCards.add(HeadlessEphemeralCardEntry(
        id: 'rot_${DateTime.now().millisecondsSinceEpoch}',
        kind: 'status',
        createdAt: DateTime.now(),
        statusTitle: 'Conversation Rotated',
        statusBody: notice ?? 'Rotated to ${nextSession.displayTitle}',
      ));
    });
    ref.read(fleetSessionsProvider.notifier).upsertSession(nextSession);
    if (widget.isEmbedded) {
      if (prevId != nextSession.id) {
        final aliases = ref.read(tabletSessionKeyAliasesProvider);
        ref.read(tabletSessionKeyAliasesProvider.notifier).state = {
          ...aliases,
          nextSession.id: prevId,
        };
      }
      ref.read(selectedTabletSessionProvider.notifier).state = nextSession;
    }
    final h = SessionHostResolver.resolveHostRecord(
        ref.read(hostsListProvider), nextSession.host);
    _streamController.rotateToSession(nextSession, h);
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _promptController.removeListener(_onPromptChanged);
    _streamController.removeListener(_onStreamUpdated);
    _streamController.dispose();
    _scrollController.dispose();
    _promptController.dispose();
    _promptFocusNode.dispose();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    super.didChangeAppLifecycleState(state);
    if (state == AppLifecycleState.resumed && mounted) {
      _streamController.onAppResumed();
      if (ref.read(hostsListProvider).isNotEmpty) {
        ref.read(fleetSessionsProvider.notifier).refreshSessions();
      }
    }
  }

  Session _resolveLiveSession([List<Session>? sessions]) =>
      SessionHostResolver.resolveLiveSession(
          sessions ?? ref.read(fleetSessionsProvider), _activeSession);

  Blocked? _resolveEffectiveBlocked(Session currentSession) {
    if (_streamController.streamResolvedBlock) {
      return null;
    }
    return (currentSession.state == SessionState.blocked
            ? currentSession.blocked
            : null) ??
        (_streamController.session.state == SessionState.blocked
            ? _streamController.session.blocked
            : null) ??
        _streamController.transcriptData?.inFlightTurn?.blocked;
  }

  bool get _isSessionWorking {
    final currentSession = _resolveLiveSession();
    if (_resolveEffectiveBlocked(currentSession) != null ||
        (!_streamController.streamResolvedBlock &&
            (currentSession.state == SessionState.blocked ||
                _streamController.session.state == SessionState.blocked))) {
      return false;
    }
    return _streamController.isSending ||
        _streamController.awaitingTurnCompletion ||
        currentSession.state == SessionState.working;
  }

  void _onScroll() {
    if (!_scrollController.hasClients || _isAutoScrolling) return;
    final pos = _scrollController.position;
    final away = (pos.maxScrollExtent - pos.pixels) > 300;
    if (away != _showJumpToBottom) setState(() => _showJumpToBottom = away);
  }

  Future<ResolvedSessionHost> _resolveHost() =>
      SessionHostResolver.resolveSessionEndpoint(
        getHosts: () => ref.read(hostsListProvider),
        session: _resolveLiveSession(),
        isMounted: () => mounted,
      );

  Future<({String url, String? authToken})> _resolveHostRecord() =>
      _resolveHost().then((r) => (url: r.url, authToken: r.authToken));

  void _jumpToBottomAndSettle({int remainingPasses = 2}) {
    if (!mounted || _showJumpToBottom || !_scrollController.hasClients) return;
    final prevMax = _scrollController.position.maxScrollExtent;
    _scrollToBottom(animate: false);
    if (remainingPasses > 1) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || _showJumpToBottom || !_scrollController.hasClients) {
          return;
        }
        if ((_scrollController.position.maxScrollExtent - prevMax).abs() > 1) {
          _jumpToBottomAndSettle(remainingPasses: remainingPasses - 1);
        }
      });
    }
  }

  void _scrollToBottom({bool animate = true}) {
    if (!_scrollController.hasClients) return;
    final target = _scrollController.position.maxScrollExtent;
    if (!animate) {
      _isAutoScrolling = true;
      _scrollController.jumpTo(target);
      _isAutoScrolling = false;
      return;
    }
    final gen = ++_autoScrollGeneration;
    _isAutoScrolling = true;
    _scrollController
        .animateTo(target,
            duration: const Duration(milliseconds: 250), curve: Curves.easeOut)
        .whenComplete(() {
      if (gen == _autoScrollGeneration) {
        _isAutoScrolling = false;
        if (mounted) _onScroll();
      }
    });
  }

  void _removeAttachment(String id) {
    setState(() {
      _pendingAttachments.removeWhere((a) => a.id == id);
    });
  }

  Future<void> _showAttachmentOptions() async {
    final picker = ref.read(chatAttachmentPickerProvider);
    final action =
        await showModalBottomSheet<Future<PickedAttachmentFile?> Function()>(
      context: context,
      backgroundColor: AppColors.surface,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(16)),
      ),
      builder: (sheetCtx) => SafeArea(
        top: false,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            ListTile(
              key: const ValueKey('attach_option_gallery'),
              leading: const Icon(Icons.photo_library_rounded,
                  color: AppColors.infoCyan),
              title: Text('Photo Library',
                  style: AppTypography.bodyMedium
                      .copyWith(color: AppColors.textPrimary)),
              onTap: () => Navigator.of(sheetCtx).pop(picker.pickFromGallery),
            ),
            ListTile(
              key: const ValueKey('attach_option_camera'),
              leading: const Icon(Icons.camera_alt_rounded,
                  color: AppColors.infoCyan),
              title: Text('Take Photo',
                  style: AppTypography.bodyMedium
                      .copyWith(color: AppColors.textPrimary)),
              onTap: () => Navigator.of(sheetCtx).pop(picker.pickFromCamera),
            ),
            ListTile(
              key: const ValueKey('attach_option_file'),
              leading: const Icon(Icons.attach_file_rounded,
                  color: AppColors.infoCyan),
              title: Text('Choose File',
                  style: AppTypography.bodyMedium
                      .copyWith(color: AppColors.textPrimary)),
              onTap: () => Navigator.of(sheetCtx).pop(picker.pickFile),
            ),
          ],
        ),
      ),
    );
    if (action == null || !mounted) return;
    try {
      final picked = await action();
      if (picked == null || !mounted) return;
      await _uploadAttachment(picked);
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('Failed to select attachment: $e'),
          backgroundColor: AppColors.statusCoral,
        ),
      );
    }
  }

  Future<void> _uploadAttachment(PickedAttachmentFile picked) async {
    final id =
        'att_${DateTime.now().millisecondsSinceEpoch}_${_attachmentSeq++}';
    final fallbackName = picked.path
            .split(RegExp(r'[/\\]'))
            .where((p) => p.isNotEmpty)
            .lastOrNull ??
        'attachment';
    final filename = picked.name.trim().isNotEmpty ? picked.name : fallbackName;

    setState(() {
      _pendingAttachments.add(PendingChatAttachment(
        id: id,
        filename: filename,
        isUploading: true,
      ));
    });

    try {
      final host = await _resolveHost();
      if (!mounted) return;
      final res = await ref.read(apiClientProvider).uploadFile(
            host.url,
            filePath: picked.path,
            fileName: filename,
            sessionId: _resolveLiveSession().id,
            authToken: host.authToken,
          );
      if (!mounted) return;
      final remotePath = res['path']?.toString() ?? '';
      if (remotePath.isEmpty) {
        throw const ApiHttpException(500, 'Upload returned empty path');
      }
      setState(() {
        final idx = _pendingAttachments.indexWhere((a) => a.id == id);
        if (idx != -1) {
          _pendingAttachments[idx] = _pendingAttachments[idx].copyWith(
            remotePath: remotePath,
            isUploading: false,
            clearError: true,
          );
        }
      });
    } catch (e) {
      if (!mounted) return;
      final msg = e is ApiHttpException ? e.message : e.toString();
      setState(() {
        final idx = _pendingAttachments.indexWhere((a) => a.id == id);
        if (idx != -1) {
          _pendingAttachments[idx] = _pendingAttachments[idx].copyWith(
            isUploading: false,
            error: msg,
          );
        }
      });
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('Failed to upload $filename: $msg'),
          backgroundColor: AppColors.statusCoral,
        ),
      );
    }
  }

  Future<void> _sendPrompt() async {
    final currentSession = _resolveLiveSession();
    final activeAttachments = currentSession.isHeadless
        ? _pendingAttachments
        : const <PendingChatAttachment>[];
    if (activeAttachments.any((a) => a.isUploading)) return;
    if (activeAttachments.any((a) => a.error != null)) {
      ScaffoldMessenger.of(context)
        ..clearSnackBars()
        ..showSnackBar(const SnackBar(
          content: Text('Remove failed attachment(s) before sending'),
          backgroundColor: AppColors.statusCoral,
        ));
      return;
    }
    final text = _promptController.text.trim();
    final readyAttachments = activeAttachments.where((a) => a.isReady).toList();
    if (text.isEmpty && readyAttachments.isEmpty) return;

    final isSlashOrShell = readyAttachments.isEmpty &&
        (text.startsWith('/') || text.startsWith('!'));
    if (_streamController.isSending && !isSlashOrShell) return;

    if (isSlashOrShell) {
      final host = SessionHostResolver.resolveHostRecord(
          ref.read(hostsListProvider), currentSession.host);
      final dispatcher = HeadlessCommandDispatcher(
        apiClient: ref.read(apiClientProvider),
        host: host,
        onOpenConfig: () => HeadlessConfigSheet.show(context, currentSession),
        onTakeWheel: () => _takeTheWheel(currentSession),
        onRotateSession: (newSession, {notice}) =>
            _handleSessionRotated(newSession, notice),
        onSessionUpdated: (updated) {
          ref.read(fleetSessionsProvider.notifier).upsertSession(updated);
          _streamController.updateSession(updated);
        },
      );
      final res = await dispatcher.dispatch(currentSession, text);
      if (!mounted) return;
      if (res.intercepted) {
        if (res.card != null) setState(() => _ephemeralCards.add(res.card!));
        _promptController.clear();
        _scrollToBottom();
        return;
      }
    }
    if (_streamController.isSending) return;

    var daemonPrompt = text;
    if (readyAttachments.isNotEmpty) {
      final attachInstructions = readyAttachments
          .map((att) =>
              '[Attached file: "${att.remotePath}"]\nPlease inspect the attached file.')
          .join('\n\n');
      daemonPrompt = daemonPrompt.isNotEmpty
          ? '$daemonPrompt\n\n$attachInstructions'
          : 'Please inspect the attached file(s).\n\n$attachInstructions';
    }

    final previousAttachments = currentSession.isHeadless
        ? List<PendingChatAttachment>.from(_pendingAttachments)
        : const <PendingChatAttachment>[];
    _promptController.clear();
    if (currentSession.isHeadless && _pendingAttachments.isNotEmpty) {
      setState(() => _pendingAttachments.clear());
    }
    _streamController.updateSession(currentSession);
    final submitRes = await _streamController.submitPrompt(daemonPrompt);
    if (!mounted) return;
    if (!submitRes.ok) {
      _promptController.text = text;
      if (previousAttachments.isNotEmpty) {
        setState(() => _pendingAttachments.addAll(previousAttachments));
      }
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(
        content: Text('Failed to dispatch prompt to agent'),
        backgroundColor: AppColors.statusCoral,
      ));
    }
    _scrollToBottom();
  }

  Future<void> _cancelTurn() async {
    HapticFeedback.mediumImpact();
    try {
      final host = await _resolveHost();
      if (!mounted) return;
      await ref.read(apiClientProvider).cancelTurn(
          host.url, _resolveLiveSession().id,
          authToken: host.authToken);
      if (mounted) {
        _streamController.cancelTurnLocally();
        _streamController.refreshTranscriptSilently();
        ScaffoldMessenger.of(context).showSnackBar(const SnackBar(
            content: Text('Turn cancelled'),
            backgroundColor: AppColors.surfaceHighlight));
      }
    } catch (_) {}
  }

  Future<void> _takeTheWheel(Session s) async {
    HapticFeedback.mediumImpact();
    final host = await _resolveHost();
    if (!mounted) return;
    try {
      final res = await ref
          .read(apiClientProvider)
          .takeWheel(host.url, s.id, authToken: host.authToken);
      if (!mounted) return;
      final tmux = res?['tmux_name']?.toString() ??
          res?['tmux_session_name']?.toString() ??
          s.tmuxName;
      final updated = s.copyWith(
          engineType: 'tmux',
          managed: true,
          tmuxName: tmux.isNotEmpty ? tmux : 'ackbar-${s.id}');
      ref.read(fleetSessionsProvider.notifier).upsertSession(updated);
      if (widget.isEmbedded) {
        ref.read(selectedTabletSessionProvider.notifier).state = updated;
      } else {
        TerminalScreen.openReplacement(context, updated);
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(
            content: Text('Failed to take wheel: $e'),
            backgroundColor: AppColors.statusCoral));
      }
    }
  }

  Future<void> _speakMessage(int index, String content,
      {bool forceRefresh = false, bool forceFull = false}) async {
    final host = await _resolveHost();
    if (!mounted) return;
    await ref.read(audioCompanionServiceProvider.notifier).speakMessage(
        _resolveLiveSession(), index, content,
        forceRefresh: forceRefresh,
        forceFull: forceFull,
        hostUrl: host.url,
        authToken: host.authToken);
  }

  void _autoReadLatestAssistantMessage() {
    final msgs = _streamController.transcriptData?.messages ?? [];
    final last = msgs
        .lastIndexWhere((m) => m.isAssistant && m.content.trim().isNotEmpty);
    if (last != -1) _speakMessage(last, msgs[last].content);
  }

  void _handleRecognizedSpeech(String text, bool isFinal) {
    if (!mounted || text.trim().isEmpty) return;
    final t = text.trim();
    if (!isFinal) {
      _promptController.text = t;
      _promptController.selection =
          TextSelection.fromPosition(TextPosition(offset: t.length));
      return;
    }
    final norm = t.toLowerCase().replaceAll(RegExp(r'[.,!?;:]+$'), '').trim();
    if (const {'repeat that', 'read that again', 'repeat', 'replay'}
        .contains(norm)) {
      _promptController.clear();
      _autoReadLatestAssistantMessage();
      return;
    }
    final auto = ref.read(audioCompanionServiceProvider).autoReadEnabled;
    _promptController.text = (auto && !t.contains('[Reply concisely'))
        ? '$t [Reply concisely in 2–3 spoken sentences]'
        : t;
    _sendPrompt();
  }

  Future<void> _toggleAntigravityLiveVoice(Session s) async {
    HapticFeedback.mediumImpact();
    final host = await _resolveHost();
    if (!mounted) return;
    if (!ref.read(audioCompanionServiceProvider).liveVoiceConnected &&
        s.isHeadless) {
      await ref
          .read(apiClientProvider)
          .takeWheel(host.url, s.id, authToken: host.authToken);
    }
    if (mounted) {
      await ref
          .read(audioCompanionServiceProvider.notifier)
          .toggleAntigravityLiveVoice(s,
              hostUrl: host.url, authToken: host.authToken);
    }
  }

  void _listenFleetUpdates() {
    ref.listen<List<Session>>(fleetSessionsProvider, (prev, next) {
      final s = SessionHostResolver.findMatchingSession(next, _activeSession);
      if (s == null) return;
      _streamController.updateSession(s);
      final p = SessionHostResolver.findMatchingSession(prev, _activeSession) ??
          _activeSession;
      if (p.state == SessionState.working && s.state != SessionState.working) {
        _streamController.refreshTranscriptSilently().then((_) {
          if (mounted &&
              ref.read(audioCompanionServiceProvider).autoReadEnabled) {
            _autoReadLatestAssistantMessage();
          }
        });
        _streamController.loadSubagents();
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    _listenFleetUpdates();
    final sessions = ref.watch(fleetSessionsProvider);
    final currentSession = _resolveLiveSession(sessions);
    _streamController.updateSession(currentSession, notify: false);
    final effectiveBlocked = _resolveEffectiveBlocked(currentSession);
    final isWorking = _isSessionWorking;
    final messages = _streamController.transcriptData?.messages ?? [];
    final pending = _streamController.pendingUserMessage;
    final isTablet = ResponsiveBreakpoints.isTablet(context);
    final isCompact = ResponsiveBreakpoints.isKeyboardCompact(context);

    Widget wrap760(Widget child, [double? hf]) => !isTablet
        ? child
        : Center(
            heightFactor: hf,
            child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 760),
                child: child));

    return Scaffold(
      backgroundColor: AppColors.surface,
      appBar: ChatSessionAppBar(
        session: currentSession,
        messageCount: messages.length,
        isEmbedded: widget.isEmbedded,
        isCompact: isCompact,
        leadingIcon: widget.leadingIcon,
        leadingKey: widget.leadingKey,
        onLeadingAction: widget.onLeadingAction,
        onOpenConfig: isCompact
            ? () => HeadlessConfigSheet.show(context, currentSession)
            : null,
        onToggleLiveVoice: () => _toggleAntigravityLiveVoice(currentSession),
        onToggleMic: () => ref
            .read(audioCompanionServiceProvider.notifier)
            .toggleMic(onResult: _handleRecognizedSpeech),
        onTakeWheel: () => _takeTheWheel(currentSession),
        onRefresh: _streamController.loadTranscript,
      ),
      body: SafeArea(
        child: Column(children: [
          if (!isCompact) HeadlessConfigPillBar(session: currentSession),
          Expanded(
              child: wrap760(ChatTurnListView(
            scrollController: _scrollController,
            messages: messages,
            ephemeralCards: _ephemeralCards,
            pendingUserMessage: pending,
            session: currentSession,
            isLoading: _streamController.isLoading,
            errorMessage: _streamController.errorMessage,
            onRetry: _streamController.loadTranscript,
            onSpeak: _speakMessage,
            onDismissCard: (i) => setState(() => _ephemeralCards.removeAt(i)),
            onAttachToPrompt: (t) =>
                _promptController.text = '${_promptController.text} $t'.trim(),
            showJumpToBottom: _showJumpToBottom,
            onJumpToBottom: _scrollToBottom,
          ))),
          wrap760(
            Column(mainAxisSize: MainAxisSize.min, children: [
              SubagentsDock(
                  runningSubagents: _streamController.runningSubagents),
              if (effectiveBlocked != null &&
                  effectiveBlocked.kind == BlockKind.auth)
                HeadlessAuthCard(
                    session: currentSession.blocked != null
                        ? currentSession
                        : currentSession.copyWith(
                            state: SessionState.blocked,
                            blocked: effectiveBlocked),
                    surfacePrefix: 'transcript',
                    onResolved: _streamController.loadTranscript),
              if (effectiveBlocked != null &&
                  effectiveBlocked.kind != BlockKind.auth)
                HeadlessQuestionCard(
                    session: currentSession.blocked != null
                        ? currentSession
                        : currentSession.copyWith(
                            state: SessionState.blocked,
                            blocked: effectiveBlocked),
                    blocked: effectiveBlocked,
                    onDismissedIdle: () {
                      final submittedBlocked = effectiveBlocked;
                      _streamController.markBlockResolved(
                          submittedBlocked, false);
                      _streamController.refreshTranscriptSilently();
                    },
                    onResolved: () {
                      final submittedBlocked = effectiveBlocked;
                      if (submittedBlocked.kind != BlockKind.rateLimit) {
                        _streamController.markBlockResolved(submittedBlocked);
                      }
                      _streamController.refreshTranscriptSilently();
                    }),
              if (currentSession.isHeadless)
                HeadlessAutocompleteStrip(
                    controller: _promptController,
                    session: currentSession,
                    resolveHost: _resolveHostRecord),
              ChatComposerBar(
                session: currentSession,
                isWorking: isWorking,
                promptController: _promptController,
                promptFocusNode: _promptFocusNode,
                pendingAttachments:
                    currentSession.isHeadless ? _pendingAttachments : const [],
                onAttachPressed:
                    currentSession.isHeadless ? _showAttachmentOptions : null,
                onRemoveAttachment: _removeAttachment,
                onSend: _sendPrompt,
                onCancel: _cancelTurn,
                isCompact: isCompact,
              ),
            ]),
            1.0,
          ),
        ]),
      ),
    );
  }
}
