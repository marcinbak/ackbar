import 'package:flutter/material.dart';
import 'package:flutter_markdown/flutter_markdown.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../../core/models/session.dart';
import '../../../../core/providers/fleet_providers.dart';
import '../../../../core/services/external_url_launcher.dart';
import '../../../../core/theme/app_colors.dart';
import '../../../../core/theme/app_spacing.dart';
import '../../../../core/theme/app_typography.dart';
import '../../../../core/utils/markdown_link_handler.dart';

class HeadlessQuestionCard extends ConsumerStatefulWidget {
  final Session session;
  final Blocked blocked;
  final VoidCallback? onResolved;
  final VoidCallback? onDismissedIdle;

  const HeadlessQuestionCard({
    super.key,
    required this.session,
    required this.blocked,
    this.onResolved,
    this.onDismissedIdle,
  });

  @override
  ConsumerState<HeadlessQuestionCard> createState() =>
      _HeadlessQuestionCardState();
}

class _HeadlessQuestionCardState extends ConsumerState<HeadlessQuestionCard> {
  final Map<int, Set<int>> _selectedIndices = {};
  final Map<int, bool> _otherSelected = {};
  final Map<int, TextEditingController> _customControllers = {};
  final TextEditingController _feedbackController = TextEditingController();

  bool _showApprovalFeedback = false;
  bool _isBusy = false;
  bool _answered = false;
  bool _dismissed = false;
  String? _errorMessage;

  List<BlockedQuestion> get _questions {
    if (widget.blocked.questions.isNotEmpty) {
      return widget.blocked.questions;
    }
    final prompt = (widget.blocked.question?.trim().isNotEmpty ?? false)
        ? widget.blocked.question!.trim()
        : (widget.blocked.reason.trim().isNotEmpty
            ? widget.blocked.reason.trim()
            : 'Input required');
    return [
      BlockedQuestion(
        question: prompt,
        options: widget.blocked.options,
      ),
    ];
  }

  @override
  void initState() {
    super.initState();
    _initQuestionSelections();
  }

