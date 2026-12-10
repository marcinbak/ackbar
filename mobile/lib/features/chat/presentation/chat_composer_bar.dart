import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/layout/responsive_breakpoints.dart';
import '../../../core/models/headless_models.dart';
import '../../../core/models/session.dart';
import '../../../core/models/transcript.dart';
import '../../../core/providers/fleet_providers.dart';
import '../../../core/theme/app_colors.dart';
import '../../../core/theme/app_spacing.dart';
import '../../../core/theme/app_typography.dart';
import '../../transcript/presentation/headless_command_cards.dart';
import '../../transcript/presentation/speech_companion_bar.dart';
import '../../transcript/presentation/transcript_turn_bubble.dart';

class PendingChatAttachment {
  final String id;
  final String filename;
  final String? remotePath;
  final bool isUploading;
  final String? error;

  const PendingChatAttachment({
    required this.id,
    required this.filename,
    this.remotePath,
    this.isUploading = false,
    this.error,
  });

  bool get isReady =>
      !isUploading &&
      error == null &&
      remotePath != null &&
      remotePath!.isNotEmpty;

  PendingChatAttachment copyWith({
    String? remotePath,
    bool? isUploading,
    String? error,
    bool clearError = false,
  }) {
    return PendingChatAttachment(
      id: id,
      filename: filename,
      remotePath: remotePath ?? this.remotePath,
      isUploading: isUploading ?? this.isUploading,
      error: clearError ? null : (error ?? this.error),
    );
  }
}

class ChatComposerBar extends ConsumerWidget {
  final Session session;
  final bool isWorking;
  final TextEditingController promptController;
  final FocusNode promptFocusNode;
  final VoidCallback onSend, onCancel;
  final bool? isCompact;
  final List<PendingChatAttachment> pendingAttachments;
  final VoidCallback? onAttachPressed;
  final ValueChanged<String>? onRemoveAttachment;

