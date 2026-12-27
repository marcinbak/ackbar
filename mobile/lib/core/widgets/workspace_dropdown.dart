import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../providers/workspace_providers.dart';
import '../theme/app_colors.dart';
import '../theme/app_typography.dart';

class WorkspaceDropdown extends ConsumerWidget {
  final double maxWidth;

  const WorkspaceDropdown({super.key, this.maxWidth = 120});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final workspaces = ref.watch(workspacesProvider);
    final active = ref.watch(activeWorkspaceProvider);
    if (workspaces.isEmpty || active == null) {
      return const SizedBox.shrink();
    }

    return LayoutBuilder(
      builder: (context, constraints) {
        if (constraints.hasBoundedWidth && constraints.maxWidth < 36) {
          return const SizedBox.shrink();
        }
        final upperLimit = maxWidth < 0 ? 0.0 : maxWidth;
        final menuMaxWidth = upperLimit < 200.0 ? 200.0 : upperLimit;
        final double textMaxWidth;
        if (!constraints.hasBoundedWidth) {
          textMaxWidth = upperLimit;
        } else if (constraints.maxWidth < 60) {
          textMaxWidth = (constraints.maxWidth - 36).clamp(0.0, upperLimit);
        } else {
          final lowerLimit = upperLimit < 24.0 ? upperLimit : 24.0;
          textMaxWidth =
              (constraints.maxWidth - 36).clamp(lowerLimit, upperLimit);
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
              selectedItemBuilder: (context) {
                return workspaces.map((ws) {
                  return Align(
                    alignment: AlignmentDirectional.centerStart,
                    widthFactor: 1.0,
                    child: ConstrainedBox(
                      constraints: BoxConstraints(maxWidth: textMaxWidth),
                      child: Text(
                        ws.name,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  );
                }).toList();
              },
              items: workspaces.map((ws) {
                return DropdownMenuItem<String>(
                  value: ws.id,
                  child: ConstrainedBox(
                    constraints: BoxConstraints(maxWidth: menuMaxWidth),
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
      },
    );
  }
}
