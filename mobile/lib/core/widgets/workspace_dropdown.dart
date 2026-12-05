import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../providers/workspace_providers.dart';
import '../theme/app_colors.dart';
import '../theme/app_typography.dart';

class WorkspaceDropdown extends ConsumerWidget {
  const WorkspaceDropdown({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final workspaces = ref.watch(workspacesProvider);
    final active = ref.watch(activeWorkspaceProvider);
    if (workspaces.isEmpty || active == null) {
      return const SizedBox.shrink();
    }

    return Container(
      key: const Key('appbar_workspace_dropdown'),
      height: 30,
      padding: const EdgeInsets.symmetric(horizontal: 8),
      decoration: BoxDecoration(
        color: AppColors.surfaceHighlight,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: AppColors.outlineSubtle),
      ),
      child: DropdownButtonHideUnderline(
        child: DropdownButton<String>(
          value: active.id,
          isDense: true,
          dropdownColor: AppColors.surfaceHighlight,
          icon: const Icon(
            Icons.keyboard_arrow_down_rounded,
            size: 16,
            color: AppColors.textMuted,
          ),
          style: AppTypography.codeXs.copyWith(
            color: AppColors.textPrimary,
            fontWeight: FontWeight.w600,
          ),
          items: workspaces.map((ws) {
            return DropdownMenuItem<String>(
              value: ws.id,
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 120),
                child: Text(
                  ws.name,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            );
          }).toList(),
          onChanged: (nextId) {
            if (nextId != null && nextId != active.id) {
              ref
                  .read(activeWorkspaceIdProvider.notifier)
                  .setActiveWorkspaceId(nextId);
            }
          },
        ),
      ),
    );
  }
}
