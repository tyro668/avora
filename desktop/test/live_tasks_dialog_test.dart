import 'dart:convert';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:avora_ui/i18n.dart';
import 'package:avora_ui/live_tasks_dialog.dart';
import 'package:avora_ui/main.dart';
import 'package:avora_ui/native_api.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shadcn_flutter/shadcn_flutter.dart';

import 'connection_dialog_scroll_test.dart' as conn;

Map<String, dynamic> _baseStatus({required int runningTasks}) => {
  'protocol': 'lmbp',
  'device_name': 'MacBook-Pro',
  'audit': true,
  'paired': true,
  'running_tasks': runningTasks,
  'max_concurrency': 4,
  'connections_total': 1,
  'connections_online': 1,
  'pairing_state': 'idle',
  'pairing_error': '',
  'pair_id': '',
  'connections': [
    {
      'id': 'b_1',
      'saas_name': '九思助理',
      'issuer': 'https://gw.example.com',
      'tenant': 'sophron',
      'device_id': 'dev_1',
      'display_url': 'https://chat.example.com',
      'state': 'online',
      'connected': true,
      'remote_connected': true,
      'gateway_connected': true,
      'discovery': 'ok',
      'transport': 'wss',
      'e2ee': true,
      'running_tasks': runningTasks,
      'max_concurrency': 4,
      'allow': ['*'],
      'paused': false,
      'last_error': '',
    },
  ],
};

Future<void> _maybeShot(WidgetTester t, String name) async {
  expect(t.takeException(), isNull, reason: '$name: no exception/overflow');
  final dir = Platform.environment['UI_SHOTS_DIR'];
  if (dir == null || dir.isEmpty) return;
  for (final e in find.byType(Image).evaluate()) {
    await t.runAsync(() => precacheImage((e.widget as Image).image, e));
  }
  await t.pump();
  final ro = t.renderObject<RenderRepaintBoundary>(
    find.byType(RepaintBoundary).first,
  );
  final data = await t.runAsync(() async {
    final img = await ro.toImage();
    final bytes = await img.toByteData(format: ui.ImageByteFormat.png);
    img.dispose();
    return bytes;
  });
  Directory(dir).createSync(recursive: true);
  File('$dir/$name.png').writeAsBytesSync(data!.buffer.asUint8List());
}

