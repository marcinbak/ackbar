import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/models/note.dart';
import '../../../core/models/workspace.dart';
import '../../../core/providers/workspace_providers.dart';
import '../../../core/theme/app_colors.dart';
import '../../../core/theme/app_typography.dart';

class NoteEditorResult {
  final Note? savedNote;
  final bool deleted;

  const NoteEditorResult({this.savedNote, this.deleted = false});
}

class NoteEditorScreen extends ConsumerStatefulWidget {
  final Note initialNote;
  final bool isNew;
  final bool readOnly;

  const NoteEditorScreen({
    super.key,
    required this.initialNote,
    this.isNew = false,
    this.readOnly = false,
  });

  @override
  ConsumerState<NoteEditorScreen> createState() => _NoteEditorScreenState();
}

class _NoteEditorScreenState extends ConsumerState<NoteEditorScreen> {
  late TextEditingController _titleController;
  late TextEditingController _bodyController;
  late String _kind;
  late String _color;
  late bool _pinned;
  late bool _archived;
  late String _workspaceId;
  late String _projectId;
  late List<NoteChecklistItem> _items;
  bool _showCompleted = false;

  @override
  void initState() {
    super.initState();
    final n = widget.initialNote;
    _titleController = TextEditingController(text: n.title);
    _bodyController = TextEditingController(text: n.body);
    _kind = n.kind;
    _color = n.color;
    _pinned = n.pinned;
    _archived = n.archived;
    _workspaceId = n.workspaceId;
    _projectId = n.projectId;
    _items = List<NoteChecklistItem>.from(n.items);
  }

  @override
  void dispose() {
    _titleController.dispose();
    _bodyController.dispose();
    super.dispose();
  }

  void _toggleKind() {
    setState(() {
      if (_kind == 'text') {
        final lines = _bodyController.text
            .split('\n')
            .map((e) => e.trim())
            .where((e) => e.isNotEmpty)
            .toList();
        _items = [
          for (var i = 0; i < lines.length; i++)
            NoteChecklistItem(
              id: generateNoteUuid(),
              text: lines[i],
              checked: false,
              order: i,
            ),
        ];
        if (_items.isEmpty) {
          _items.add(
            NoteChecklistItem(id: generateNoteUuid(), text: '', order: 0),
          );
        }
        _kind = 'checklist';
      } else {
        _bodyController.text = _items
            .map((i) => i.text.trim())
            .where((t) => t.isNotEmpty)
            .join('\n');
        _items = [];
        _kind = 'text';
      }
    });
  }

  void _saveAndPop({bool? overrideArchived}) {
    final title = _titleController.text.trim();
    final body = _bodyController.text;
    final cleanItems = _items
        .where((i) => i.text.trim().isNotEmpty)
        .toList()
        .asMap()
        .entries
        .map((e) => e.value.copyWith(text: e.value.text.trim(), order: e.key))
        .toList();

    if (widget.isNew &&
        title.isEmpty &&
        ((_kind == 'text' && body.trim().isEmpty) ||
            (_kind == 'checklist' && cleanItems.isEmpty))) {
      Navigator.of(context).pop(const NoteEditorResult());
      return;
    }

    final workspaces = ref.read(workspacesProvider);
    final selectedWorkspace = workspaces
        .cast<Workspace?>()
        .firstWhere((w) => w?.id == _workspaceId, orElse: () => null);
    final effectiveProjectId = selectedWorkspace == null
        ? _projectId
        : (selectedWorkspace.projects.any((p) => p.id == _projectId)
            ? _projectId
            : '');

    final result = widget.initialNote.copyWith(
      title: title,
      kind: _kind,
      body: _kind == 'text' ? body : '',
      items: _kind == 'checklist' ? cleanItems : const [],
      color: _color,
      pinned: _pinned,
      archived: overrideArchived ?? _archived,
      workspaceId: _workspaceId,
      projectId: effectiveProjectId,
      updatedAt: DateTime.now().toUtc(),
    );
    Navigator.of(context).pop(NoteEditorResult(savedNote: result));
  }

