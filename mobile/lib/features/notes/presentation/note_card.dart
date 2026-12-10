import 'package:flutter/material.dart';

import '../../../core/models/note.dart';
import '../../../core/theme/app_colors.dart';

class NoteCard extends StatelessWidget {
  final Note note;
  final String? projectName;
  final bool disabled;
  final VoidCallback onTap;
  final VoidCallback onTogglePin;
  final ValueChanged<String> onToggleItem;

  const NoteCard({
    super.key,
    required this.note,
    this.projectName,
    required this.disabled,
    required this.onTap,
    required this.onTogglePin,
    required this.onToggleItem,
  });

  @override
  Widget build(BuildContext context) {
    final brightness = Theme.of(context).brightness;
    final bg = NoteColorTokens.cardBackground(note.color, brightness);
    final border = NoteColorTokens.cardBorder(note.color, brightness);
    final fgPrimary = NoteColorTokens.textPrimary(brightness);
    final fgSecondary = NoteColorTokens.textSecondary(brightness);
    final openItems = note.items.where((i) => !i.checked).toList();
    final doneCount = note.items.where((i) => i.checked).length;
    final projectLabel = (projectName ?? '').trim();

    return Material(
      color: bg,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: border),
      ),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(12),
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(
                    child: Text(
                      note.title.isNotEmpty
                          ? note.title
                          : (note.isChecklist ? 'Checklist' : 'Untitled note'),
                      maxLines: 3,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        color: fgPrimary,
                        fontSize: 14.5,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                  IconButton(
                    key: Key('note_pin_${note.id}'),
                    onPressed: disabled ? null : onTogglePin,
                    icon: Icon(
                      note.pinned ? Icons.push_pin : Icons.push_pin_outlined,
                      size: 18,
                      color: note.pinned
                          ? AppColors.infoCyan
                          : AppColors.textMuted,
                    ),
                    tooltip: note.pinned ? 'Unpin note' : 'Pin note',
                    constraints: const BoxConstraints(
                      minWidth: 32,
                      minHeight: 32,
                    ),
                    padding: EdgeInsets.zero,
                  ),
                ],
              ),
              const SizedBox(height: 6),
              if (note.isChecklist) ...[
                for (final item in openItems.take(6))
                  Padding(
                    padding: const EdgeInsets.only(bottom: 4),
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        SizedBox(
                          width: 22,
                          height: 22,
                          child: Checkbox(
                            key: Key('note_item_cb_${item.id}'),
                            value: item.checked,
                            onChanged:
                                disabled ? null : (_) => onToggleItem(item.id),
                            materialTapTargetSize:
                                MaterialTapTargetSize.shrinkWrap,
                            visualDensity: VisualDensity.compact,
                          ),
                        ),
                        const SizedBox(width: 6),
                        Expanded(
                          child: Text(
                            item.text,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(color: fgPrimary, fontSize: 13),
                          ),
                        ),
                      ],
                    ),
                  ),
                if (openItems.length > 6)
                  Text(
                    '+${openItems.length - 6} more items',
                    style: const TextStyle(
                      color: AppColors.textSecondary,
                      fontSize: 12,
                    ),
                  ),
                if (doneCount > 0) ...[
                  const Divider(height: 12, color: AppColors.outlineSubtle),
                  Text(
                    '✓ $doneCount completed',
                    style: const TextStyle(
                      color: AppColors.textSecondary,
                      fontSize: 12,
                    ),
                  ),
                ],
              ] else if (note.body.isNotEmpty) ...[
                Text(
                  note.body,
                  maxLines: 8,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    color: fgSecondary,
                    fontSize: 13,
                    height: 1.45,
                  ),
                ),
              ],
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    child: Row(
                      children: [
                        Text(
                          note.isChecklist ? 'Checklist' : 'Text',
                          style: const TextStyle(
                            color: AppColors.textMuted,
                            fontSize: 11,
                          ),
                        ),
                        if (projectLabel.isNotEmpty) ...[
                          const SizedBox(width: 6),
                          Flexible(
                            child: Container(
                              padding: const EdgeInsets.symmetric(
                                horizontal: 6,
                                vertical: 2,
                              ),
                              decoration: BoxDecoration(
                                color: AppColors.surfaceHighlight,
                                borderRadius: BorderRadius.circular(4),
                                border: Border.all(
                                  color: AppColors.outlineSubtle,
                                ),
                              ),
                              child: Text(
                                projectLabel,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: const TextStyle(
                                  color: AppColors.textSecondary,
                                  fontSize: 10.5,
                                  fontWeight: FontWeight.w600,
                                ),
                              ),
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  Text(
                    _relativeTime(note.updatedAt),
                    style: const TextStyle(
                      color: AppColors.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  String _relativeTime(DateTime dt) {
    final diff = DateTime.now().toUtc().difference(dt.toUtc());
    if (diff.inSeconds < 45) return 'just now';
    if (diff.inMinutes < 60) return '${diff.inMinutes}m ago';
    if (diff.inHours < 24) return '${diff.inHours}h ago';
    return '${diff.inDays}d ago';
  }
}