  @override
  void didUpdateWidget(covariant HeadlessQuestionCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.session.id != widget.session.id ||
        oldWidget.blocked.kind != widget.blocked.kind ||
        oldWidget.blocked.requestId != widget.blocked.requestId ||
        oldWidget.blocked.command != widget.blocked.command ||
        oldWidget.blocked.question != widget.blocked.question ||
        oldWidget.blocked.since != widget.blocked.since ||
        oldWidget.blocked.resetAt != widget.blocked.resetAt ||
        oldWidget.blocked.options.length != widget.blocked.options.length ||
        oldWidget.blocked.questions.length != widget.blocked.questions.length) {
      _disposeCustomControllers();
      _selectedIndices.clear();
      _otherSelected.clear();
      _feedbackController.clear();
      _showApprovalFeedback = false;
      _isBusy = false;
      _answered = false;
      _dismissed = false;
      _errorMessage = null;
      _initQuestionSelections();
    }
  }

  void _initQuestionSelections() {
    final questions = _questions;
    for (var i = 0; i < questions.length; i++) {
      final q = questions[i];
      _customControllers[i] = TextEditingController()
        ..addListener(() {
          if (mounted) setState(() {});
        });
      if (!q.multiSelect && q.options.isNotEmpty) {
        _selectedIndices[i] = {0};
      } else {
        _selectedIndices[i] = {};
      }
      _otherSelected[i] = false;
    }
  }

  void _disposeCustomControllers() {
    for (final ctrl in _customControllers.values) {
      ctrl.dispose();
    }
    _customControllers.clear();
  }

  @override
  void dispose() {
    _disposeCustomControllers();
    _feedbackController.dispose();
    super.dispose();
  }

  String _questionAnswerFor(int qIdx, BlockedQuestion q) {
    final parts = <String>[];
    final selected = (_selectedIndices[qIdx] ?? const <int>{}).toList()..sort();
    for (final oIdx in selected) {
      if (oIdx >= 0 && oIdx < q.options.length) {
        parts.add(q.options[oIdx]);
      }
    }
    final customText = _customControllers[qIdx]?.text.trim() ?? '';
    if ((_otherSelected[qIdx] == true || q.options.isEmpty) &&
        customText.isNotEmpty) {
      parts.add(customText);
    }
    return parts.join(', ');
  }

  bool get _canSubmitQuestions {
    final questions = _questions;
    for (var i = 0; i < questions.length; i++) {
      if (_questionAnswerFor(i, questions[i]).isEmpty) {
        return false;
      }
    }
    return questions.isNotEmpty;
  }

  Future<void> _submitResponse({
    required String action,
    required String value,
    required String summary,
  }) async {
    if (_isBusy || _answered) return;
    final messenger = ScaffoldMessenger.maybeOf(context);
    final onResolved = widget.onResolved;
    final onDismissedIdle = widget.onDismissedIdle;
    final submittedSessionId = widget.session.id;
    final submittedKind = widget.blocked.kind;
    final submittedRequestId = widget.blocked.requestId;
    final submittedSince = widget.blocked.since;
    final submittedQuestion = widget.blocked.question;
    final submittedCommand = widget.blocked.command;
    setState(() {
      _isBusy = true;
      _errorMessage = null;
    });

    final res = await ref
        .read(fleetSessionsProvider.notifier)
        .respondToSessionWithResult(
          sessionId: widget.session.id,
          session: widget.session,
          action: action,
          value: value,
          answerSummary: summary,
          requestId: submittedRequestId,
          optimistic: false,
        );
    final stillSameBlock = mounted &&
        widget.session.id == submittedSessionId &&
        widget.blocked.kind == submittedKind &&
        widget.blocked.requestId == submittedRequestId &&
        widget.blocked.since == submittedSince &&
        widget.blocked.question == submittedQuestion &&
        widget.blocked.command == submittedCommand;
    if (res.ok) {
      if (!stillSameBlock) return;
      setState(() {
        _isBusy = false;
        _answered = true;
        _dismissed = action == 'dismiss';
      });
      if (res.isDismissedIdle && onDismissedIdle != null) {
        onDismissedIdle();
      } else {
        onResolved?.call();
      }
      return;
    }

    if (mounted && !stillSameBlock) return;
    if (stillSameBlock) {
      setState(() {
        _isBusy = false;
        _errorMessage = 'Failed to submit response';
      });
    }
    messenger?.showSnackBar(
      const SnackBar(
        content: Text('Failed to submit response'),
        backgroundColor: AppColors.statusCoral,
      ),
    );
  }

  void _toggleOption(int qIdx, int oIdx, BlockedQuestion q) {
    if (_isBusy || _answered) return;
    setState(() {
      final cur = _selectedIndices.putIfAbsent(qIdx, () => {});
      if (q.multiSelect) {
        if (cur.contains(oIdx)) {
          cur.remove(oIdx);
        } else {
          cur.add(oIdx);
        }
      } else {
        cur
          ..clear()
          ..add(oIdx);
        _otherSelected[qIdx] = false;
      }
    });
  }

  void _toggleOther(int qIdx, BlockedQuestion q) {
    if (_isBusy || _answered) return;
    setState(() {
      final next = !(_otherSelected[qIdx] ?? false);
      _otherSelected[qIdx] = next;
      if (!q.multiSelect && next) {
        _selectedIndices[qIdx]?.clear();
      }
    });
  }

  String _headerTitle() {
    switch (widget.blocked.kind) {
      case BlockKind.approval:
        return widget.blocked.question?.trim().isNotEmpty == true
            ? widget.blocked.question!.trim()
            : 'Approve Implementation Plan?';
      case BlockKind.permission:
        return widget.blocked.toolName?.trim().isNotEmpty == true
            ? 'Permission: ${widget.blocked.toolName!.trim()}'
            : 'Permission Required';
      case BlockKind.rateLimit:
        return 'Rate Limit Reached';
      case BlockKind.question:
      case BlockKind.auth:
      case BlockKind.unknown:
        final rawTitle = widget.blocked.question?.trim() ?? '';
        final questions = _questions;
        final firstPrompt =
            questions.isNotEmpty ? questions.first.question.trim() : '';
        if (rawTitle.isNotEmpty && rawTitle != firstPrompt) {
          return rawTitle;
        }
        return questions.length > 1
            ? '${questions.length} Questions'
            : 'Input Required';
    }
  }

  IconData _headerIcon() {
    switch (widget.blocked.kind) {
      case BlockKind.approval:
        return Icons.fact_check_outlined;
      case BlockKind.permission:
        return Icons.shield_outlined;
      case BlockKind.rateLimit:
        return Icons.hourglass_top_rounded;
      case BlockKind.question:
      case BlockKind.auth:
      case BlockKind.unknown:
        return Icons.help_outline_rounded;
    }
  }

  Color _accentColor() {
    switch (widget.blocked.kind) {
      case BlockKind.approval:
        return AppColors.statusEmerald;
      case BlockKind.permission:
        return AppColors.statusAmber;
      case BlockKind.rateLimit:
        return AppColors.statusCoral;
      case BlockKind.question:
      case BlockKind.auth:
      case BlockKind.unknown:
        return AppColors.infoCyan;
    }
  }

  Widget _buildQuestionBody() {
    final questions = _questions;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (var qIdx = 0; qIdx < questions.length; qIdx++) ...[
          if (qIdx > 0) AppSpacing.gapH12,
          _buildSingleQuestion(qIdx, questions[qIdx]),
        ],
        AppSpacing.gapH12,
        Row(
          children: [
            Expanded(
              child: FilledButton.icon(
                key: const ValueKey('headless_question_submit_btn'),
                onPressed: (_isBusy || _answered || !_canSubmitQuestions)
                    ? null
                    : () {
                        final answers = <String>[];
                        for (var i = 0; i < questions.length; i++) {
                          answers.add(_questionAnswerFor(i, questions[i]));
                        }
                        final combined = answers.join('; ');
                        _submitResponse(
                          action: 'answer',
                          value: combined,
                          summary: 'Answered: $combined',
                        );
                      },
                style: FilledButton.styleFrom(
                  backgroundColor: AppColors.infoCyan,
                  foregroundColor: AppColors.terminalBlack,
                  padding:
                      const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                ),
                icon: _isBusy
                    ? const SizedBox(
                        width: 14,
                        height: 14,
                        child: CircularProgressIndicator(
                          strokeWidth: 2,
                          color: AppColors.terminalBlack,
                        ),
                      )
                    : const Icon(Icons.send_rounded, size: 16),
                label: Text(
                  (_answered && !_dismissed) ? 'Submitted' : 'Submit Answer',
                ),
              ),
            ),
            AppSpacing.gapW8,
            Expanded(
              child: OutlinedButton.icon(
                key: const ValueKey('headless_question_dismiss_btn'),
                onPressed: (_isBusy || _answered)
                    ? null
                    : () => _submitResponse(
                          action: 'dismiss',
                          value: '',
                          summary: 'Dismissed question',
                        ),
                style: OutlinedButton.styleFrom(
                  foregroundColor: AppColors.textSecondary,
                  side: const BorderSide(color: AppColors.outlineSubtle),
                  padding:
                      const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                ),
                icon: const Icon(Icons.close_rounded, size: 16),
                label: Text(_dismissed ? 'Dismissed' : 'Dismiss'),
              ),
            ),
          ],
        ),
      ],
    );
  }

  MarkdownStyleSheet _buildQuestionMarkdownStyleSheet(BuildContext context) {
    final base = AppTypography.bodyMedium.copyWith(
      color: AppColors.textPrimary,
      height: 1.45,
    );
    return MarkdownStyleSheet.fromTheme(Theme.of(context)).copyWith(
      p: base,
      pPadding: EdgeInsets.zero,
      strong: base.copyWith(
        color: Colors.white,
        fontWeight: FontWeight.w700,
      ),
      em: base.copyWith(
        fontStyle: FontStyle.italic,
      ),
      del: base.copyWith(
        color: AppColors.textSecondary,
        decoration: TextDecoration.lineThrough,
      ),
      a: base.copyWith(
        color: AppColors.infoCyan,
        decoration: TextDecoration.underline,
      ),
      code: AppTypography.codeXs.copyWith(
        color: AppColors.infoCyan,
        backgroundColor: AppColors.surface,
        fontSize: 12,
      ),
      codeblockPadding: const EdgeInsets.all(8),
      codeblockDecoration: BoxDecoration(
        color: AppColors.terminalBlack,
        borderRadius: AppSpacing.roundedSm,
        border: Border.all(
          color: AppColors.outlineSubtle,
          width: 0.8,
        ),
      ),
      h1: AppTypography.titleLarge.copyWith(
        color: AppColors.textPrimary,
      ),
      h2: AppTypography.titleMedium.copyWith(
        color: AppColors.textPrimary,
      ),
      h3: AppTypography.titleSmall.copyWith(
        color: AppColors.textPrimary,
      ),
      blockquote: AppTypography.bodySmall.copyWith(
        color: AppColors.textSecondary,
      ),
      blockquotePadding:
          const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
      blockquoteDecoration: BoxDecoration(
        border: const Border(
          left: BorderSide(color: AppColors.infoCyan, width: 3),
        ),
        color: AppColors.surfaceHighlight.withValues(alpha: 0.3),
      ),
      listBullet: base.copyWith(
        color: AppColors.infoCyan,
      ),
      tableHead: base.copyWith(
        color: Colors.white,
        fontSize: 12.5,
        fontWeight: FontWeight.w700,
      ),
      tableBody: base.copyWith(
        fontSize: 12.5,
        height: 1.35,
      ),
      tableBorder: TableBorder.all(
        color: AppColors.outlineSubtle,
        width: 0.8,
      ),
      tableCellsPadding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
      tableCellsDecoration: BoxDecoration(
        color: AppColors.surfaceHighlight.withValues(alpha: 0.2),
      ),
      blockSpacing: 6,
    );
  }

  Widget _buildSingleQuestion(int qIdx, BlockedQuestion q) {
    final selected = _selectedIndices[qIdx] ?? const <int>{};
    final isOther = _otherSelected[qIdx] == true;
    final showCustomInput = q.options.isEmpty || isOther;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (q.header != null && q.header!.trim().isNotEmpty) ...[
          Container(
            padding: AppSpacing.paddingBadge,
            decoration: BoxDecoration(
              color: AppColors.infoCyan.withValues(alpha: 0.14),
              borderRadius: AppSpacing.roundedSm,
              border:
                  Border.all(color: AppColors.infoCyan.withValues(alpha: 0.35)),
            ),
            child: Text(
              q.header!.trim().toUpperCase(),
              style: AppTypography.codeXs.copyWith(color: AppColors.infoCyan),
            ),
          ),
          AppSpacing.gapH6,
        ],
        if (q.question.trim().isNotEmpty) ...[
          // Avoid flutter_markdown 0.6.23 onSelectionChanged! crash and gesture conflicts on link-only table cells.
          SelectionArea(
            child: MarkdownBody(
              data: q.question,
              selectable: false,
              softLineBreak: true,
              styleSheet: _buildQuestionMarkdownStyleSheet(context),
              onTapLink: (_, href, __) => handleMarkdownLinkTap(
                context,
                ref.read(externalUrlLauncherProvider),
                href,
              ),
            ),
          ),
          AppSpacing.gapH8,
        ],
        for (var oIdx = 0; oIdx < q.options.length; oIdx++) ...[
          _buildOptionTile(
            tileKey: ValueKey('headless_question_option_${qIdx}_$oIdx'),
            label: q.options[oIdx],
            selected: selected.contains(oIdx),
            multiSelect: q.multiSelect,
            onTap: () => _toggleOption(qIdx, oIdx, q),
          ),
          AppSpacing.gapH6,
        ],
        if (q.options.isNotEmpty) ...[
          _buildOptionTile(
            tileKey: ValueKey('headless_question_other_option_$qIdx'),
            label: 'Other',
            selected: isOther,
            multiSelect: q.multiSelect,
            onTap: () => _toggleOther(qIdx, q),
          ),
        ],
        if (showCustomInput) ...[
          AppSpacing.gapH8,
          TextField(
            key: ValueKey('headless_question_custom_input_$qIdx'),
            controller: _customControllers[qIdx],
            enabled: !_isBusy && !_answered,
            style:
                AppTypography.bodySmall.copyWith(color: AppColors.textPrimary),
            decoration: InputDecoration(
              hintText: 'Type custom answer...',
              hintStyle:
                  AppTypography.bodySmall.copyWith(color: AppColors.textMuted),
              isDense: true,
              contentPadding:
                  const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
              filled: true,
              fillColor: AppColors.terminalBlack,
              border: OutlineInputBorder(
                borderRadius: AppSpacing.roundedMd,
                borderSide: const BorderSide(color: AppColors.outlineSubtle),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: AppSpacing.roundedMd,
                borderSide: const BorderSide(color: AppColors.outlineSubtle),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: AppSpacing.roundedMd,
                borderSide: const BorderSide(color: AppColors.infoCyan),
              ),
            ),
          ),
        ],
      ],
    );
  }

  Widget _buildOptionTile({
    required Key tileKey,
    required String label,
    required bool selected,
    required bool multiSelect,
    required VoidCallback onTap,
  }) {
    final icon = multiSelect
        ? (selected
            ? Icons.check_box_rounded
            : Icons.check_box_outline_blank_rounded)
        : (selected
            ? Icons.radio_button_checked_rounded
            : Icons.radio_button_unchecked_rounded);
    return InkWell(
      key: tileKey,
      borderRadius: AppSpacing.roundedMd,
      onTap: (_isBusy || _answered) ? null : onTap,
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
        decoration: BoxDecoration(
          color: selected
              ? AppColors.infoCyan.withValues(alpha: 0.14)
              : AppColors.background,
          borderRadius: AppSpacing.roundedMd,
          border: Border.all(
            color: selected ? AppColors.infoCyan : AppColors.outlineSubtle,
          ),
        ),
        child: Row(
          children: [
            Icon(
              icon,
              size: 18,
              color: selected ? AppColors.infoCyan : AppColors.textMuted,
            ),
            AppSpacing.gapW8,
            Expanded(
              child: Text(
                label,
                style: AppTypography.bodySmall.copyWith(
                  color: selected
                      ? AppColors.textPrimary
                      : AppColors.textSecondary,
                  fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildApprovalBody() {
    final plan = widget.blocked.reason.trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (plan.isNotEmpty) ...[
          Container(
            width: double.infinity,
            constraints: const BoxConstraints(maxHeight: 160),
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: AppColors.terminalBlack,
              borderRadius: AppSpacing.roundedMd,
              border: Border.all(color: AppColors.outlineSubtle),
            ),
            child: SingleChildScrollView(
              child: Text(
                plan,
                style: AppTypography.codeSm
                    .copyWith(color: AppColors.textSecondary),
              ),
            ),
          ),
          AppSpacing.gapH12,
        ],
        Row(
          children: [
            Expanded(
              child: FilledButton.icon(
                key: const ValueKey('headless_approval_approve_btn'),
                onPressed: (_isBusy || _answered)
                    ? null
                    : () => _submitResponse(
                          action: 'approve',
                          value: 'Approve Plan',
                          summary: 'Approved plan',
                        ),
                style: FilledButton.styleFrom(
                  backgroundColor: AppColors.statusEmerald,
                  foregroundColor: AppColors.terminalBlack,
                ),
                icon: const Icon(Icons.check_rounded, size: 16),
                label: const Text('Approve'),
              ),
            ),
            AppSpacing.gapW8,
            Expanded(
              child: OutlinedButton.icon(
                key: const ValueKey('headless_approval_reject_btn'),
                onPressed: (_isBusy || _answered)
                    ? null
                    : () => setState(
                        () => _showApprovalFeedback = !_showApprovalFeedback),
                style: OutlinedButton.styleFrom(
                  foregroundColor: AppColors.statusCoral,
                  side: const BorderSide(color: AppColors.statusCoral),
                ),
                icon: const Icon(Icons.edit_note_rounded, size: 16),
                label: const Text('Reject'),
              ),
            ),
          ],
        ),
        if (_showApprovalFeedback) ...[
          AppSpacing.gapH8,
          TextField(
            key: const ValueKey('headless_approval_feedback_input'),
            controller: _feedbackController,
            maxLines: 2,
            enabled: !_isBusy && !_answered,
            style:
                AppTypography.bodySmall.copyWith(color: AppColors.textPrimary),
            decoration: InputDecoration(
              hintText: 'Describe changes to request...',
              hintStyle:
                  AppTypography.bodySmall.copyWith(color: AppColors.textMuted),
              isDense: true,
              contentPadding: const EdgeInsets.all(8),
              filled: true,
              fillColor: AppColors.terminalBlack,
              border: OutlineInputBorder(
                borderRadius: AppSpacing.roundedMd,
                borderSide: const BorderSide(color: AppColors.outlineSubtle),
              ),
            ),
          ),
          AppSpacing.gapH8,
          SizedBox(
            width: double.infinity,
            child: FilledButton(
              key: const ValueKey('headless_approval_submit_feedback_btn'),
              onPressed: (_isBusy || _answered)
                  ? null
                  : () {
                      final feedback = _feedbackController.text.trim();
                      final msg = feedback.isNotEmpty
                          ? feedback
                          : 'Plan rejected by user';
                      _submitResponse(
                        action: 'reject',
                        value: msg,
                        summary: 'Rejected plan: $msg',
                      );
                    },
              style: FilledButton.styleFrom(
                backgroundColor: AppColors.statusCoral,
                foregroundColor: AppColors.textPrimary,
              ),
              child: const Text('Send Feedback'),
            ),
          ),
        ],
      ],
    );
  }

  Widget _buildPermissionBody() {
    final cmd = widget.blocked.command?.trim() ?? '';
    final detail = widget.blocked.reason.trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (cmd.isNotEmpty) ...[
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(8),
            decoration: BoxDecoration(
              color: AppColors.terminalBlack,
              borderRadius: AppSpacing.roundedMd,
              border: Border.all(color: AppColors.outlineSubtle),
            ),
            child: Text(
              cmd,
              style:
                  AppTypography.codeSm.copyWith(color: AppColors.statusAmber),
            ),
          ),
          AppSpacing.gapH8,
        ] else if (detail.isNotEmpty) ...[
          Text(
            detail,
            style: AppTypography.bodySmall
                .copyWith(color: AppColors.textSecondary),
          ),
          AppSpacing.gapH8,
        ],
        Row(
          children: [
            Expanded(
              child: FilledButton.icon(
                key: const ValueKey('headless_permission_allow_btn'),
                onPressed: (_isBusy || _answered)
                    ? null
                    : () => _submitResponse(
                          action: 'allow',
                          value: 'Allow',
                          summary: 'Allowed permission',
                        ),
                style: FilledButton.styleFrom(
                  backgroundColor: AppColors.statusEmerald,
                  foregroundColor: AppColors.terminalBlack,
                ),
                icon: const Icon(Icons.check_circle_outline_rounded, size: 16),
                label: const Text('Allow'),
              ),
            ),
            AppSpacing.gapW8,
            Expanded(
              child: OutlinedButton.icon(
                key: const ValueKey('headless_permission_deny_btn'),
                onPressed: (_isBusy || _answered)
                    ? null
                    : () => _submitResponse(
                          action: 'deny',
                          value: 'Deny',
                          summary: 'Denied permission',
                        ),
                style: OutlinedButton.styleFrom(
                  foregroundColor: AppColors.statusCoral,
                  side: const BorderSide(color: AppColors.statusCoral),
                ),
                icon: const Icon(Icons.block_rounded, size: 16),
                label: const Text('Deny'),
              ),
            ),
          ],
        ),
      ],
    );
  }

  Widget _buildRateLimitBody() {
    final reset = widget.blocked.resetAt;
    final resetLabel = reset != null
        ? TimeOfDay.fromDateTime(reset.toLocal()).format(context)
        : '';
    final options = widget.blocked.options;
    final isScheduled = options.isEmpty && resetLabel.isNotEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (widget.blocked.reason.trim().isNotEmpty) ...[
          Text(
            widget.blocked.reason.trim(),
            style: AppTypography.bodySmall
                .copyWith(color: AppColors.textSecondary),
          ),
          AppSpacing.gapH8,
        ],
        if (isScheduled || _answered)
          Container(
            key: const ValueKey('headless_rate_limit_scheduled_badge'),
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            decoration: BoxDecoration(
              color: AppColors.infoCyan.withValues(alpha: 0.14),
              borderRadius: AppSpacing.roundedSm,
              border:
                  Border.all(color: AppColors.infoCyan.withValues(alpha: 0.4)),
            ),
            child: Text(
              resetLabel.isNotEmpty
                  ? 'Auto-Resume scheduled at $resetLabel'
                  : 'Auto-Resume scheduled',
              style:
                  AppTypography.bodySmall.copyWith(color: AppColors.infoCyan),
            ),
          )
        else
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              for (var i = 0; i < options.length; i++)
                OutlinedButton(
                  key: ValueKey('headless_rate_limit_option_$i'),
                  onPressed: _isBusy
                      ? null
                      : () => _submitResponse(
                            action: 'resume',
                            value: options[i],
                            summary: options[i],
                          ),
                  style: OutlinedButton.styleFrom(
                    foregroundColor: AppColors.textPrimary,
                    side: const BorderSide(color: AppColors.outlineSubtle),
                  ),
                  child: Text(options[i]),
                ),
              if (options.isEmpty)
                OutlinedButton(
                  key: const ValueKey('headless_rate_limit_resume_1h_btn'),
                  onPressed: _isBusy
                      ? null
                      : () => _submitResponse(
                            action: 'resume',
                            value: 'Resume in 1h',
                            summary: 'Scheduled resume in 1h',
                          ),
                  style: OutlinedButton.styleFrom(
                    foregroundColor: AppColors.textPrimary,
                    side: const BorderSide(color: AppColors.outlineSubtle),
                  ),
                  child: const Text('Resume in 1h'),
                ),
            ],
          ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final accent = _accentColor();
    final maxCardHeight =
        (MediaQuery.sizeOf(context).height * 0.42).clamp(220.0, 360.0);

    Widget body;
    switch (widget.blocked.kind) {
      case BlockKind.approval:
        body = _buildApprovalBody();
      case BlockKind.permission:
        body = _buildPermissionBody();
      case BlockKind.rateLimit:
        body = _buildRateLimitBody();
      case BlockKind.question:
      case BlockKind.auth:
      case BlockKind.unknown:
        body = _buildQuestionBody();
    }

    return Container(
      key: const ValueKey('headless_question_card'),
      margin: const EdgeInsets.symmetric(
          horizontal: AppSpacing.md, vertical: AppSpacing.sm),
      padding: AppSpacing.paddingCardDense,
      constraints: BoxConstraints(maxHeight: maxCardHeight),
      decoration: BoxDecoration(
        color: AppColors.surfaceHighlight.withValues(alpha: 0.9),
        borderRadius: AppSpacing.roundedLg,
        border: Border.all(color: accent.withValues(alpha: 0.55)),
      ),
      child: SingleChildScrollView(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              children: [
                Icon(_headerIcon(), size: 18, color: accent),
                AppSpacing.gapW8,
                Expanded(
                  child: Text(
                    _headerTitle(),
                    style: AppTypography.titleSmall.copyWith(
                      color: AppColors.textPrimary,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
              ],
            ),
            if (_errorMessage != null) ...[
              AppSpacing.gapH6,
              Text(
                _errorMessage!,
                style:
                    AppTypography.codeXs.copyWith(color: AppColors.statusCoral),
              ),
            ],
            AppSpacing.gapH12,
            body,
          ],
        ),
      ),
    );
  }
}