  @override
  Widget build(BuildContext context) {
    final brightness = Theme.of(context).brightness;
    final bg = NoteColorTokens.cardBackground(_color, brightness);
    final fgPrimary = NoteColorTokens.textPrimary(brightness);
    final openItems = _items.where((i) => !i.checked).toList();
    final doneItems = _items.where((i) => i.checked).toList();
    final workspaces = ref.watch(workspacesProvider);
    final selectedWorkspaceId =
        workspaces.any((w) => w.id == _workspaceId) ? _workspaceId : null;
    final selectedWorkspace = selectedWorkspaceId == null
        ? null
        : workspaces.cast<Workspace?>().firstWhere(
              (w) => w?.id == selectedWorkspaceId,
              orElse: () => null,
            );
    final projects = selectedWorkspace?.projects ?? const <WorkspaceProject>[];
    final selectedProjectId =
        projects.any((p) => p.id == _projectId) ? _projectId : '';

    return Scaffold(
      backgroundColor: bg,
      appBar: AppBar(
        backgroundColor: bg,
        elevation: 0,
        leading: IconButton(
          icon: const Icon(Icons.arrow_back),
          tooltip: widget.readOnly ? 'Close' : 'Save and close',
          onPressed: () {
            if (widget.readOnly) {
              Navigator.of(context).pop(const NoteEditorResult());
            } else {
              _saveAndPop();
            }
          },
        ),
        actions: widget.readOnly
            ? const []
            : [
                IconButton(
                  icon: Icon(
                    _pinned ? Icons.push_pin : Icons.push_pin_outlined,
                  ),
                  color: _pinned ? AppColors.infoCyan : AppColors.textSecondary,
                  tooltip: _pinned ? 'Unpin' : 'Pin',
                  onPressed: () => setState(() => _pinned = !_pinned),
                ),
                IconButton(
                  icon: Icon(
                    _kind == 'checklist'
                        ? Icons.notes_rounded
                        : Icons.check_box_outlined,
                  ),
                  tooltip: _kind == 'checklist'
                      ? 'Convert to plain text'
                      : 'Convert to checklist',
                  onPressed: _toggleKind,
                ),
                if (!widget.isNew) ...[
                  IconButton(
                    icon: Icon(
                      _archived
                          ? Icons.unarchive_outlined
                          : Icons.archive_outlined,
                    ),
                    tooltip: _archived ? 'Unarchive' : 'Archive',
                    onPressed: () => _saveAndPop(overrideArchived: !_archived),
                  ),
                  IconButton(
                    icon: const Icon(Icons.delete_outline),
                    tooltip: 'Delete note',
                    onPressed: () => Navigator.of(context)
                        .pop(const NoteEditorResult(deleted: true)),
                  ),
                ],
                TextButton(
                  onPressed: () => _saveAndPop(),
                  child: const Text('Save'),
                ),
              ],
      ),
      body: Column(
        children: [
          Expanded(
            child: ListView(
              padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
              children: [
                TextField(
                  controller: _titleController,
                  readOnly: widget.readOnly,
                  maxLength: 200,
                  style: TextStyle(
                    fontSize: 20,
                    fontWeight: FontWeight.w700,
                    color: fgPrimary,
                  ),
                  decoration: const InputDecoration(
                    hintText: 'Title',
                    border: InputBorder.none,
                    counterText: '',
                  ),
                ),
                if (_kind == 'text')
                  TextField(
                    controller: _bodyController,
                    readOnly: widget.readOnly,
                    maxLength: 20000,
                    maxLines: null,
                    minLines: 8,
                    style: TextStyle(
                      fontSize: 15,
                      color: fgPrimary,
                      height: 1.55,
                    ),
                    decoration: const InputDecoration(
                      hintText: 'Take a note...',
                      border: InputBorder.none,
                      counterText: '',
                    ),
                  )
                else ...[
                  ReorderableListView.builder(
                    shrinkWrap: true,
                    physics: const NeverScrollableScrollPhysics(),
                    itemCount: openItems.length,
                    onReorder: (oldIndex, newIndex) {
                      setState(() {
                        if (newIndex > oldIndex) newIndex--;
                        final moved = openItems.removeAt(oldIndex);
                        openItems.insert(newIndex, moved);
                        _items = [...openItems, ...doneItems];
                      });
                    },
                    itemBuilder: (context, index) {
                      final item = openItems[index];
                      return _buildChecklistRow(item, key: ValueKey(item.id));
                    },
                  ),
                  Align(
                    alignment: Alignment.centerLeft,
                    child: TextButton.icon(
                      onPressed: () {
                        setState(() {
                          _items.add(
                            NoteChecklistItem(
                              id: generateNoteUuid(),
                              text: '',
                              order: _items.length,
                            ),
                          );
                        });
                      },
                      icon: const Icon(Icons.add, size: 18),
                      label: const Text('Add item'),
                    ),
                  ),
                  if (doneItems.isNotEmpty) ...[
                    const Divider(color: AppColors.outlineSubtle),
                    InkWell(
                      onTap: () =>
                          setState(() => _showCompleted = !_showCompleted),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(vertical: 8),
                        child: Text(
                          '${_showCompleted ? '▾' : '▸'} Completed (${doneItems.length})',
                          style: const TextStyle(
                            color: AppColors.textSecondary,
                            fontSize: 13,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ),
                    ),
                    if (_showCompleted)
                      for (final item in doneItems)
                        _buildChecklistRow(item, key: ValueKey(item.id)),
                  ],
                ],
              ],
            ),
          ),
          SafeArea(
            top: false,
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
              decoration: const BoxDecoration(
                border: Border(top: BorderSide(color: AppColors.outlineSubtle)),
              ),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  if (workspaces.isNotEmpty) ...[
                    Wrap(
                      spacing: 14,
                      runSpacing: 8,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            const Icon(
                              Icons.workspaces_outline,
                              size: 16,
                              color: AppColors.textMuted,
                            ),
                            const SizedBox(width: 8),
                            const Text(
                              'Workspace',
                              style: TextStyle(
                                color: AppColors.textSecondary,
                                fontSize: 12.5,
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                            const SizedBox(width: 10),
                            Container(
                              height: 30,
                              padding: const EdgeInsets.symmetric(
                                horizontal: 8,
                              ),
                              decoration: BoxDecoration(
                                color: AppColors.surfaceHighlight,
                                borderRadius: BorderRadius.circular(6),
                                border: Border.all(
                                  color: AppColors.outlineSubtle,
                                ),
                              ),
                              child: DropdownButtonHideUnderline(
                                child: DropdownButton<String>(
                                  key: const Key(
                                    'note_editor_workspace_dropdown',
                                  ),
                                  value: selectedWorkspaceId,
                                  hint: const Text('Unassigned'),
                                  isDense: true,
                                  dropdownColor: AppColors.surfaceHighlight,
                                  style: AppTypography.codeXs.copyWith(
                                    color: AppColors.textPrimary,
                                    fontWeight: FontWeight.w600,
                                  ),
                                  items: workspaces
                                      .map(
                                        (ws) => DropdownMenuItem<String>(
                                          value: ws.id,
                                          child: ConstrainedBox(
                                            constraints: const BoxConstraints(
                                              maxWidth: 160,
                                            ),
                                            child: Text(
                                              ws.name,
                                              overflow: TextOverflow.ellipsis,
                                            ),
                                          ),
                                        ),
                                      )
                                      .toList(),
                                  onChanged: widget.readOnly
                                      ? null
                                      : (nextId) {
                                          if (nextId != null) {
                                            setState(() {
                                              _workspaceId = nextId;
                                              final nextWs = workspaces
                                                  .cast<Workspace?>()
                                                  .firstWhere(
                                                    (w) => w?.id == nextId,
                                                    orElse: () => null,
                                                  );
                                              final belongs =
                                                  nextWs?.projects.any(
                                                        (p) =>
                                                            p.id == _projectId,
                                                      ) ??
                                                      false;
                                              if (!belongs) {
                                                _projectId = '';
                                              }
                                            });
                                          }
                                        },
                                ),
                              ),
                            ),
                          ],
                        ),
                        if (projects.isNotEmpty)
                          Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              const Icon(
                                Icons.folder_outlined,
                                size: 16,
                                color: AppColors.textMuted,
                              ),
                              const SizedBox(width: 8),
                              const Text(
                                'Project',
                                style: TextStyle(
                                  color: AppColors.textSecondary,
                                  fontSize: 12.5,
                                  fontWeight: FontWeight.w600,
                                ),
                              ),
                              const SizedBox(width: 10),
                              Container(
                                height: 30,
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 8,
                                ),
                                decoration: BoxDecoration(
                                  color: AppColors.surfaceHighlight,
                                  borderRadius: BorderRadius.circular(6),
                                  border: Border.all(
                                    color: AppColors.outlineSubtle,
                                  ),
                                ),
                                child: DropdownButtonHideUnderline(
                                  child: DropdownButton<String>(
                                    key: const Key(
                                      'note_editor_project_dropdown',
                                    ),
                                    value: selectedProjectId,
                                    isDense: true,
                                    dropdownColor: AppColors.surfaceHighlight,
                                    style: AppTypography.codeXs.copyWith(
                                      color: AppColors.textPrimary,
                                      fontWeight: FontWeight.w600,
                                    ),
                                    items: [
                                      const DropdownMenuItem<String>(
                                        value: '',
                                        child: Text('No project'),
                                      ),
                                      ...projects.map(
                                        (p) => DropdownMenuItem<String>(
                                          value: p.id,
                                          child: ConstrainedBox(
                                            constraints: const BoxConstraints(
                                              maxWidth: 160,
                                            ),
                                            child: Text(
                                              p.name,
                                              overflow: TextOverflow.ellipsis,
                                            ),
                                          ),
                                        ),
                                      ),
                                    ],
                                    onChanged: widget.readOnly
                                        ? null
                                        : (nextId) {
                                            if (nextId != null) {
                                              setState(
                                                () => _projectId = nextId,
                                              );
                                            }
                                          },
                                  ),
                                ),
                              ),
                            ],
                          ),
                      ],
                    ),
                    const SizedBox(height: 10),
                  ],
                  Row(
                    children: [
                      for (final c in NoteColorTokens.all)
                        Padding(
                          padding: const EdgeInsets.only(right: 10),
                          child: GestureDetector(
                            onTap: widget.readOnly
                                ? null
                                : () => setState(() => _color = c),
                            child: Container(
                              width: 28,
                              height: 28,
                              decoration: BoxDecoration(
                                color: NoteColorTokens.swatchColor(c),
                                shape: BoxShape.circle,
                                border: Border.all(
                                  color: _color == c
                                      ? AppColors.textPrimary
                                      : AppColors.outlineSubtle,
                                  width: _color == c ? 2.5 : 1.5,
                                ),
                              ),
                            ),
                          ),
                        ),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildChecklistRow(NoteChecklistItem item, {required Key key}) {
    return Row(
      key: key,
      children: [
        if (!item.checked)
          const Padding(
            padding: EdgeInsets.only(right: 4),
            child: Icon(
              Icons.drag_indicator,
              size: 18,
              color: AppColors.textMuted,
            ),
          ),
        Checkbox(
          value: item.checked,
          onChanged: (val) {
            setState(() {
              _items = _items
                  .map(
                    (e) =>
                        e.id == item.id ? e.copyWith(checked: val ?? false) : e,
                  )
                  .toList();
            });
          },
        ),
        Expanded(
          child: TextFormField(
            initialValue: item.text,
            maxLength: 500,
            style: TextStyle(
              fontSize: 14.5,
              color: item.checked
                  ? AppColors.textSecondary
                  : AppColors.textPrimary,
              decoration: item.checked
                  ? TextDecoration.lineThrough
                  : TextDecoration.none,
            ),
            decoration: const InputDecoration(
              hintText: 'List item',
              border: InputBorder.none,
              counterText: '',
            ),
            onChanged: (val) {
              _items = _items
                  .map((e) => e.id == item.id ? e.copyWith(text: val) : e)
                  .toList();
            },
          ),
        ),
        IconButton(
          icon: const Icon(Icons.close, size: 18, color: AppColors.textMuted),
          tooltip: 'Remove item',
          onPressed: () {
            setState(() {
              _items = _items.where((e) => e.id != item.id).toList();
            });
          },
        ),
      ],
    );
  }
}
