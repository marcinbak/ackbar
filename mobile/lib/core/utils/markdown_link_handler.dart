import 'package:flutter/material.dart';

import '../models/headless_models.dart';
import '../services/external_url_launcher.dart';
import '../theme/app_colors.dart';

final RegExp _fileLineRefPattern =
    RegExp(r'^[^:/?#]+\.[A-Za-z0-9]+:\d+(?::\d+)?$');

bool _isFileUri(String value) => value.toLowerCase().startsWith('file:');

bool _hasControlChars(String value) {
  for (var i = 0; i < value.length; i++) {
    final code = value.codeUnitAt(i);
    if (code <= 0x1F || code == 0x7F) return true;
  }
  return false;
}

bool _isCopyableLocalReference(String trimmed) {
  if (trimmed.isEmpty || trimmed.length > 4096 || _hasControlChars(trimmed)) {
    return false;
  }
  if (_isFileUri(trimmed) || _fileLineRefPattern.hasMatch(trimmed)) {
    return true;
  }
  final colonIdx = trimmed.indexOf(':');
  if (colonIdx == -1) {
    return true;
  }
  // Treat a colon after `/`, `?`, or `#` as part of a relative path, query, or fragment.
  for (var i = 0; i < colonIdx; i++) {
    final ch = trimmed.codeUnitAt(i);
    if (ch == 0x2F || ch == 0x3F || ch == 0x23) {
      return true;
    }
  }
  return false;
}

void _showLinkSnackBar(
  ScaffoldMessengerState? messenger,
  String message, {
  Color backgroundColor = AppColors.surfaceHighlight,
}) {
  messenger?.showSnackBar(
    SnackBar(
      content: Text(message),
      backgroundColor: backgroundColor,
    ),
  );
}

Future<void> handleMarkdownLinkTap(
  BuildContext context,
  ExternalUrlLauncher launcher,
  String? href,
) async {
  // Capture before awaits so snackbars never read a deactivated context.
  final messenger = ScaffoldMessenger.maybeOf(context);
  final trimmed = href?.trim() ?? '';
  if (trimmed.isEmpty) return;

  if (isSafeWebUrl(trimmed)) {
    final outcome = await launcher.launchWebUrl(trimmed);
    switch (outcome) {
      case UrlLaunchOutcome.openedBrowser:
        break;
      case UrlLaunchOutcome.copiedFallback:
        _showLinkSnackBar(messenger, 'Link copied to clipboard');
      case UrlLaunchOutcome.rejectedUnsafe:
        _showLinkSnackBar(
          messenger,
          'Blocked unsafe link',
          backgroundColor: AppColors.statusCoral,
        );
    }
    return;
  }

  if (_isCopyableLocalReference(trimmed)) {
    await launcher.copyToClipboard(trimmed);
    _showLinkSnackBar(
      messenger,
      _isFileUri(trimmed)
          ? 'Copied file link to clipboard'
          : 'Copied link to clipboard',
    );
    return;
  }

  _showLinkSnackBar(
    messenger,
    'Blocked unsafe link',
    backgroundColor: AppColors.statusCoral,
  );
}
