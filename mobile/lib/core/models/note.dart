import 'dart:math';

import 'package:flutter/material.dart';

import '../theme/app_colors.dart';

class NoteChecklistItem {
  final String id;
  final String text;
  final bool checked;
  final int order;

  const NoteChecklistItem({
    required this.id,
    required this.text,
    this.checked = false,
    this.order = 0,
  });

  factory NoteChecklistItem.fromJson(Map<String, dynamic> json) {
    return NoteChecklistItem(
      id: (json['id'] as String?) ?? '',
      text: (json['text'] as String?) ?? '',
      checked: (json['checked'] as bool?) ?? false,
      order: (json['order'] as num?)?.toInt() ?? 0,
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'text': text,
        'checked': checked,
        'order': order,
      };

  NoteChecklistItem copyWith({
    String? id,
    String? text,
    bool? checked,
    int? order,
  }) {
    return NoteChecklistItem(
      id: id ?? this.id,
      text: text ?? this.text,
      checked: checked ?? this.checked,
      order: order ?? this.order,
    );
  }
}

class Note {
  final String id;
  final String title;
  final String kind; // 'text' | 'checklist'
  final String body;
  final List<NoteChecklistItem> items;
  final String color;
  final bool pinned;
  final bool archived;
  final String workspaceId;
  final String projectId;
  final DateTime createdAt;
  final DateTime updatedAt;
  final DateTime? deletedAt;

  const Note({
    required this.id,
    this.title = '',
    this.kind = 'text',
    this.body = '',
    this.items = const [],
    this.color = '',
    this.pinned = false,
    this.archived = false,
    this.workspaceId = '',
    this.projectId = '',
    required this.createdAt,
    required this.updatedAt,
    this.deletedAt,
  });

  bool get isChecklist => kind == 'checklist';

  factory Note.fromJson(Map<String, dynamic> json) {
    final rawItems = json['items'];
    final parsedItems = rawItems is List
        ? rawItems
            .whereType<Map<String, dynamic>>()
            .map(NoteChecklistItem.fromJson)
            .toList()
        : <NoteChecklistItem>[];

    final created = DateTime.tryParse((json['created_at'] as String?) ?? '') ??
        DateTime.now().toUtc();
    final updated =
        DateTime.tryParse((json['updated_at'] as String?) ?? '') ?? created;
    final deletedStr = json['deleted_at'] as String?;

    return Note(
      id: (json['id'] as String?) ?? '',
      title: (json['title'] as String?) ?? '',
      kind: (json['kind'] as String?) ?? 'text',
      body: (json['body'] as String?) ?? '',
      items: parsedItems,
      color: (json['color'] as String?) ?? '',
      pinned: (json['pinned'] as bool?) ?? false,
      archived: (json['archived'] as bool?) ?? false,
      workspaceId: (json['workspace_id'] as String?) ?? '',
      projectId: (json['project_id'] as String?) ?? '',
      createdAt: created,
      updatedAt: updated,
      deletedAt: deletedStr != null ? DateTime.tryParse(deletedStr) : null,
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'title': title,
        'kind': kind,
        'body': body,
        'items': items.map((e) => e.toJson()).toList(),
        'color': color,
        'pinned': pinned,
        'archived': archived,
        'workspace_id': workspaceId,
        'project_id': projectId,
        'created_at': createdAt.toUtc().toIso8601String(),
        'updated_at': updatedAt.toUtc().toIso8601String(),
      };

  Note copyWith({
    String? id,
    String? title,
    String? kind,
    String? body,
    List<NoteChecklistItem>? items,
    String? color,
    bool? pinned,
    bool? archived,
    String? workspaceId,
    String? projectId,
    DateTime? createdAt,
    DateTime? updatedAt,
  }) {
    return Note(
      id: id ?? this.id,
      title: title ?? this.title,
      kind: kind ?? this.kind,
      body: body ?? this.body,
      items: items ?? this.items,
      color: color ?? this.color,
      pinned: pinned ?? this.pinned,
      archived: archived ?? this.archived,
      workspaceId: workspaceId ?? this.workspaceId,
      projectId: projectId ?? this.projectId,
      createdAt: createdAt ?? this.createdAt,
      updatedAt: updatedAt ?? this.updatedAt,
      deletedAt: deletedAt,
    );
  }
}

/// Generates an RFC 4122 UUIDv4 string without external package dependencies.
String generateNoteUuid() {
  final rng = Random.secure();
  final bytes = List<int>.generate(16, (_) => rng.nextInt(256));
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  final hex = bytes.map((b) => b.toRadixString(16).padLeft(2, '0')).join();
  return '${hex.substring(0, 8)}-${hex.substring(8, 12)}-'
      '${hex.substring(12, 16)}-${hex.substring(16, 20)}-'
      '${hex.substring(20)}';
}

abstract final class NoteColorTokens {
  static const List<String> all = [
    '',
    'blue',
    'cyan',
    'green',
    'yellow',
    'orange',
    'red',
  ];

  static Color cardBackground(String colorKey, Brightness brightness) {
    final isLight = brightness == Brightness.light;
    switch (colorKey) {
      case 'blue':
        return isLight ? const Color(0xFFEBF2FE) : const Color(0xFF111D30);
      case 'cyan':
        return isLight ? const Color(0xFFE6F5FA) : const Color(0xFF0E222A);
      case 'green':
        return isLight ? const Color(0xFFE7F6EF) : const Color(0xFF0F241D);
      case 'yellow':
        return isLight ? const Color(0xFFFBF3DC) : const Color(0xFF251E0F);
      case 'orange':
        return isLight ? const Color(0xFFFCECE2) : const Color(0xFF26180F);
      case 'red':
        return isLight ? const Color(0xFFFDEAEA) : const Color(0xFF261216);
      default:
        return isLight ? Colors.white : AppColors.surface;
    }
  }

  static Color cardBorder(String colorKey, Brightness brightness) {
    final isLight = brightness == Brightness.light;
    switch (colorKey) {
      case 'blue':
        return isLight ? const Color(0xFFB8D0FA) : const Color(0xFF25487A);
      case 'cyan':
        return isLight ? const Color(0xFFA8D9EA) : const Color(0xFF1C5366);
      case 'green':
        return isLight ? const Color(0xFFA9DEC6) : const Color(0xFF1D5743);
      case 'yellow':
        return isLight ? const Color(0xFFE5CB85) : const Color(0xFF664D19);
      case 'orange':
        return isLight ? const Color(0xFFEBBBA0) : const Color(0xFF6E3A1A);
      case 'red':
        return isLight ? const Color(0xFFEDB2B2) : const Color(0xFF6E2330);
      default:
        return isLight ? const Color(0xFFD6D1C4) : AppColors.outlineSubtle;
    }
  }

  static Color textPrimary(Brightness brightness) {
    return brightness == Brightness.light
        ? const Color(0xFF16181A)
        : AppColors.textPrimary;
  }

  static Color textSecondary(Brightness brightness) {
    return brightness == Brightness.light
        ? const Color(0xFF5C6370)
        : AppColors.textSecondary;
  }

  static Color swatchColor(String colorKey) {
    switch (colorKey) {
      case 'blue':
        return const Color(0xFF3B82F6);
      case 'cyan':
        return AppColors.infoCyan;
      case 'green':
        return AppColors.statusEmerald;
      case 'yellow':
        return AppColors.statusAmber;
      case 'orange':
        return const Color(0xFFF97316);
      case 'red':
        return AppColors.statusCoral;
      default:
        return AppColors.surface;
    }
  }
}
