import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ackbar_mobile/core/models/session.dart';
import 'package:ackbar_mobile/core/models/subagent.dart';
import 'package:ackbar_mobile/core/models/host.dart';
import 'package:ackbar_mobile/core/models/plan.dart';
import 'package:ackbar_mobile/core/models/transcript.dart';
import 'package:ackbar_mobile/core/models/tree_node.dart';
import 'package:ackbar_mobile/core/models/work_task.dart';
import 'package:ackbar_mobile/core/theme/app_colors.dart';
import 'package:ackbar_mobile/core/widgets/status_badge.dart';

void main() {
  group('SessionState Enum Tests', () {
    test('SessionState.fromInt parses all integer values correctly', () {
      expect(SessionState.fromInt(0), equals(SessionState.unknown));
      expect(SessionState.fromInt(1), equals(SessionState.working));
      expect(SessionState.fromInt(2), equals(SessionState.blocked));
      expect(SessionState.fromInt(3), equals(SessionState.idle));
      expect(SessionState.fromInt(4), equals(SessionState.ended));
      expect(SessionState.fromInt(5), equals(SessionState.failed));
      expect(SessionState.fromInt(99), equals(SessionState.unknown));
      expect(SessionState.fromInt(-1), equals(SessionState.unknown));
    });

    test('SessionState.fromString parses case-insensitively', () {
      expect(SessionState.fromString('working'), equals(SessionState.working));
      expect(SessionState.fromString('WORKING'), equals(SessionState.working));
      expect(SessionState.fromString('blocked'), equals(SessionState.blocked));
      expect(SessionState.fromString('BLOCKED'), equals(SessionState.blocked));
      expect(SessionState.fromString('idle'), equals(SessionState.idle));
      expect(SessionState.fromString('ended'), equals(SessionState.ended));
      expect(SessionState.fromString('failed'), equals(SessionState.failed));
      expect(
        SessionState.fromString('invalid_state'),
        equals(SessionState.unknown),
      );
      expect(SessionState.fromString(''), equals(SessionState.unknown));
    });

    test('SessionState label returns expected strings', () {
      expect(SessionState.working.label, equals('WORKING'));
      expect(SessionState.blocked.label, equals('BLOCKED'));
      expect(SessionState.idle.label, equals('IDLE'));
      expect(SessionState.ended.label, equals('ENDED'));
      expect(SessionState.failed.label, equals('FAILED'));
      expect(SessionState.unknown.label, equals('UNKNOWN'));
    });

    test(
      'SessionState toBadgeStatus maps correctly to AckbarSessionStatus',
      () {
        expect(
          SessionState.working.toBadgeStatus(),
          equals(AckbarSessionStatus.working),
        );
        expect(
          SessionState.blocked.toBadgeStatus(),
          equals(AckbarSessionStatus.blocked),
        );
        expect(
          SessionState.idle.toBadgeStatus(),
          equals(AckbarSessionStatus.idle),
        );
        expect(
          SessionState.ended.toBadgeStatus(),
          equals(AckbarSessionStatus.ended),
        );
        expect(
          SessionState.failed.toBadgeStatus(),
          equals(AckbarSessionStatus.failed),
        );
        expect(
          SessionState.unknown.toBadgeStatus(),
          equals(AckbarSessionStatus.unknown),
        );
      },
    );
  });

  group('BlockKind Enum Tests', () {
    test(
      'BlockKind.fromString handles permission, question, unknown, and null',
      () {
        expect(
          BlockKind.fromString('permission'),
          equals(BlockKind.permission),
        );
        expect(
          BlockKind.fromString('PERMISSION'),
          equals(BlockKind.permission),
        );
        expect(BlockKind.fromString('question'), equals(BlockKind.question));
        expect(BlockKind.fromString('QUESTION'), equals(BlockKind.question));
        expect(BlockKind.fromString('other'), equals(BlockKind.unknown));
        expect(BlockKind.fromString(null), equals(BlockKind.unknown));
      },
    );

    test('BlockKind label returns expected values', () {
      expect(BlockKind.permission.label, equals('PERMISSION'));
      expect(BlockKind.question.label, equals('QUESTION'));
      expect(BlockKind.unknown.label, equals('BLOCKED'));
    });
  });

  group('Blocked Model Tests', () {
    test('Blocked.fromJson parses valid JSON with all fields', () {
      final json = {
        'kind': 'question',
        'reason': 'Choice required',
        'since': '2026-08-20T12:00:00.000Z',
        'question': 'Which driver?',
        'options': ['Option A', 'Option B'],
        'command': 'go test',
      };

      final blocked = Blocked.fromJson(json);
      expect(blocked.kind, equals(BlockKind.question));
      expect(blocked.reason, equals('Choice required'));
      expect(blocked.since, equals(DateTime.parse('2026-08-20T12:00:00.000Z')));
      expect(blocked.question, equals('Which driver?'));
      expect(blocked.options, equals(['Option A', 'Option B']));
      expect(blocked.command, equals('go test'));
      expect(blocked.isQuestion, isTrue);
      expect(blocked.isPermission, isTrue);
    });

    test('Blocked.fromJson handles missing optional fields gracefully', () {
      final json = {'kind': 'permission', 'reason': 'Confirm rm'};

      final blocked = Blocked.fromJson(json);
      expect(blocked.kind, equals(BlockKind.permission));
      expect(blocked.reason, equals('Confirm rm'));
      expect(blocked.question, isNull);
      expect(blocked.options, isEmpty);
      expect(blocked.command, isNull);
      expect(blocked.isPermission, isTrue);
      expect(blocked.isQuestion, isFalse);
    });

    test('Blocked.toJson serializes all fields properly', () {
      final since = DateTime.parse('2026-08-20T15:30:00.000Z');
      final blocked = Blocked(
        kind: BlockKind.question,
        reason: 'Select database',
        since: since,
        question: 'Choose an option',
        options: const ['Opt1', 'Opt2'],
        command: 'run db:migrate',
      );

      final json = blocked.toJson();
      expect(json['kind'], equals('question'));
      expect(json['reason'], equals('Select database'));
      expect(json['since'], equals(since.toIso8601String()));
      expect(json['question'], equals('Choose an option'));
      expect(json['options'], equals(['Opt1', 'Opt2']));
      expect(json['command'], equals('run db:migrate'));
    });

    test('Blocked.copyWith modifies only specified fields', () {
      final original = Blocked(
        kind: BlockKind.permission,
        reason: 'Old Reason',
        since: DateTime.parse('2026-08-20T10:00:00.000Z'),
        command: 'rm -rf',
      );

      final modified = original.copyWith(
        reason: 'New Reason',
        kind: BlockKind.question,
        question: 'Allow delete?',
      );

      expect(modified.reason, equals('New Reason'));
      expect(modified.kind, equals(BlockKind.question));
      expect(modified.question, equals('Allow delete?'));
      expect(modified.command, equals('rm -rf'));
      expect(modified.since, equals(original.since));
    });
  });

  group('Session Model - JSON Serialization & Parsing', () {
    test(
      'Session.fromJson parses complete JSON with string and int states',
      () {
        final json = {
          'id': 'claude-code:local:1001',
          'agent': 'claude-code',
          'host': 'local',
          'native_id': '1001',
          'cwd': '/Users/dev4u/Work/Ackbar',
          'roots': ['/Users/dev4u/Work/Ackbar'],
          'project_key': 'github.com/marcinbak/ackbar',
          'state': 1, // integer working
          'activity': 'Writing tests',
          'started_at': '2026-08-20T10:00:00.000Z',
          'last_event_at': '2026-08-20T10:30:00.000Z',
          'managed': true,
          'tmux_name': 'ackbar-claude-1001',
          'pid': 12345,
          'archived': false,
          'node_path': 'Ackbar/Backend',
          'name': 'Test Session',
          'entrypoint': 'main.go',
          'kind': 'cli',
          'version': '1.0.0',
          'context_pct': 42,
          'git_branch': 'feat/tests',
          'deleted': false,
          'custom_title': 'Custom Test Session',
          'ai_title': 'AI Generated Title',
          'ai_description': 'Session description',
          'first_prompt': 'First prompt instruction',
          'last_prompt': 'Last prompt response',
          'blocked': {
            'kind': 'question',
            'reason': 'Confirm choice',
            'since': '2026-08-20T10:25:00.000Z',
            'question': 'Proceed?',
            'options': ['Yes', 'No'],
          },
        };

        final session = Session.fromJson(json);
        expect(session.id, equals('claude-code:local:1001'));
        expect(session.agent, equals('claude-code'));
        expect(session.host, equals('local'));
        expect(session.nativeId, equals('1001'));
        expect(session.cwd, equals('/Users/dev4u/Work/Ackbar'));
        expect(session.roots, equals(['/Users/dev4u/Work/Ackbar']));
        expect(session.projectKey, equals('github.com/marcinbak/ackbar'));
        expect(session.state, equals(SessionState.working));
        expect(session.activity, equals('Writing tests'));
        expect(session.managed, isTrue);
        expect(session.tmuxName, equals('ackbar-claude-1001'));
        expect(session.pid, equals(12345));
        expect(session.archived, isFalse);
        expect(session.nodePath, equals('Ackbar/Backend'));
        expect(session.name, equals('Test Session'));
        expect(session.contextPct, equals(42));
        expect(session.gitBranch, equals('feat/tests'));
        expect(session.deleted, isFalse);
        expect(session.customTitle, equals('Custom Test Session'));
        expect(session.aiTitle, equals('AI Generated Title'));
        expect(session.firstPrompt, equals('First prompt instruction'));
        expect(session.lastPrompt, equals('Last prompt response'));
        expect(session.blocked, isNotNull);
        expect(session.blocked!.question, equals('Proceed?'));
        expect(session.isBlocked, isTrue);
        expect(session.isWorking, isTrue);
      },
    );

    test(
        'Session.fromJson handles string states, string pid/contextPct, and missing defaults',
        () {
      final json = {
        'id': 'antigravity:remote:2002',
        'agent': 'antigravity',
        'state': 'blocked',
        'pid': '54321',
        'context_pct': '85',
      };

      final session = Session.fromJson(json);
      expect(session.id, equals('antigravity:remote:2002'));
      expect(session.agent, equals('antigravity'));
      expect(session.host, equals('local'));
      expect(session.state, equals(SessionState.blocked));
      expect(session.pid, equals(54321));
      expect(session.contextPct, equals(85));
      expect(session.managed, isFalse);
      expect(session.blocked, isNull);
      expect(session.isBlocked, isTrue);
    });

    test('Session.toJson serializes all fields correctly', () {
      final start = DateTime.parse('2026-08-20T08:00:00.000Z');
      final last = DateTime.parse('2026-08-20T09:00:00.000Z');
      final session = Session(
        id: 'codex:devbox:3003',
        agent: 'codex',
        host: 'devbox',
        nativeId: '3003',
        cwd: '/opt/work',
        projectKey: 'infrastructure',
        state: SessionState.idle,
        startedAt: start,
        lastEventAt: last,
        managed: true,
        tmuxName: 'ackbar-codex-3003',
        pid: 9999,
        contextPct: 60,
        gitBranch: 'main',
        customTitle: 'Supervisor PTY',
      );

      final json = session.toJson();
      expect(json['id'], equals('codex:devbox:3003'));
      expect(json['agent'], equals('codex'));
      expect(json['host'], equals('devbox'));
      expect(json['state'], equals(SessionState.idle.value));
      expect(json['started_at'], equals(start.toIso8601String()));
      expect(json['last_event_at'], equals(last.toIso8601String()));
      expect(json['managed'], isTrue);
      expect(json['pid'], equals(9999));
      expect(json['context_pct'], equals(60));
      expect(json['git_branch'], equals('main'));
      expect(json['custom_title'], equals('Supervisor PTY'));
    });

    test(
      'Session.fromJson parses old_id and preserves it in copyWith/toJson',
      () {
        final json = {
          'id': 'antigravity:legion:real-uuid-999',
          'old_id': 'antigravity:legion:temp-uuid-111',
          'agent': 'antigravity',
          'host': 'legion',
          'native_id': 'real-uuid-999',
          'cwd': '/home/dev/ackbar',
          'state': 3,
        };

        final session = Session.fromJson(json);
        expect(session.oldId, equals('antigravity:legion:temp-uuid-111'));
        expect(
          session.toJson()['old_id'],
          equals('antigravity:legion:temp-uuid-111'),
        );

        final updated = session.copyWith(name: 'Renamed');
        expect(updated.oldId, equals('antigravity:legion:temp-uuid-111'));
      },
    );
  });

  group('Session Model - Title Resolution Hierarchy', () {
    final baseTime = DateTime.parse('2026-08-20T10:00:00.000Z');

    test('Priority 1: customTitle takes top precedence', () {
      final session = Session(
        id: '1',
        agent: 'claude-code',
        host: 'local',
        nativeId: '100',
        cwd: '/work',
        state: SessionState.working,
        startedAt: baseTime,
        lastEventAt: baseTime,
        customTitle: 'My Handcrafted Title',
        aiTitle: 'AI Suggested Title',
        name: 'Session Name',
        firstPrompt: 'First prompt line',
      );
      expect(session.displayTitle, equals('My Handcrafted Title'));
    });

    test('Priority 2: aiTitle takes precedence if customTitle is empty', () {
      final session = Session(
        id: '2',
        agent: 'claude-code',
        host: 'local',
        nativeId: '100',
        cwd: '/work',
        state: SessionState.working,
        startedAt: baseTime,
        lastEventAt: baseTime,
        customTitle: '',
        aiTitle: 'AI Suggested Title',
        name: 'Session Name',
        firstPrompt: 'First prompt line',
      );
      expect(session.displayTitle, equals('AI Suggested Title'));
    });

    test(
      'Priority 3: name is used if not equal to agent and not starting with <',
      () {
        final session = Session(
          id: '3',
          agent: 'claude-code',
          host: 'local',
          nativeId: '100',
          cwd: '/work',
          state: SessionState.working,
          startedAt: baseTime,
          lastEventAt: baseTime,
          name: 'Feature Auth Flow',
          firstPrompt: 'First prompt line',
        );
        expect(session.displayTitle, equals('Feature Auth Flow'));
      },
    );

    test('Priority 4: firstPrompt first line truncated to 60 chars', () {
      final longPrompt =
          'This is a very long first prompt instruction that exceeds sixty characters easily and will be truncated\nSecond line';
      final session = Session(
        id: '4',
        agent: 'claude-code',
        host: 'local',
        nativeId: '100',
        cwd: '/work',
        state: SessionState.working,
        startedAt: baseTime,
        lastEventAt: baseTime,
        name: 'claude-code',
        firstPrompt: longPrompt,
      );
      expect(
        session.displayTitle,
        equals('This is a very long first prompt instruction that exceeds...'),
      );
      expect(session.displayTitle.length, equals(60));
    });

    test('Priority 5: nativeId with agent display name', () {
      final session = Session(
        id: '5',
        agent: 'antigravity',
        host: 'local',
        nativeId: '8491',
        cwd: '/work',
        state: SessionState.working,
        startedAt: baseTime,
        lastEventAt: baseTime,
        name: '<unnamed>',
      );
      expect(session.displayTitle, equals('Antigravity (8491)'));
    });

    test('Priority 6: fallback to default agent session', () {
      final session = Session(
        id: '6',
        agent: 'codex',
        host: 'local',
        nativeId: '',
        cwd: '/work',
        state: SessionState.working,
        startedAt: baseTime,
        lastEventAt: baseTime,
      );
      expect(session.displayTitle, equals('OpenAI Codex session'));
    });
  });

  group('Session Model - Agent Metadata & Formatting', () {
    final now = DateTime.now();

    test('agentDisplayName formats standard agent names', () {
      expect(
        Session(
          id: '1',
          agent: 'claude-code',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('Claude Code'),
      );
      expect(
        Session(
          id: '2',
          agent: 'claude',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('Claude Code'),
      );
      expect(
        Session(
          id: '3',
          agent: 'antigravity',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('Antigravity'),
      );
      expect(
        Session(
          id: '4',
          agent: 'gemini',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('Antigravity'),
      );
      expect(
        Session(
          id: '5',
          agent: 'codex',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('OpenAI Codex'),
      );
      expect(
        Session(
          id: '6',
          agent: 'openai-codex',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('OpenAI Codex'),
      );
      expect(
        Session(
          id: '7',
          agent: 'custom-agent',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('custom-agent'),
      );
      expect(
        Session(
          id: '8',
          agent: '',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentDisplayName,
        equals('Agent'),
      );
    });

    test('agentSymbol returns corresponding emojis', () {
      expect(
        Session(
          id: '1',
          agent: 'claude-code',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentSymbol,
        equals('🤖'),
      );
      expect(
        Session(
          id: '2',
          agent: 'antigravity',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentSymbol,
        equals('✨'),
      );
      expect(
        Session(
          id: '3',
          agent: 'codex',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentSymbol,
        equals('⚡'),
      );
      expect(
        Session(
          id: '4',
          agent: 'other',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentSymbol,
        equals('💻'),
      );
    });

    test('agentColor returns semantic accent colors', () {
      expect(
        Session(
          id: '1',
          agent: 'claude-code',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentColor,
        equals(const Color(0xFFD97706)),
      );
      expect(
        Session(
          id: '2',
          agent: 'antigravity',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentColor,
        equals(AppColors.infoCyan),
      );
      expect(
        Session(
          id: '3',
          agent: 'codex',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentColor,
        equals(AppColors.statusEmerald),
      );
      expect(
        Session(
          id: '4',
          agent: 'unknown',
          host: 'l',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).agentColor,
        equals(AppColors.textSecondary),
      );
    });

    test('hostTag prepends @ if missing', () {
      expect(
        Session(
          id: '1',
          agent: 'a',
          host: 'local',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).hostTag,
        equals('@local'),
      );
      expect(
        Session(
          id: '2',
          agent: 'a',
          host: '@devbox',
          nativeId: '1',
          cwd: '',
          state: SessionState.idle,
          startedAt: now,
          lastEventAt: now,
        ).hostTag,
        equals('@devbox'),
      );
    });

    test('projectDisplayName resolution hierarchy', () {
      final sessWithKey = Session(
        id: '1',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '/work/other',
        projectKey: 'github.com/org/my-project.git',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
      );
      expect(sessWithKey.projectDisplayName, equals('my-project'));

      final sessWithNode = Session(
        id: '2',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '/work/dir',
        nodePath: 'Mobile Client/UI',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
      );
      expect(sessWithNode.projectDisplayName, equals('Mobile Client'));

      final sessWithCwd = Session(
        id: '3',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '/home/dev/AckbarCore',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
      );
      expect(sessWithCwd.projectDisplayName, equals('AckbarCore'));

      final sessFallback = Session(
        id: '4',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
      );
      expect(sessFallback.projectDisplayName, equals('Default Project'));
    });

    test('timeElapsedFormatted formats seconds, minutes, hours, and days', () {
      final sAgo = Session(
        id: '1',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '',
        state: SessionState.idle,
        startedAt: now.subtract(const Duration(seconds: 25)),
        lastEventAt: now.subtract(const Duration(seconds: 25)),
      );
      expect(sAgo.timeElapsedFormatted, contains('s ago'));

      final mAgo = Session(
        id: '2',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '',
        state: SessionState.idle,
        startedAt: now.subtract(const Duration(minutes: 15)),
        lastEventAt: now.subtract(const Duration(minutes: 15)),
      );
      expect(mAgo.timeElapsedFormatted, contains('15m ago'));

      final hAgo = Session(
        id: '3',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '',
        state: SessionState.idle,
        startedAt: now.subtract(const Duration(hours: 3, minutes: 12)),
        lastEventAt: now.subtract(const Duration(hours: 3, minutes: 12)),
      );
      expect(hAgo.timeElapsedFormatted, contains('3h 12m'));

      final dAgo = Session(
        id: '4',
        agent: 'a',
        host: 'l',
        nativeId: '1',
        cwd: '',
        state: SessionState.idle,
        startedAt: now.subtract(const Duration(days: 4)),
        lastEventAt: now.subtract(const Duration(days: 4)),
      );
      expect(dAgo.timeElapsedFormatted, contains('4d ago'));
    });

    test('Session.copyWith updates specified fields correctly', () {
      final original = Session(
        id: '1',
        agent: 'claude-code',
        host: 'local',
        nativeId: '100',
        cwd: '/work',
        state: SessionState.idle,
        startedAt: now,
        lastEventAt: now,
        contextPct: 50,
      );

      final updated = original.copyWith(
        state: SessionState.working,
        activity: 'Running tests',
        contextPct: 75,
      );

      expect(updated.id, equals(original.id));
      expect(updated.state, equals(SessionState.working));
      expect(updated.activity, equals('Running tests'));
      expect(updated.contextPct, equals(75));
      expect(updated.agent, equals('claude-code'));
    });
  });

  group('HostRecord Model Tests', () {
    final now = DateTime.parse('2026-08-20T10:00:00.000Z');

    test('HostRecord.fromJson parses full json', () {
      final json = {
        'name': 'devbox',
        'url': 'http://100.95.42.204:7777',
        'ssh_target': 'dev@devbox.internal',
        'remote_cwd': '~/Development/ackbard',
        'online': true,
        'latency_ms': 24,
        'version': 'v0.2.1',
        'uptime': '18d 02h',
        'sessions_count': 5,
        'tailscale_ip': '100.95.42.204',
        'created_at': '2026-08-20T10:00:00.000Z',
      };

      final host = HostRecord.fromJson(json);
      expect(host.name, equals('devbox'));
      expect(host.url, equals('http://100.95.42.204:7777'));
      expect(host.sshTarget, equals('dev@devbox.internal'));
      expect(host.remoteCwd, equals('~/Development/ackbard'));
      expect(host.online, isTrue);
      expect(host.latencyMs, equals(24));
      expect(host.version, equals('v0.2.1'));
      expect(host.uptime, equals('18d 02h'));
      expect(host.sessionsCount, equals(5));
      expect(host.tailscaleIp, equals('100.95.42.204'));
      expect(host.createdAt, equals(now));
    });

    test(
      'HostRecord.fromJson handles projects_dir fallback and string numbers',
      () {
        final json = {
          'name': 'cloud',
          'url': 'http://127.0.0.1:7777',
          'projects_dir': '/custom/projects',
          'latency_ms': '45',
          'sessions_count': '3',
        };

        final host = HostRecord.fromJson(json);
        expect(host.name, equals('cloud'));
        expect(host.remoteCwd, equals('/custom/projects'));
        expect(host.latencyMs, equals(45));
        expect(host.sessionsCount, equals(3));
        expect(host.isLocal, isTrue);
      },
    );

    test('HostRecord.isLocal detects local name and localhost url', () {
      final localByName = HostRecord(
        name: 'Local',
        url: 'http://custom:7777',
        createdAt: now,
      );
      expect(localByName.isLocal, isTrue);

      final localByUrl = HostRecord(
        name: 'my-mac',
        url: 'http://127.0.0.1:7777',
        createdAt: now,
      );
      expect(localByUrl.isLocal, isTrue);

      final remoteHost = HostRecord(
        name: 'remote-gpu',
        url: 'http://10.0.0.5:7777',
        createdAt: now,
      );
      expect(remoteHost.isLocal, isFalse);
    });

    test('HostRecord.endpointDisplay resolves Tailscale, SSH, and URL', () {
      final withTailscale = HostRecord(
        name: 'h1',
        url: 'http://10.0.0.1:7777',
        tailscaleIp: '100.64.1.2',
        sshTarget: 'user@box',
        createdAt: now,
      );
      expect(withTailscale.endpointDisplay, equals('100.64.1.2'));

      final withSsh = HostRecord(
        name: 'h2',
        url: 'http://10.0.0.1:7777',
        sshTarget: 'user@box',
        createdAt: now,
      );
      expect(withSsh.endpointDisplay, equals('ssh://user@box'));

      final withUrlOnly = HostRecord(
        name: 'h3',
        url: 'http://10.0.0.1:7777',
        createdAt: now,
      );
      expect(withUrlOnly.endpointDisplay, equals('10.0.0.1:7777'));
    });

    test('HostRecord status helpers and indicator conversion', () {
      final onlineHost = HostRecord(
        name: 'devbox',
        url: 'http://127.0.0.1:7777',
        online: true,
        latencyMs: 12,
        createdAt: now,
      );
      expect(onlineHost.latencyDisplay, equals('12ms'));
      expect(onlineHost.statusColor, equals(AppColors.statusEmerald));
      expect(onlineHost.badgeStatus, equals(AckbarSessionStatus.active));

      final indicator = onlineHost.toIndicator();
      expect(indicator.name, equals('devbox'));
      expect(indicator.isOnline, isTrue);
      expect(indicator.latency, equals('12ms'));

      final offlineHost = HostRecord(
        name: 'cloud-gpu',
        url: 'http://10.0.0.5:7777',
        online: false,
        createdAt: now,
      );
      expect(offlineHost.statusColor, equals(AppColors.statusCoral));
      expect(offlineHost.badgeStatus, equals(AckbarSessionStatus.offline));
    });

    test('HostRecord.toJson and copyWith', () {
      final host = HostRecord(
        name: 'test-node',
        url: 'http://localhost:7777',
        sshTarget: 'test@host',
        remoteCwd: '/work',
        online: true,
        latencyMs: 5,
        version: 'v0.2.1',
        uptime: '1d',
        sessionsCount: 2,
        tailscaleIp: '100.1.2.3',
        createdAt: now,
      );

      final json = host.toJson();
      expect(json['name'], equals('test-node'));
      expect(json['online'], isTrue);
      expect(json['tailscale_ip'], equals('100.1.2.3'));

      final updated = host.copyWith(latencyMs: 15, online: false);
      expect(updated.name, equals('test-node'));
      expect(updated.latencyMs, equals(15));
      expect(updated.online, isFalse);
    });
  });

  group('PlanDocument Model Tests', () {
    final now = DateTime.parse('2026-08-20T10:00:00.000Z');

    test('PlanStatus enum labels, colors, and badge status mapping', () {
      expect(PlanStatus.pendingReview.label, equals('PENDING REVIEW'));
      expect(PlanStatus.pendingReview.color, equals(AppColors.statusAmber));
      expect(
        PlanStatus.pendingReview.toBadgeStatus(),
        equals(AckbarSessionStatus.blocked),
      );

      expect(PlanStatus.inProgress.label, equals('IN PROGRESS'));
      expect(PlanStatus.inProgress.color, equals(AppColors.infoCyan));
      expect(
        PlanStatus.inProgress.toBadgeStatus(),
        equals(AckbarSessionStatus.working),
      );

      expect(PlanStatus.approved.label, equals('APPROVED'));
      expect(PlanStatus.approved.color, equals(AppColors.statusEmerald));
      expect(
        PlanStatus.approved.toBadgeStatus(),
        equals(AckbarSessionStatus.idle),
      );

      expect(PlanStatus.completed.label, equals('COMPLETED'));
      expect(PlanStatus.completed.color, equals(AppColors.statusEmerald));
      expect(
        PlanStatus.completed.toBadgeStatus(),
        equals(AckbarSessionStatus.idle),
      );

      expect(PlanStatus.rejected.label, equals('REJECTED'));
      expect(PlanStatus.rejected.color, equals(AppColors.statusCoral));
      expect(
        PlanStatus.rejected.toBadgeStatus(),
        equals(AckbarSessionStatus.offline),
      );
    });

    test('PlanDocument.fromJson parses all fields and status keywords', () {
      final json = {
        'id': 'PLAN-2026-08-A',
        'title': 'Flutter High-Fidelity Views',
        'agent': 'claude-code',
        'host': 'local',
        'project': 'Mobile Engineering',
        'goal': 'Implement mobile screens',
        'user_review_callout': '⚠️ Review needed',
        'files_changed': 14,
        'added_lines': 842,
        'deleted_lines': 68,
        'verification_steps': ['Step 1', 'Step 2'],
        'status': 'pending_review',
        'progress_pct': 0.25,
        'current_step': 'Scaffolding',
        'diff_content': 'diff --git a/test.dart',
        'test_summary': 'All passing',
        'created_at': '2026-08-20T10:00:00.000Z',
      };

      final plan = PlanDocument.fromJson(json);
      expect(plan.id, equals('PLAN-2026-08-A'));
      expect(plan.title, equals('Flutter High-Fidelity Views'));
      expect(plan.agent, equals('claude-code'));
      expect(plan.agentDisplayName, equals('Claude Code'));
      expect(plan.host, equals('local'));
      expect(plan.project, equals('Mobile Engineering'));
      expect(plan.goal, equals('Implement mobile screens'));
      expect(plan.userReviewCallout, equals('⚠️ Review needed'));
      expect(plan.filesChanged, equals(14));
      expect(plan.addedLines, equals(842));
      expect(plan.deletedLines, equals(68));
      expect(plan.linesDeltaFormatted, equals('+842 / -68'));
      expect(plan.verificationSteps, equals(['Step 1', 'Step 2']));
      expect(plan.status, equals(PlanStatus.pendingReview));
      expect(plan.isPendingReview, isTrue);
      expect(plan.progressPct, equals(0.25));
      expect(plan.currentStep, equals('Scaffolding'));
      expect(plan.diffContent, equals('diff --git a/test.dart'));
      expect(plan.testSummary, equals('All passing'));
      expect(plan.createdAt, equals(now));
    });

    test('PlanDocument.fromJson maps various status strings', () {
      expect(
        PlanDocument.fromJson({
          'status': 'working',
          'created_at': now.toIso8601String(),
        }).status,
        equals(PlanStatus.inProgress),
      );
      expect(
        PlanDocument.fromJson({
          'status': 'approved',
          'created_at': now.toIso8601String(),
        }).status,
        equals(PlanStatus.approved),
      );
      expect(
        PlanDocument.fromJson({
          'status': 'completed',
          'created_at': now.toIso8601String(),
        }).status,
        equals(PlanStatus.completed),
      );
      expect(
        PlanDocument.fromJson({
          'status': 'done',
          'created_at': now.toIso8601String(),
        }).status,
        equals(PlanStatus.completed),
      );
      expect(
        PlanDocument.fromJson({
          'status': 'rejected',
          'created_at': now.toIso8601String(),
        }).status,
        equals(PlanStatus.rejected),
      );
      expect(
        PlanDocument.fromJson({
          'status': 'unknown_str',
          'created_at': now.toIso8601String(),
        }).status,
        equals(PlanStatus.pendingReview),
      );
    });

    test('PlanDocument agentDisplayName formatting for different agents', () {
      expect(
        PlanDocument(
          id: '1',
          title: 'T',
          agent: 'antigravity',
          host: 'l',
          project: 'P',
          goal: 'G',
          createdAt: now,
        ).agentDisplayName,
        equals('Antigravity'),
      );
      expect(
        PlanDocument(
          id: '2',
          title: 'T',
          agent: 'codex',
          host: 'l',
          project: 'P',
          goal: 'G',
          createdAt: now,
        ).agentDisplayName,
        equals('OpenAI Codex'),
      );
      expect(
        PlanDocument(
          id: '3',
          title: 'T',
          agent: 'custom',
          host: 'l',
          project: 'P',
          goal: 'G',
          createdAt: now,
        ).agentDisplayName,
        equals('custom'),
      );
      expect(
        PlanDocument(
          id: '4',
          title: 'T',
          agent: '',
          host: 'l',
          project: 'P',
          goal: 'G',
          createdAt: now,
        ).agentDisplayName,
        equals('Agent'),
      );
    });

    test('PlanDocument.toJson and copyWith', () {
      final plan = PlanDocument(
        id: 'PLAN-001',
        title: 'Initial Plan',
        agent: 'claude',
        host: 'local',
        project: 'Ackbar',
        goal: 'Testing',
        filesChanged: 2,
        addedLines: 50,
        deletedLines: 10,
        status: PlanStatus.pendingReview,
        progressPct: 0.1,
        createdAt: now,
      );

      final json = plan.toJson();
      expect(json['id'], equals('PLAN-001'));
      expect(json['status'], equals('pendingReview'));
      expect(json['files_changed'], equals(2));

      final updated = plan.copyWith(
        status: PlanStatus.approved,
        progressPct: 0.5,
        currentStep: 'Step 1 complete',
      );

      expect(updated.status, equals(PlanStatus.approved));
      expect(updated.isApproved, isTrue);
      expect(updated.progressPct, equals(0.5));
      expect(updated.currentStep, equals('Step 1 complete'));
      expect(updated.id, equals('PLAN-001'));
    });
  });

  group('TranscriptData & TranscriptMessage Tests', () {
    test('TranscriptMessage.fromJson handles user and assistant turns', () {
      final userJson = {
        'role': 'user',
        'content': 'Write a new service',
        'timestamp': '2026-08-20T12:00:00Z',
      };
      final userMsg = TranscriptMessage.fromJson(userJson);
      expect(userMsg.isUser, isTrue);
      expect(userMsg.isAssistant, isFalse);
      expect(userMsg.content, equals('Write a new service'));
      expect(userMsg.toolCalls, isEmpty);
      expect(userMsg.thinking, isNull);

      final assistantJson = {
        'role': 'assistant',
        'content': 'Here is the service.',
        'thinking': 'Planning implementation',
        'tool_calls': ['Bash', 'Read'],
        'timestamp': '2026-08-20T12:00:05Z',
      };
      final asstMsg = TranscriptMessage.fromJson(assistantJson);
      expect(asstMsg.isAssistant, isTrue);
      expect(asstMsg.content, equals('Here is the service.'));
      expect(asstMsg.thinking, equals('Planning implementation'));
      expect(asstMsg.toolCalls, equals(['Bash', 'Read']));
    });

    test('TranscriptData.fromJson parses full server payload', () {
      final payload = {
        'session_id': 'claude-code:local:123',
        'native_id': '123',
        'agent': 'claude-code',
        'title': 'Feature Work',
        'cwd': '/work/app',
        'markdown': '# Transcript',
        'messages': [
          {
            'role': 'user',
            'content': 'Hello',
            'timestamp': '2026-08-20T12:00:00Z',
          },
          {
            'role': 'assistant',
            'content': '',
            'tool_calls': ['Bash'],
            'timestamp': '2026-08-20T12:00:02Z',
          },
          {
            'role': 'assistant',
            'content': 'Done!',
            'timestamp': '2026-08-20T12:00:04Z',
          },
        ],
      };

      final data = TranscriptData.fromJson(payload);
      expect(data.sessionId, equals('claude-code:local:123'));
      expect(data.title, equals('Feature Work'));
      expect(data.messages.length, equals(3));
      expect(data.messages[0].isUser, isTrue);
      expect(data.messages[1].toolCalls, equals(['Bash']));
      expect(data.messages[2].content, equals('Done!'));
    });

    test('TranscriptData.fromRawMarkdown fallback parser', () {
      const rawMd = '''
# Session Transcript — Test

### 👤 User (2026-08-20 18:00:00)

Please refactor this method

---

### 🤖 Assistant (2026-08-20 18:00:05)

Refactoring complete.

---
''';
      final parsed = TranscriptData.fromRawMarkdown(
        sessionId: 'test',
        agent: 'claude',
        title: 'Test',
        markdown: rawMd,
      );

      expect(parsed.messages.length, equals(2));
      expect(parsed.messages[0].isUser, isTrue);
      expect(parsed.messages[0].content, equals('Please refactor this method'));
      expect(parsed.messages[1].isAssistant, isTrue);
      expect(parsed.messages[1].content, equals('Refactoring complete.'));
    });
  });

  group('SubagentInfo Model Tests', () {
    test('SubagentInfo.fromJson parses all fields correctly', () {
      final json = {
        'id': 'sub-123',
        'name': 'Researcher',
        'role': 'research',
        'prompt': 'Analyze codebase architecture',
        'state': 'running',
        'started_at': '2026-09-18T10:00:00.000Z',
      };

      final sub = SubagentInfo.fromJson(json);
      expect(sub.id, equals('sub-123'));
      expect(sub.name, equals('Researcher'));
      expect(sub.role, equals('research'));
      expect(sub.prompt, equals('Analyze codebase architecture'));
      expect(sub.state, equals('running'));
      expect(sub.isRunning, isTrue);
      expect(sub.displayName, equals('Researcher'));
      expect(sub.displayRole, equals('research'));
    });

    test('SubagentInfo display getters handle fallbacks', () {
      final sub1 = SubagentInfo(
        id: 'sub-1',
        name: '',
        role: 'tester',
        startedAt: DateTime.now(),
      );
      expect(sub1.displayName, equals('tester'));
      expect(sub1.displayRole, isNull);

      final sub2 = SubagentInfo(
        id: 'sub-2',
        name: 'Worker',
        role: 'Worker',
        startedAt: DateTime.now(),
      );
      expect(sub2.displayName, equals('Worker'));
      expect(sub2.displayRole, isNull); // role == name

      final sub3 = SubagentInfo(
        id: 'sub-3',
        name: '',
        role: null,
        startedAt: DateTime.now(),
      );
      expect(sub3.displayName, equals('Subagent'));
    });

    test('SubagentInfo.toJson and copyWith round-trip', () {
      final sub = SubagentInfo(
        id: 'sub-456',
        name: 'Agent X',
        role: 'general',
        prompt: 'Do tasks',
        state: 'completed',
        startedAt: DateTime.parse('2026-09-18T12:00:00Z'),
      );

      expect(sub.isRunning, isFalse);
      final json = sub.toJson();
      expect(json['id'], equals('sub-456'));
      expect(json['state'], equals('completed'));

      final updated = sub.copyWith(state: 'running', prompt: 'New prompt');
      expect(updated.isRunning, isTrue);
      expect(updated.prompt, equals('New prompt'));
      expect(updated.id, equals('sub-456'));
    });
  });

  group('Session Running Subagents Tests', () {
    test('Session.fromJson parses running_subagents', () {
      final json = {
        'id': 'sess-1',
        'agent': 'claude-code',
        'host': 'local',
        'native_id': 'native-1',
        'cwd': '/tmp',
        'state': 1,
        'started_at': '2026-09-18T10:00:00Z',
        'last_event_at': '2026-09-18T10:05:00Z',
        'running_subagents': 4,
      };

      final session = Session.fromJson(json);
      expect(session.runningSubagents, equals(4));

      final serialized = session.toJson();
      expect(serialized['running_subagents'], equals(4));

      final copied = session.copyWith(runningSubagents: 0);
      expect(copied.runningSubagents, equals(0));
    });

    test('Session defaults runningSubagents to 0 if absent', () {
      final json = {
        'id': 'sess-2',
        'agent': 'antigravity',
        'host': 'macbook',
        'native_id': 'native-2',
        'cwd': '/tmp',
        'state': 1,
        'started_at': '2026-09-18T10:00:00Z',
        'last_event_at': '2026-09-18T10:05:00Z',
      };

      final session = Session.fromJson(json);
      expect(session.runningSubagents, equals(0));
    });
  });

  group('TranscriptData User Message Deduplication Tests', () {
    test(
        'TranscriptData.fromJson deduplicates consecutive identical user messages',
        () {
      final now = DateTime.now();
      final json = {
        'session_id': 'sess-test',
        'agent': 'claude-code',
        'title': 'Test Session',
        'messages': [
          {
            'role': 'user',
            'content': 'I have a set of PRs to review:\nhttps://github.com/...',
            'timestamp': now.toIso8601String(),
          },
          {
            'role': 'user',
            'content': 'I have a set of PRs to review:\nhttps://github.com/...',
            'timestamp':
                now.add(const Duration(milliseconds: 1200)).toIso8601String(),
          },
          {
            'role': 'assistant',
            'content': 'I will review the PRs now.',
            'timestamp': now.add(const Duration(seconds: 3)).toIso8601String(),
          },
        ],
      };

      final transcript = TranscriptData.fromJson(json);
      expect(transcript.messages.length, equals(2));
      expect(transcript.messages[0].role, equals('user'));
      expect(transcript.messages[1].role, equals('assistant'));
    });

    test('TranscriptData.fromJson keeps separate distinct user messages', () {
      final now = DateTime.now();
      final json = {
        'session_id': 'sess-test',
        'agent': 'claude-code',
        'title': 'Test Session',
        'messages': [
          {
            'role': 'user',
            'content': 'Prompt A',
            'timestamp': now.toIso8601String(),
          },
          {
            'role': 'user',
            'content': 'Prompt B',
            'timestamp': now.add(const Duration(seconds: 1)).toIso8601String(),
          },
        ],
      };

      final transcript = TranscriptData.fromJson(json);
      expect(transcript.messages.length, equals(2));
      expect(transcript.messages[0].content, equals('Prompt A'));
      expect(transcript.messages[1].content, equals('Prompt B'));
    });

    test(
        'TranscriptData.fromRawMarkdown deduplicates consecutive identical user messages',
        () {
      const rawMarkdown = '''
### 👤 User (10:00 AM)
I have a set of PRs to review:
https://github.com/test

---
### 👤 User (10:00 AM)
I have a set of PRs to review:
https://github.com/test

---
### 🤖 Assistant (10:01 AM)
Understood.
''';

      final transcript = TranscriptData.fromRawMarkdown(
        sessionId: 'sess-1',
        agent: 'claude-code',
        title: 'Review PRs',
        markdown: rawMarkdown,
      );

      expect(transcript.messages.length, equals(2));
      expect(transcript.messages[0].role, equals('user'));
      expect(transcript.messages[1].role, equals('assistant'));
    });
  });

  group('TreeNode and NodeHostPath Models', () {
    test('NodeHostPath fromJson and toJson round-trip', () {
      final json = {
        'node_path': 'Modemobile/NGL/ngl-ios',
        'host': 'air.local',
        'project_dir': '/Users/dev4u/Work/ngl-ios',
        'git_remote': 'https://github.com/modemobile/ngl-ios.git',
        'updated_at': '2026-11-04T07:00:00Z',
      };
      final hostPath = NodeHostPath.fromJson(json);
      expect(hostPath.nodePath, equals('Modemobile/NGL/ngl-ios'));
      expect(hostPath.host, equals('air.local'));
      expect(hostPath.projectDir, equals('/Users/dev4u/Work/ngl-ios'));
      expect(
        hostPath.gitRemote,
        equals('https://github.com/modemobile/ngl-ios.git'),
      );

      final out = hostPath.toJson();
      expect(out['node_path'], equals('Modemobile/NGL/ngl-ios'));
      expect(out['host'], equals('air.local'));
      expect(out['project_dir'], equals('/Users/dev4u/Work/ngl-ios'));
    });

    test('TreeNode fromJson and toJson round-trip with hostPaths', () {
      final json = {
        'path': 'Modemobile/NGL/ngl-ios',
        'project_dir': '/Users/dev4u/Work/ngl-ios',
        'git_url': 'git@github.com:modemobile/ngl-ios.git',
        'created_at': '2026-11-04T07:00:00Z',
        'updated_at': '2026-11-04T08:00:00Z',
        'host_paths': [
          {
            'node_path': 'Modemobile/NGL/ngl-ios',
            'host': 'air.local',
            'project_dir': '/Users/dev4u/Work/ngl-ios',
            'git_remote': 'git@github.com:modemobile/ngl-ios.git',
          },
        ],
      };
      final node = TreeNode.fromJson(json);
      expect(node.path, equals('Modemobile/NGL/ngl-ios'));
      expect(node.hostPaths.length, equals(1));
      expect(node.hostPaths[0].host, equals('air.local'));

      final out = node.toJson();
      expect(out['path'], equals('Modemobile/NGL/ngl-ios'));
      expect((out['host_paths'] as List).length, equals(1));
    });
  });

  group('WorkTask and Deliverable Models', () {
    test('WorkTask fromJson and toJson round-trip', () {
      final json = {
        'id': 'TASK-101',
        'title': 'Implement Phase 5 Mobile Alignment',
        'status': 'REVIEW',
        'substatus': 'approved',
        'group_name': 'Personal',
        'project_name': 'Ackbar',
        'notes': 'All tests passing',
        'created_at': '2026-11-04T07:00:00Z',
        'updated_at': '2026-11-04T08:00:00Z',
        'external_refs': [
          {
            'task_id': 'TASK-101',
            'tracker': 'linear',
            'ref_key': 'NGL-409',
            'url': 'https://linear.app/issue/NGL-409',
          },
        ],
        'deliverables': [
          {
            'id': 'd-1',
            'task_id': 'TASK-101',
            'kind': 'doc',
            'title': 'Design Spec',
            'url': 'https://docs.google.com/document/d/xyz',
            'provider': 'gdocs',
            'content_md': '',
            'created_at': '2026-11-04T07:10:00Z',
          },
          {
            'id': 'd-2',
            'task_id': 'TASK-101',
            'kind': 'markdown',
            'title': 'Implementation Plan',
            'url': '',
            'content_md': '# Plan\n- Step 1\n- Step 2',
            'created_at': '2026-11-04T07:20:00Z',
          },
        ],
        'workers': [
          {
            'task_id': 'TASK-101',
            'host': 'primary.local',
            'session_id': 'sess-123',
            'agent': 'claude-code',
            'state': 'working',
            'assigned_at': '2026-11-04T07:05:00Z',
          },
        ],
      };

      final task = WorkTask.fromJson(json);
      expect(task.id, equals('TASK-101'));
      expect(task.title, equals('Implement Phase 5 Mobile Alignment'));
      expect(task.status, equals('REVIEW'));
      expect(task.substatus, equals('approved'));
      expect(task.groupName, equals('Personal'));
      expect(task.projectName, equals('Ackbar'));
      expect(task.externalRefs.length, equals(1));
      expect(task.externalRefs[0].refKey, equals('NGL-409'));
      expect(task.deliverables.length, equals(2));
      expect(task.deliverables[0].isUrl, isTrue);
      expect(task.deliverables[0].isMarkdown, isFalse);
      expect(task.deliverables[0].providerDisplayName, equals('Google Docs'));
      expect(task.deliverables[1].isMarkdown, isTrue);
      expect(task.deliverables[1].isUrl, isFalse);
      expect(task.workers.length, equals(1));
      expect(task.workers[0].host, equals('primary.local'));

      final out = task.toJson();
      expect(out['id'], equals('TASK-101'));
      expect(out['status'], equals('REVIEW'));
      expect((out['deliverables'] as List).length, equals(2));
    });
  });

  group('Session Phase 5 Properties', () {
    test(
        'Session parses and serializes isSupervisor, currentTaskId, isDone, isLater, gitRemote',
        () {
      final json = {
        'id': 'sup-1',
        'agent': 'claude-code',
        'host': 'local',
        'native_id': 'nat-1',
        'cwd': '/Users/dev4u/Personal/ackbar',
        'node_path': 'Personal/Ackbar',
        'name': 'Supervisor Main',
        'custom_title': 'Supervisor Main',
        'first_prompt': 'Hello',
        'last_prompt': 'Hello',
        'state': 3,
        'activity': 'idle',
        'started_at': '2026-11-04T07:00:00Z',
        'last_event_at': '2026-11-04T07:00:00Z',
        'managed': true,
        'engine_type': 'headless',
        'is_supervisor': true,
        'current_task_id': 'TASK-101',
        'is_done': true,
        'is_later': false,
        'git_remote': 'git@github.com:org/repo.git',
      };

      final session = Session.fromJson(json);
      expect(session.isSupervisor, isTrue);
      expect(session.currentTaskId, equals('TASK-101'));
      expect(session.isDone, isTrue);
      expect(session.isLater, isFalse);
      expect(session.gitRemote, equals('git@github.com:org/repo.git'));

      final out = session.toJson();
      expect(out['is_supervisor'], isTrue);
      expect(out['current_task_id'], equals('TASK-101'));
      expect(out['is_done'], isTrue);
      expect(out['is_later'], isFalse);
      expect(out['git_remote'], equals('git@github.com:org/repo.git'));

      final copied = session.copyWith(
        isSupervisor: false,
        currentTaskId: 'TASK-202',
        isLater: true,
      );
      expect(copied.isSupervisor, isFalse);
      expect(copied.currentTaskId, equals('TASK-202'));
      expect(copied.isLater, isTrue);
      expect(copied.isDone, isTrue);
    });

    test('Session resolved_model serialization and copyWith', () {
      final json = {
        'id': 'sess-res-1',
        'agent': 'claude-code',
        'host': 'local',
        'native_id': 'uuid-res-1',
        'cwd': '/work',
        'state': 1,
        'started_at': '2026-11-15T00:00:00Z',
        'last_event_at': '2026-11-15T00:00:00Z',
        'engine_type': 'headless',
        'resolved_model': 'claude-fable-5-1',
      };

      final session = Session.fromJson(json);
      expect(session.resolvedModel, equals('claude-fable-5-1'));
      expect(session.toJson()['resolved_model'], equals('claude-fable-5-1'));

      final updated = session.copyWith(resolvedModel: 'claude-opus-5-5');
      expect(updated.resolvedModel, equals('claude-opus-5-5'));
    });

    test(
        'Session.formatModelLabel formats catalogs, aliases, and strips bracket suffix',
        () {
      expect(
        Session.formatModelLabel('gemini-4-carbon-medium', 'antigravity'),
        equals('Gemini 4 Carbon (Medium)'),
      );
      expect(
        Session.formatModelLabel('gemini-4-hydrogen-xhigh', 'antigravity'),
        equals('Gemini 4 Hydrogen (XHigh)'),
      );
      expect(
        Session.formatModelLabel('gemini-4-neon-xhigh', 'antigravity'),
        equals('Gemini 4 Neon (XHigh)'),
      );
      expect(
        Session.formatModelLabel('gemini-4-neon-high', 'antigravity'),
        equals('Gemini 4 Neon (High)'),
      );
      expect(
        Session.formatModelLabel('gemini-4-neon-medium', 'antigravity'),
        equals('Gemini 4 Neon (Medium)'),
      );
      expect(
        Session.formatModelLabel('gemini-4-neon-low', 'antigravity'),
        equals('Gemini 4 Neon (Low)'),
      );
      expect(
        Session.defaultModelsForAgent('antigravity').map((m) => m.id).toList(),
        containsAll([
          'gemini-4-neon-xhigh',
          'gemini-4-neon-high',
          'gemini-4-neon-medium',
          'gemini-4-neon-low',
        ]),
      );
      expect(
        Session.formatModelLabel('gemini-pro-orchestrator', 'antigravity'),
        equals('Orchestrator (Carbon)'),
      );
      expect(
        Session.formatModelLabel(
          'gemini-pro-orchestrator-argon',
          'antigravity',
        ),
        equals('Orchestrator (Argon)'),
      );
      expect(
        Session.formatModelLabel('claude-opus-5-5-high', 'antigravity'),
        equals('Claude Opus 5.5 (High)'),
      );
      expect(
        Session.formatModelLabel('claude-fable-5-1[1m]', 'claude-code'),
        equals('Claude Fable 5.1'),
      );
      expect(
        Session.formatModelLabel('claude-fable-5-2', 'claude-code'),
        equals('Claude Fable 5.2'),
      );
      expect(
        Session.formatModelLabel('claude-fable-5-2-xhigh', 'claude-code'),
        equals('Claude Fable 5.2 (XHigh)'),
      );
      expect(
        Session.formatModelLabel('claude-haiku-5-5', 'claude-code'),
        equals('Claude Haiku 5.5'),
      );
      expect(
        Session.formatModelLabel('claude-haiku-5-5-high', 'claude-code'),
        equals('Claude Haiku 5.5 (High)'),
      );
      expect(
        Session.formatModelLabel('claude-fable-5-3', 'claude-code'),
        equals('Claude Fable 5.3'),
      );
      expect(
        Session.formatModelLabel('claude-opus-5-6', 'claude-code'),
        equals('Claude Opus 5.6'),
      );
      expect(
        Session.formatModelLabel('claude-opus-4-7', 'claude-code'),
        equals('Claude Opus 4.7'),
      );
      expect(
        Session.formatModelLabel('claude-opus-4-7-20260101', 'claude-code'),
        equals('Claude Opus 4.7'),
      );
      expect(
        Session.formatModelLabel('claude-haiku-4-5-20251001', 'claude-code'),
        equals('Claude Haiku 4.5'),
      );
      expect(
        Session.formatModelLabel('claude-opus-6-0', 'claude-code'),
        equals('Claude Opus 6.0'),
      );
      expect(
        Session.formatModelLabel('claude-fable-5-3-xhigh', 'claude-code'),
        equals('Claude Fable 5.3 (XHigh)'),
      );
      expect(
        Session.formatModelLabel('claude-opus-4-20250514', 'claude-code'),
        isNot(equals('Claude Opus 4.20250514')),
      );
      expect(
        Session.defaultModelsForAgent('claude-code').map((m) => m.id).toList(),
        containsAll([
          'claude-fable-5-2',
          'claude-fable-5-1',
          'claude-haiku-5-5',
        ]),
      );
      expect(
        Session.formatModelLabel('opus', 'claude-code'),
        equals('Claude Opus'),
      );
      expect(
        Session.formatModelLabel('sonnet', 'claude-code'),
        equals('Claude Sonnet'),
      );
      expect(
        Session.formatModelLabel('haiku', 'claude-code'),
        equals('Claude Haiku'),
      );
      expect(
        Session.formatModelLabel('opusplan', 'claude-code'),
        equals('Claude Opus (Plan)'),
      );
      expect(
        Session.formatModelLabel('sonnet-3-7', 'claude-code'),
        equals('sonnet-3-7'),
      );
      expect(
        Session.formatModelLabel('', 'claude-code'),
        equals('Default Model'),
      );

      final dynamicSuggestions = [
        {'id': 'custom-id', 'label': 'Custom Model Label'},
      ];
      expect(
        Session.formatModelLabel(
          'custom-id',
          'claude-code',
          dynamicSuggestions,
        ),
        equals('Custom Model Label'),
      );
    });
  });
}