  const ChatComposerBar({
    super.key,
    required this.session,
    required this.isWorking,
    required this.promptController,
    required this.promptFocusNode,
    required this.onSend,
    required this.onCancel,
    this.isCompact,
    this.pendingAttachments = const [],
    this.onAttachPressed,
    this.onRemoveAttachment,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final audioCompanion = ref.watch(audioCompanionServiceProvider);
    final compact =
        isCompact ?? ResponsiveBreakpoints.isKeyboardCompact(context);

    return Container(
      decoration: const BoxDecoration(
        color: AppColors.surface,
        border:
            Border(top: BorderSide(color: AppColors.outlineSubtle, width: 1)),
      ),
      padding:
          const EdgeInsets.symmetric(horizontal: AppSpacing.md, vertical: 8),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (audioCompanion.activeSuggestedChips.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: SpeechCompanionBar(
                chips: audioCompanion.activeSuggestedChips,
                onChipSelected: (c) {
                  promptController.text = c;
                  onSend();
                },
                onClear:
                    ref.read(audioCompanionServiceProvider.notifier).clearChips,
              ),
            ),
          if (pendingAttachments.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: SizedBox(
                height: 34,
                child: ListView.separated(
                  scrollDirection: Axis.horizontal,
                  itemCount: pendingAttachments.length,
                  separatorBuilder: (_, __) => const SizedBox(width: 6),
                  itemBuilder: (context, index) {
                    final att = pendingAttachments[index];
                    final hasError = att.error != null;
                    return Container(
                      key: ValueKey('pending_attachment_${att.id}'),
                      padding: const EdgeInsets.symmetric(
                          horizontal: 8, vertical: 4),
                      decoration: BoxDecoration(
                        color: AppColors.terminalBlack,
                        borderRadius: BorderRadius.circular(8),
                        border: Border.all(
                          color: hasError
                              ? AppColors.statusCoral
                              : AppColors.outlineSubtle,
                        ),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          if (att.isUploading)
                            const SizedBox(
                              width: 12,
                              height: 12,
                              child: CircularProgressIndicator(
                                strokeWidth: 1.5,
                                color: AppColors.infoCyan,
                              ),
                            )
                          else if (hasError)
                            const Icon(Icons.error_outline_rounded,
                                size: 14, color: AppColors.statusCoral)
                          else
                            const Icon(Icons.insert_drive_file_rounded,
                                size: 14, color: AppColors.infoCyan),
                          const SizedBox(width: 6),
                          ConstrainedBox(
                            constraints: const BoxConstraints(maxWidth: 150),
                            child: Text(
                              att.filename,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: AppTypography.codeXs.copyWith(
                                color: hasError
                                    ? AppColors.statusCoral
                                    : AppColors.textPrimary,
                              ),
                            ),
                          ),
                          if (onRemoveAttachment != null) ...[
                            const SizedBox(width: 4),
                            InkWell(
                              key: ValueKey('remove_attachment_${att.id}'),
                              onTap: () => onRemoveAttachment!(att.id),
                              borderRadius: BorderRadius.circular(10),
                              child: const Padding(
                                padding: EdgeInsets.all(2),
                                child: Icon(Icons.close_rounded,
                                    size: 14, color: AppColors.textMuted),
                              ),
                            ),
                          ],
                        ],
                      ),
                    );
                  },
                ),
              ),
            ),
          Row(
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              if (onAttachPressed != null) ...[
                IconButton(
                  key: const ValueKey('chat_attach_button'),
                  icon: const Icon(Icons.attach_file_rounded,
                      size: 20, color: AppColors.textSecondary),
                  tooltip: 'Attach photo or file',
                  visualDensity: VisualDensity.compact,
                  onPressed: onAttachPressed,
                ),
                const SizedBox(width: 4),
              ],
              Expanded(
                child: Container(
                  decoration: BoxDecoration(
                    color: AppColors.terminalBlack,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(
                      color: isWorking
                          ? AppColors.infoCyan
                          : AppColors.outlineSubtle,
                      width: 1,
                    ),
                  ),
                  padding:
                      const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                  child: TextField(
                    controller: promptController,
                    focusNode: promptFocusNode,
                    minLines: 1,
                    maxLines: 5,
                    style: AppTypography.bodySmall
                        .copyWith(color: AppColors.textPrimary),
                    textInputAction: TextInputAction.send,
                    onSubmitted: (_) => onSend(),
                    decoration: InputDecoration(
                      isDense: true,
                      contentPadding: EdgeInsets.zero,
                      border: InputBorder.none,
                      hintText: 'Ask ${session.agentDisplayName}...',
                      hintStyle: AppTypography.bodySmall
                          .copyWith(color: AppColors.textMuted),
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 8),
              ValueListenableBuilder<TextEditingValue>(
                valueListenable: promptController,
                builder: (context, value, _) {
                  final hasText = value.text.trim().isNotEmpty;
                  final hasReadyAttachments =
                      pendingAttachments.any((a) => a.isReady);
                  final hasUploadingAttachments =
                      pendingAttachments.any((a) => a.isUploading);
                  return Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (isWorking)
                        IconButton(
                          icon: const Icon(Icons.stop_circle_rounded,
                              size: 28, color: AppColors.statusCoral),
                          tooltip: 'Cancel turn',
                          onPressed: onCancel,
                        ),
                      if (!isWorking || hasText || hasReadyAttachments)
                        IconButton(
                          icon: Icon(
                            Icons.arrow_upward_rounded,
                            size: 22,
                            color: hasUploadingAttachments
                                ? AppColors.textMuted
                                : AppColors.infoCyan,
                          ),
                          style: IconButton.styleFrom(
                              backgroundColor: AppColors.surfaceHighlight,
                              shape: const CircleBorder()),
                          tooltip: 'Send prompt',
                          onPressed: hasUploadingAttachments ? null : onSend,
                        ),
                    ],
                  );
                },
              ),
            ],
          ),
          if (!compact)
            Padding(
              padding: const EdgeInsets.only(top: 4, left: 2, right: 2),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Flexible(
                    child: Text(
                      session.isHeadless
                          ? '💬 Headless turn-by-turn • OAuth Flat-rate'
                          : '🖥️ Tmux process • Interactive shell',
                      style: const TextStyle(
                          color: AppColors.textMuted, fontSize: 10),
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                  if (isWorking)
                    const Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        SizedBox(
                          width: 10,
                          height: 10,
                          child: CircularProgressIndicator(
                              strokeWidth: 1.5, color: AppColors.infoCyan),
                        ),
                        SizedBox(width: 4),
                        Text('Working...',
                            style: TextStyle(
                                color: AppColors.infoCyan, fontSize: 10)),
                      ],
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}

class ChatTurnListView extends StatelessWidget {
  final ScrollController scrollController;
  final List<TranscriptMessage> messages;
  final List<HeadlessEphemeralCardEntry> ephemeralCards;
  final TranscriptMessage? pendingUserMessage;
  final Session session;
  final bool isLoading;
  final String? errorMessage;
  final VoidCallback? onRetry;
  final void Function(int index, String content,
      {bool forceRefresh, bool forceFull})? onSpeak;
  final ValueChanged<int> onDismissCard;
  final ValueChanged<String> onAttachToPrompt;
  final bool showJumpToBottom;
  final VoidCallback? onJumpToBottom;

  const ChatTurnListView({
    super.key,
    required this.scrollController,
    required this.messages,
    required this.ephemeralCards,
    required this.pendingUserMessage,
    required this.session,
    this.isLoading = false,
    this.errorMessage,
    this.onRetry,
    required this.onSpeak,
    required this.onDismissCard,
    required this.onAttachToPrompt,
    this.showJumpToBottom = false,
    this.onJumpToBottom,
  });

  @override
  Widget build(BuildContext context) {
    if (isLoading && messages.isEmpty) {
      return const Center(
          child: CircularProgressIndicator(color: AppColors.infoCyan));
    }
    if (errorMessage != null && messages.isEmpty) {
      return Center(
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          Text(errorMessage!,
              textAlign: TextAlign.center,
              style: AppTypography.bodySmall
                  .copyWith(color: AppColors.statusCoral)),
          AppSpacing.gapH12,
          if (onRetry != null)
            ElevatedButton(onPressed: onRetry, child: const Text('Retry')),
        ]),
      );
    }
    final showPending = pendingUserMessage != null &&
        !messages.any(
            (m) => m.turnId != null && m.turnId == pendingUserMessage!.turnId);
    final count =
        messages.length + ephemeralCards.length + (showPending ? 1 : 0);
    final list = ListView.builder(
      controller: scrollController,
      padding:
          const EdgeInsets.symmetric(horizontal: AppSpacing.md, vertical: 12),
      itemCount: count,
      itemBuilder: (context, idx) {
        if (idx < messages.length) {
          return TranscriptTurnBubble(
            message: messages[idx],
            index: idx,
            session: session,
            onSpeak: onSpeak,
          );
        }
        final ephemIdx = idx - messages.length;
        if (ephemIdx < ephemeralCards.length) {
          return HeadlessCommandCardView(
            entry: ephemeralCards[ephemIdx],
            onDismiss: () => onDismissCard(ephemIdx),
            onAttachToPrompt: onAttachToPrompt,
          );
        }
        return TranscriptTurnBubble(
          message: pendingUserMessage!,
          index: messages.length,
          session: session,
          onSpeak: onSpeak,
        );
      },
    );
    // Keep ListView in a stable Stack slot so toggling the FAB never unmounts
    // the scrollable and resets its scroll offset to 0.
    return Stack(
      children: [
        list,
        if (showJumpToBottom && onJumpToBottom != null)
          Positioned(
            right: 16,
            bottom: 16,
            child: FloatingActionButton.small(
              backgroundColor: AppColors.surfaceHighlight,
              onPressed: onJumpToBottom,
              child: const Icon(Icons.keyboard_arrow_down_rounded,
                  color: AppColors.infoCyan),
            ),
          ),
      ],
    );
  }
}