void main() {
  setUpAll(conn.loadFonts);
  setUp(() {
    final m = TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    for (final ch in ['window_manager', 'avora/tray']) {
      m.setMockMethodCallHandler(MethodChannel(ch), (_) async => null);
    }
  });
  tearDown(() {
    NativeApi.debugTransport = null;
    NativeApi.debugGate = null;
  });

  test('连接重试期间保留已收到的正文，后续增量恢复生成状态', () {
    final task = LiveTaskState.fromSnapshot({
      'started_at': 1000,
      'delta': 'A',
      'next_offset': 1,
    });
    task.applySnapshot({
      'connection_phase': 'retrying',
      'offset': 1,
      'next_offset': 1,
    });
    expect(task.phaseAt(2000), LiveTaskPhase.retrying);
    expect(task.previewSnippet(2000), '连接重试中…');
    expect(task.text, 'A');
    task.applySnapshot({'delta': 'B', 'offset': 1, 'next_offset': 2});
    expect(task.phaseAt(2100), LiveTaskPhase.generating);
    expect(task.text, 'AB');
    task.applySnapshot({'status': 'cancelled', 'connection_phase': 'retrying'});
    expect(task.phaseAt(2500), isNull);
  });

  test('任务阶段按任务开始时间计算，生成和终态优先于推理信号', () {
    final task = LiveTaskState.fromSnapshot({'started_at': 1000});
    expect(task.phaseAt(3999), LiveTaskPhase.waiting);
    expect(task.phaseAt(4000), LiveTaskPhase.processing);
    expect(task.phaseAt(60000), LiveTaskPhase.processing);
    task.applySnapshot({'thought_started': true});
    expect(task.phaseAt(60000), LiveTaskPhase.thinking);
    expect(task.hasAnyOutput, isFalse);

    for (final output in [
      {'delta': 'answer'},
      {
        'tool_calls': [
          <String, dynamic>{'name': 'lookup'},
        ],
      },
      {'raw_delta': '{"text":'},
    ]) {
      final producing = LiveTaskState.fromSnapshot({
        'thought_started': true,
        'thought_delta': 'summary',
        ...output,
      });
      expect(producing.phaseAt(60000), LiveTaskPhase.generating);
    }
    for (final status in ['done', 'error', 'cancelled']) {
      task.applySnapshot({'status': status, 'thought_started': true});
      expect(task.phaseAt(60000), isNull);
    }
  });

  testWidgets('无推理文本时，列表、详情和状态标记保持一致', (t) async {
    t.view.physicalSize = const Size(1200, 780);
    t.view.devicePixelRatio = 1.0;
    addTearDown(() {
      t.view.resetPhysicalSize();
      t.view.resetDevicePixelRatio();
    });
    final task = <String, dynamic>{
      'task_id': 'hidden',
      'model': 'test-model',
      'adapter_type': 'openai_compatible',
      'started_at': DateTime.now().millisecondsSinceEpoch,
      'status': 'running',
    };
    var seq = 0;
    NativeApi.debugTransport = (req) => {
      'seq': ++seq,
      'changed': true,
      'tasks': [task],
    };
    await t.pumpWidget(
      ShadcnApp(
        locale: appLocale,
        supportedLocales: AppLocalizations.supportedLocales,
        localizationsDelegates: appDelegates,
        theme: appLightTheme(),
        home: const Center(child: LiveTasksDialog()),
      ),
    );

    Future<void> checkPhase(String label) async {
      await t.pump(const Duration(milliseconds: 150));
      await t.pump();
      expect(find.text(label), findsOneWidget);
      expect(find.text('$label…'), findsNWidgets(2));
      expect(find.byKey(const ValueKey('live-task-thought-box')), findsNothing);
    }

    await checkPhase('等待响应');
    task['connection_phase'] = 'connecting';
    await checkPhase('连接中');
    task['connection_phase'] = 'processing';
    await checkPhase('模型处理中');
    task['connection_phase'] = 'retrying';
    await checkPhase('连接重试中');
    task.remove('connection_phase');
    task['started_at'] = DateTime.now().millisecondsSinceEpoch - 5000;
    await checkPhase('模型处理中');
    task['thought_started'] = true;
    await checkPhase('思考中');
    task['delta'] = '正文';
    await t.pump(const Duration(milliseconds: 150));
    await t.pump();
    expect(find.text('生成中'), findsOneWidget);
    expect(find.text('思考中…'), findsNothing);
    expect(find.byKey(const ValueKey('live-task-output-text')), findsOneWidget);
    await t.pumpWidget(const SizedBox());
  });

  testWidgets('左右分栏实时任务弹窗：执行中/最近完成分组、增量流式输出与切换', (t) async {
    t.view.physicalSize = const Size(1200, 780);
    t.view.devicePixelRatio = 1.0;
    addTearDown(() {
      t.view.resetPhysicalSize();
      t.view.resetDevicePixelRatio();
    });

    var runningTasks = 0;
    var pollStep = 0;
    final recordedOffsets = <Map<String, int>>[];

    final nowMs = DateTime.now().millisecondsSinceEpoch;
    const task1Thought = '准备核对本月的销售数据。';
    final task1FullSteps = [
      '',
      '第一段回答：正在分析数据',
      '第一段回答：正在分析数据，已完成 50%',
      '第一段回答：正在分析数据，已完成 50%，全部推理完成。',
    ];
    const task2Thought = '先检查销售表的字段定义，准备调用 query_sales 工具。';
    const task2Raw =
        '{"text":"","tool_calls":[{"name":"query_sales","arguments":{"month":"2026-11"}}]}';
    const task0Text = '已完成上一轮表结构读取。';

    NativeApi.debugTransport = (req) {
      switch (req['action']) {
        case 'start':
          return <String, dynamic>{};
        case 'status':
          return _baseStatus(runningTasks: runningTasks);
        case 'list_adapters':
          return {'adapters': <Map<String, dynamic>>[]};
        case 'usage_stats':
          return {'buckets': <Map<String, dynamic>>[]};
        case 'backends':
          return <Map<String, dynamic>>[];
        case 'live_tasks':
          final rawOffsets = (req['offsets'] as Map?) ?? const {};
          final offsets = <String, int>{
            for (final e in rawOffsets.entries)
              '${e.key}': (e.value as num).toInt(),
          };
          final rawThoughtOffsets =
              (req['thought_offsets'] as Map?) ?? const {};
          final thoughtOffsets = <String, int>{
            for (final e in rawThoughtOffsets.entries)
              '${e.key}': (e.value as num).toInt(),
          };
          final rawDraftOffsets = (req['raw_offsets'] as Map?) ?? const {};
          final draftOffsets = <String, int>{
            for (final e in rawDraftOffsets.entries)
              '${e.key}': (e.value as num).toInt(),
          };
          recordedOffsets.add(offsets);

          final step = pollStep.clamp(0, task1FullSteps.length - 1);
          final text1 = task1FullSteps[step];
          final bytes1 = utf8.encode(text1);
          final off1 = (offsets['b_1\x00task_1'] ?? 0).clamp(0, bytes1.length);
          final delta1 = utf8.decode(bytes1.sublist(off1));
          final thoughtOff1 = thoughtOffsets['b_1\x00task_1'] ?? 0;

          final t2ThoughtBytes = utf8.encode(task2Thought);
          final t2ThoughtOff = (thoughtOffsets['b_1\x00task_2'] ?? 0).clamp(
            0,
            t2ThoughtBytes.length,
          );
          final t2ThoughtDelta = utf8.decode(
            t2ThoughtBytes.sublist(t2ThoughtOff),
          );

          final t2RawBytes = utf8.encode(task2Raw);
          final t2RawOff = (draftOffsets['b_1\x00task_2'] ?? 0).clamp(
            0,
            t2RawBytes.length,
          );
          final t2RawDelta = utf8.decode(t2RawBytes.sublist(t2RawOff));

          final bytes0 = utf8.encode(task0Text);
          final off0 = (offsets['b_1\x00task_0'] ?? 0).clamp(0, bytes0.length);
          final delta0 = utf8.decode(bytes0.sublist(off0));

          final done = step == task1FullSteps.length - 1;
          pollStep++;
          return {
            'seq': pollStep,
            'changed': true,
            'tasks': [
              {
                'key': 'b_1\x00task_0',
                'task_id': 'task_0',
                'connection_id': 'b_1',
                'saas_name': '九思助理',
                'adapter_id': 'grok_1',
                'scheme_name': 'grok-4.7',
                'adapter_type': 'grok_build',
                'model': 'grok-4.7-build-fast',
                'status': 'done',
                'started_at': nowMs - 18000,
                'finished_at': nowMs - 12000,
                'offset': off0,
                'next_offset': bytes0.length,
                'total_bytes': bytes0.length,
                'delta': delta0,
                'finish_reason': 'stop',
              },
              {
                'key': 'b_1\x00task_1',
                'task_id': 'task_1',
                'connection_id': 'b_1',
                'saas_name': '九思助理',
                'adapter_id': 'openai_1',
                'scheme_name': 'deepseek-flash',
                'adapter_type': 'openai_compatible',
                'model': 'deepseek-flash',
                'status': done ? 'done' : 'running',
                'started_at': nowMs - 1000, // newest running -> selected first
                if (done) 'finished_at': nowMs,
                'offset': off1,
                'next_offset': bytes1.length,
                'total_bytes': bytes1.length,
                'delta': delta1,
                'thought_offset': thoughtOff1,
                'thought_next_offset': utf8.encode(task1Thought).length,
                'thought_delta': thoughtOff1 == 0 ? task1Thought : '',
                if (done) 'finish_reason': 'stop',
                if (done) 'prompt_tokens': 320,
                if (done) 'completion_tokens': 88,
              },
              {
                'key': 'b_1\x00task_2',
                'task_id': 'task_2',
                'connection_id': 'b_1',
                'saas_name': '九思助理',
                'adapter_id': 'grok_1',
                'scheme_name': 'grok-4.7',
                'adapter_type': 'grok_build',
                'model': 'grok-4.7-build-fast',
                'status': 'running',
                'started_at': nowMs - 4000,
                'offset': 0,
                'next_offset': 0,
                'total_bytes': 0,
                'delta': '',
                'thought_offset': t2ThoughtOff,
                'thought_next_offset': t2ThoughtBytes.length,
                'thought_delta': t2ThoughtDelta,
                'raw_offset': t2RawOff,
                'raw_next_offset': t2RawBytes.length,
                'raw_delta': t2RawDelta,
              },
            ],
          };
        default:
          return <String, dynamic>{};
      }
    };

    // 1. 0 running tasks: plain text, not clickable.
    await t.pumpWidget(const ProxyApp());
    await t.pump(const Duration(milliseconds: 50));
    expect(find.text('0 个任务'), findsOneWidget);
    expect(find.byKey(const ValueKey('running-tasks-button')), findsNothing);

    // 2. Tasks start running -> status bar updates to clickable pill.
    runningTasks = 2;
    await t.pump(const Duration(seconds: 2));
    await t.pump(const Duration(milliseconds: 50));
    expect(find.text('2 个任务'), findsOneWidget);
    expect(find.byKey(const ValueKey('running-tasks-button')), findsOneWidget);

    // 3. Open dialog -> master-detail sidebar shows grouped sections.
    await t.tap(find.byKey(const ValueKey('running-tasks-button')));
    await t.pump();
    await t.pump(const Duration(milliseconds: 50));
    expect(find.text('实时任务输出'), findsOneWidget);
    expect(find.byKey(const ValueKey('live-tasks-sidebar')), findsOneWidget);
    expect(find.text('执行中'), findsOneWidget);
    expect(find.text('最近完成'), findsOneWidget);
    // Sidebar preview snippet distinguishes consecutive same-scheme tasks.
    expect(find.text('已完成上一轮表结构读取。'), findsOneWidget);
    expect(find.text('等待响应…'), findsNothing);
    expect(find.text('思考中'), findsOneWidget);
    expect(find.text('思考中（仅本机预览）'), findsOneWidget);
    expect(
      find.byKey(const ValueKey('live-task-thought-text')),
      findsOneWidget,
    );
    expect(find.textContaining(task1Thought, findRichText: true), findsWidgets);
    await _maybeShot(t, '18_openai_thinking');

    await t.pump(const Duration(milliseconds: 150));
    await t.pump();
    expect(find.text('思考中（仅本机预览）'), findsNothing);
    expect(find.text('生成中'), findsOneWidget);
    expect(find.text('思考过程（仅本机预览）'), findsOneWidget);
    expect(find.textContaining(task1Thought, findRichText: true), findsWidgets);
    expect(
      find.textContaining('第一段回答：正在分析数据', findRichText: true),
      findsWidgets,
    );
    expect(
      find.byKey(const ValueKey('live-task-status-running')),
      findsOneWidget,
    );

    // 4. Advance poll -> incremental UTF-8 delta appends cleanly.
    await t.pump(const Duration(milliseconds: 150));
    await t.pump();
    expect(
      find.textContaining('第一段回答：正在分析数据，已完成 50%', findRichText: true),
      findsWidgets,
    );
    expect(
      recordedOffsets.last['b_1\x00task_1'],
      utf8.encode(task1FullSteps[1]).length,
    );

    // 5. Next poll -> task_1 finishes with usage badge while staying selected.
    await t.pump(const Duration(milliseconds: 150));
    await t.pump();
    expect(
      find.textContaining('第一段回答：正在分析数据，已完成 50%，全部推理完成。', findRichText: true),
      findsWidgets,
    );
    expect(find.byKey(const ValueKey('live-task-status-done')), findsOneWidget);
    expect(find.textContaining('输入 320 · 输出 88 tokens'), findsOneWidget);

    // 6. Switch sidebar item to task_2 -> shows local-only thought & raw structured preview.
    await t.tap(find.byKey(const ValueKey('live-task-item-task_2')));
    await t.pump(const Duration(milliseconds: 50));
    expect(find.byKey(const ValueKey('live-task-thought-box')), findsOneWidget);
    expect(
      find.textContaining('先检查销售表的字段定义', findRichText: true),
      findsWidgets,
    );
    expect(find.byKey(const ValueKey('live-task-raw-box')), findsOneWidget);
    expect(
      find.textContaining('query_sales', findRichText: true),
      findsWidgets,
    );
    await _maybeShot(t, '17_live_tasks');

    // 7. Close dialog cleanly.
    await t.tap(find.text('关闭'));
    await t.pumpAndSettle();
    expect(find.text('实时任务输出'), findsNothing);

    await t.pumpWidget(const SizedBox());
    await t.pump();
  });
}
