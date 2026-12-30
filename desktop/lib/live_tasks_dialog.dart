import 'dart:async';

import 'package:flutter/services.dart';
import 'package:shadcn_flutter/shadcn_flutter.dart';

import 'i18n.dart';
import 'app_dialog.dart';
import 'native_api.dart';
import 'tokens.dart';
import 'ui_kit.dart';

class LiveToolCallView {
  const LiveToolCallView({
    required this.index,
    required this.id,
    required this.name,
    required this.arguments,
  });

  final int index;
  final String id;
  final String name;
  final String arguments;

  factory LiveToolCallView.fromJson(Map<String, dynamic> m) => LiveToolCallView(
    index: (m['index'] as num?)?.toInt() ?? 0,
    id: '${m['id'] ?? ''}',
    name: '${m['name'] ?? ''}',
    arguments: '${m['arguments'] ?? ''}',
  );
}

enum LiveTaskPhase {
  connecting,
  retrying,
  waiting,
  processing,
  thinking,
  generating;

  String get label => switch (this) {
    connecting => l10n.connecting,
    retrying => l10n.retryingConnection,
    waiting => l10n.waitingForResponse,
    processing => l10n.modelProcessing,
    thinking => l10n.thinking,
    generating => l10n.generating,
  };
}

class LiveTaskState {
  LiveTaskState({
    required this.key,
    required this.taskId,
    required this.connectionId,
    required this.saasName,
    required this.adapterId,
    required this.schemeName,
    required this.adapterType,
    required this.model,
    required this.status,
    required this.startedAt,
    this.finishedAt = 0,
    this.offset = 0,
    this.thoughtOffset = 0,
    this.rawOffset = 0,
    this.totalBytes = 0,
    this.truncated = false,
    this.text = '',
    this.thoughtStarted = false,
    this.thought = '',
    this.raw = '',
    this.toolCalls = const [],
    this.finishReason = '',
    this.error = '',
    this.promptTokens = 0,
    this.completionTokens = 0,
  });

  final String key;
  final String taskId;
  final String connectionId;
  final String saasName;
  final String adapterId;
  final String schemeName;
  final String adapterType;
  final String model;
  String status;
  int startedAt;
  int finishedAt;
  int offset;
  int thoughtOffset;
  int rawOffset;
  int totalBytes;
  bool truncated;
  String text;
  LiveTaskPhase? _connectionPhase;
  bool thoughtStarted;
  String thought;
  String raw;
  List<LiveToolCallView> toolCalls;
  String finishReason;
  String error;
  int promptTokens;
  int completionTokens;

  bool get isRunning => status == 'running';

  String get displayTitle => schemeName.isNotEmpty
      ? schemeName
      : (model.isNotEmpty ? model : adapterId);

  bool get _hasGeneratedOutput =>
      text.isNotEmpty || toolCalls.isNotEmpty || raw.isNotEmpty;

  bool get hasAnyOutput => _hasGeneratedOutput || thought.isNotEmpty;

  static const _responseWait = Duration(seconds: 3);

  LiveTaskPhase? phaseAt(int nowMs) {
    if (!isRunning) return null;
    if (_connectionPhase != null) return _connectionPhase;
    if (_hasGeneratedOutput) return LiveTaskPhase.generating;
    if (thoughtStarted || thought.isNotEmpty) return LiveTaskPhase.thinking;
    // Silence alone cannot distinguish inference from queue or network time.
    if (startedAt > 0 && nowMs - startedAt >= _responseWait.inMilliseconds) {
      return LiveTaskPhase.processing;
    }
    return LiveTaskPhase.waiting;
  }

  /// Short single-line summary used in the sidebar list so consecutive calls
  /// to the same scheme are immediately distinguishable.
  String previewSnippet(int nowMs) {
    final phase = phaseAt(nowMs);
    if (phase == LiveTaskPhase.retrying) {
      return l10n.liveProgress(phase!.label);
    }
    final trimmed = text.trim();
    if (trimmed.isNotEmpty) {
      return trimmed.replaceAll(RegExp(r'\s+'), ' ');
    }
    if (toolCalls.isNotEmpty) {
      final first = toolCalls.first.name;
      if (toolCalls.length == 1) {
        return first.isNotEmpty ? l10n.callingTool(first) : l10n.oneToolCall;
      }
      return first.isNotEmpty
          ? l10n.callingTools(first, toolCalls.length)
          : l10n.toolCallCount(toolCalls.length);
    }
    final rawTrimmed = raw.trim();
    if (rawTrimmed.isNotEmpty) {
      return l10n.previewLine(rawTrimmed.replaceAll(RegExp(r'\s+'), ' '));
    }
    final thoughtTrimmed = thought.trim();
    if (thoughtTrimmed.isNotEmpty) {
      return l10n.thinkingLine(thoughtTrimmed.replaceAll(RegExp(r'\s+'), ' '));
    }
    if (error.isNotEmpty) return error;
    if (phase != null) return l10n.liveProgress(phase.label);
    return l10n.noText;
  }

  static (String, int) _mergeDelta(
    String current,
    int currentOffset,
    int snapOffset,
    String delta,
    int? nextOffset,
  ) {
    final String nextText;
    if (snapOffset == 0) {
      nextText = delta;
    } else if (snapOffset == currentOffset) {
      nextText = delta.isNotEmpty ? '$current$delta' : current;
    } else {
      nextText = delta;
    }
    final int outOffset;
    if (nextOffset != null) {
      outOffset = nextOffset;
    } else if (snapOffset == 0) {
      outOffset = delta.length;
    } else {
      outOffset = currentOffset;
    }
    return (nextText, outOffset);
  }

  /// Applies an incremental snapshot from `live_tasks`. Returns true when new
  /// text, thought, raw preview, or tool-call content was appended.
  bool applySnapshot(Map<String, dynamic> m) {
    final prevLen = text.length + thought.length + raw.length;
    final prevTools = toolCalls.map((e) => '${e.name}:${e.arguments}').join();

    status = '${m['status'] ?? status}';
    startedAt = (m['started_at'] as num?)?.toInt() ?? startedAt;
    finishedAt = (m['finished_at'] as num?)?.toInt() ?? finishedAt;
    totalBytes = (m['total_bytes'] as num?)?.toInt() ?? totalBytes;
    _connectionPhase = switch (m['connection_phase']) {
      'connecting' => LiveTaskPhase.connecting,
      'retrying' => LiveTaskPhase.retrying,
      'processing' => LiveTaskPhase.processing,
      _ => null,
    };
    thoughtStarted = m['thought_started'] == true;
    truncated = m['truncated'] == true;
    finishReason = '${m['finish_reason'] ?? finishReason}';
    error = '${m['error'] ?? ''}';
    promptTokens = (m['prompt_tokens'] as num?)?.toInt() ?? promptTokens;
    completionTokens =
        (m['completion_tokens'] as num?)?.toInt() ?? completionTokens;

    final (nextText, nextOff) = _mergeDelta(
      text,
      offset,
      (m['offset'] as num?)?.toInt() ?? 0,
      '${m['delta'] ?? ''}',
      (m['next_offset'] as num?)?.toInt(),
    );
    text = nextText;
    offset = nextOff;

    if (m.containsKey('thought_delta') ||
        m.containsKey('thought_next_offset')) {
      final (nextThought, nextThoughtOff) = _mergeDelta(
        thought,
        thoughtOffset,
        (m['thought_offset'] as num?)?.toInt() ?? 0,
        '${m['thought_delta'] ?? ''}',
        (m['thought_next_offset'] as num?)?.toInt(),
      );
      thought = nextThought;
      thoughtOffset = nextThoughtOff;
    }

    if (m.containsKey('raw_delta') || m.containsKey('raw_next_offset')) {
      final (nextRaw, nextRawOff) = _mergeDelta(
        raw,
        rawOffset,
        (m['raw_offset'] as num?)?.toInt() ?? 0,
        '${m['raw_delta'] ?? ''}',
        (m['raw_next_offset'] as num?)?.toInt(),
      );
      raw = nextRaw;
      rawOffset = nextRawOff;
    }

    final rawTools = m['tool_calls'] as List?;
    if (rawTools != null) {
      toolCalls = rawTools
          .whereType<Map>()
          .map((e) => LiveToolCallView.fromJson(e.cast<String, dynamic>()))
          .toList();
    } else {
      toolCalls = const [];
    }

    final nextTools = toolCalls.map((e) => '${e.name}:${e.arguments}').join();
    final nextLen = text.length + thought.length + raw.length;
    return nextLen != prevLen || nextTools != prevTools;
  }

  static LiveTaskState fromSnapshot(Map<String, dynamic> m) {
    final state = LiveTaskState(
      key: '${m['key'] ?? m['task_id'] ?? ''}',
      taskId: '${m['task_id'] ?? ''}',
      connectionId: '${m['connection_id'] ?? ''}',
      saasName: '${m['saas_name'] ?? ''}',
      adapterId: '${m['adapter_id'] ?? ''}',
      schemeName: '${m['scheme_name'] ?? ''}',
      adapterType: '${m['adapter_type'] ?? ''}',
      model: '${m['model'] ?? ''}',
      status: '${m['status'] ?? 'running'}',
      startedAt: (m['started_at'] as num?)?.toInt() ?? 0,
    );
    state.applySnapshot(m);
    return state;
  }
}

/// Master-detail dialog that streams live LLM output (and local-only
/// thought / structured-draft previews) without persisting any text to disk.
class LiveTasksDialog extends StatefulWidget {
  const LiveTasksDialog({super.key});

  @override
  State<LiveTasksDialog> createState() => _LiveTasksDialogState();
}

class _LiveTasksDialogState extends State<LiveTasksDialog> {
  final Map<String, LiveTaskState> _tasksByKey = {};
  final List<String> _order = [];
  final Set<String> _collapsedThoughts = {};
  final ScrollController _outputScroll = ScrollController();
  final ScrollController _listScroll = ScrollController();

  String? _selectedKey;
  int _seq = 0;
  int _nowMs = DateTime.now().millisecondsSinceEpoch;
  bool _loading = true;
  bool _polling = false;
  bool _autoScroll = true;
  bool _copied = false;
  String? _pollError;
  int _pollErrorCount = 0;
  Timer? _pollTimer;
  Timer? _clockTimer;
  Timer? _copiedTimer;

  @override
  void initState() {
    super.initState();
    _outputScroll.addListener(_onScroll);
    _poll(initial: true);
    if (NativeApi.isNative) {
      _clockTimer = Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted && _tasksByKey.values.any((t) => t.isRunning)) {
          setState(() => _nowMs = DateTime.now().millisecondsSinceEpoch);
        }
      });
    }
  }

  @override
  void dispose() {
    _pollTimer?.cancel();
    _clockTimer?.cancel();
    _copiedTimer?.cancel();
    _outputScroll.removeListener(_onScroll);
    _outputScroll.dispose();
    _listScroll.dispose();
    super.dispose();
  }

  void _onScroll() {
    if (!_outputScroll.hasClients) return;
    final pos = _outputScroll.position;
    final distanceFromBottom = pos.maxScrollExtent - pos.pixels;
    final atBottom = distanceFromBottom <= 24;
    if (_autoScroll && distanceFromBottom > 40) {
      setState(() => _autoScroll = false);
    } else if (!_autoScroll && atBottom) {
      setState(() => _autoScroll = true);
    }
  }

  void _scrollToBottom() {
    if (!_outputScroll.hasClients) return;
    _outputScroll.jumpTo(_outputScroll.position.maxScrollExtent);
  }

  void _scheduleNextPoll() {
    if (!mounted) return;
    _pollTimer?.cancel();
    final Duration delay;
    if (_pollError != null) {
      final shift = (_pollErrorCount - 1).clamp(0, 4);
      delay = Duration(milliseconds: (500 << shift).clamp(500, 5000));
    } else {
      delay = NativeApi.isNative
          ? const Duration(milliseconds: 50)
          : const Duration(milliseconds: 120);
    }
    _pollTimer = Timer(delay, () => _poll(initial: false));
  }

  (List<LiveTaskState>, List<LiveTaskState>) _groupedTasks() {
    final running = <LiveTaskState>[];
    final recent = <LiveTaskState>[];
    for (final k in _order) {
      final task = _tasksByKey[k];
      if (task == null) continue;
      if (task.isRunning) {
        running.add(task);
      } else {
        recent.add(task);
      }
    }
    running.sort((a, b) => b.startedAt.compareTo(a.startedAt));
    recent.sort((a, b) {
      final fb = b.finishedAt > 0 ? b.finishedAt : b.startedAt;
      final fa = a.finishedAt > 0 ? a.finishedAt : a.startedAt;
      return fb.compareTo(fa);
    });
    return (running, recent);
  }

  Future<void> _poll({required bool initial}) async {
    if (_polling || !mounted) return;
    _polling = true;
    try {
      final offsets = <String, int>{
        for (final entry in _tasksByKey.entries) entry.key: entry.value.offset,
      };
      final thoughtOffsets = <String, int>{
        for (final entry in _tasksByKey.entries)
          entry.key: entry.value.thoughtOffset,
      };
      final rawOffsets = <String, int>{
        for (final entry in _tasksByKey.entries)
          entry.key: entry.value.rawOffset,
      };
      final waitMs = (!initial && NativeApi.isNative) ? 250 : 0;
      final resp = await liveTasksAsync(
        afterSeq: initial ? 0 : _seq,
        waitMs: waitMs,
        offsets: offsets,
        thoughtOffsets: thoughtOffsets,
        rawOffsets: rawOffsets,
      );
      if (!mounted) return;
      final nextSeq = (resp['seq'] as num?)?.toInt() ?? _seq;
      final changed = resp['changed'] != false || initial;
      var selectedGrew = false;

      if (changed) {
        final list = (resp['tasks'] as List?) ?? const [];
        final seen = <String>{};
        final nextOrder = <String>[];
        for (final item in list) {
          if (item is! Map) continue;
          final map = item.cast<String, dynamic>();
          final key = '${map['key'] ?? map['task_id'] ?? ''}';
          if (key.isEmpty) continue;
          seen.add(key);
          nextOrder.add(key);
          final existing = _tasksByKey[key];
          if (existing == null) {
            _tasksByKey[key] = LiveTaskState.fromSnapshot(map);
            if (key == _selectedKey) selectedGrew = true;
          } else {
            final grew = existing.applySnapshot(map);
            if (grew && key == _selectedKey) selectedGrew = true;
          }
        }
        _tasksByKey.removeWhere((k, _) => !seen.contains(k));
        _collapsedThoughts.removeWhere((k) => !seen.contains(k));
        _order
          ..clear()
          ..addAll(nextOrder);

        if (_selectedKey == null || !_tasksByKey.containsKey(_selectedKey)) {
          final (running, recent) = _groupedTasks();
          _selectedKey = running.isNotEmpty
              ? running.first.key
              : (recent.isNotEmpty ? recent.first.key : null);
          selectedGrew = true;
        }
      }

      setState(() {
        _nowMs = DateTime.now().millisecondsSinceEpoch;
        _seq = nextSeq;
        _loading = false;
        _pollError = null;
        _pollErrorCount = 0;
      });

      if (selectedGrew && _autoScroll) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted && _autoScroll) _scrollToBottom();
        });
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _pollError = '$e';
        _pollErrorCount++;
      });
    } finally {
      _polling = false;
      _scheduleNextPoll();
    }
  }

  void _selectTask(String key) {
    if (_selectedKey == key) return;
    setState(() {
      _selectedKey = key;
      _autoScroll = true;
      _copied = false;
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _scrollToBottom();
    });
  }

  void _copyOutput(LiveTaskState task) {
    final buf = StringBuffer(task.text);
    for (final tc in task.toolCalls) {
      if (buf.isNotEmpty) buf.write('\n\n');
      buf.write(l10n.toolOutput(tc.name, tc.arguments));
    }
    if (buf.isEmpty && task.raw.isNotEmpty) {
      buf.write(task.raw);
    } else if (buf.isEmpty && task.thought.isNotEmpty) {
      buf.write(task.thought);
    }
    Clipboard.setData(ClipboardData(text: buf.toString()));
    _copiedTimer?.cancel();
    setState(() => _copied = true);
    _copiedTimer = Timer(const Duration(seconds: 2), () {
      if (mounted) setState(() => _copied = false);
    });
  }

  String _formatClock(int epochMs) {
    if (epochMs <= 0) return '';
    final dt = DateTime.fromMillisecondsSinceEpoch(epochMs).toLocal();
    final hh = dt.hour.toString().padLeft(2, '0');
    final mm = dt.minute.toString().padLeft(2, '0');
    final ss = dt.second.toString().padLeft(2, '0');
    return '$hh:$mm:$ss';
  }

  String _formatElapsed(LiveTaskState task) {
    if (task.startedAt <= 0) return '';
    final endMs = task.finishedAt > 0 ? task.finishedAt : _nowMs;
    final ms = (endMs - task.startedAt).clamp(0, 86400000);
    if (ms < 1000) return '${ms}ms';
    final sec = ms / 1000.0;
    if (sec < 60) return '${sec.toStringAsFixed(1)}s';
    final m = ms ~/ 60000;
    final s = (ms % 60000) ~/ 1000;
    return '${m}m${s.toString().padLeft(2, '0')}s';
  }

  String _formatTokens(int n) {
    if (n >= 1000000) return '${(n / 1000000).toStringAsFixed(1)}M';
    if (n >= 1000) return '${(n / 1000).toStringAsFixed(1)}k';
    return '$n';
  }

  Widget _statusBadge(LiveTaskState task) {
    final t = AppTokens.of(context);
    switch (task.status) {
      case 'running':
        return Container(
          key: const ValueKey('live-task-status-running'),
          height: 22,
          padding: const EdgeInsets.symmetric(horizontal: 8),
          decoration: BoxDecoration(
            color: t.brand50,
            borderRadius: BorderRadius.circular(AppRadius.badge),
            border: Border.all(color: t.brand100),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              const SpinnerArc(size: 11),
              const SizedBox(width: 5),
              Text(
                task.phaseAt(_nowMs)!.label,
                style: AppText.xs.copyWith(
                  color: t.brand,
                  fontWeight: AppText.medium,
                ),
              ),
            ],
          ),
        );
      case 'done':
        return StatusBadge(
          l10n.completed,
          key: ValueKey('live-task-status-done'),
          tone: Tone.success,
          dot: true,
          height: 22,
        );
      case 'cancelled':
        return StatusBadge(
          l10n.cancelled,
          key: ValueKey('live-task-status-cancelled'),
          tone: Tone.neutral,
          dot: true,
          height: 22,
        );
      default:
        return StatusBadge(
          l10n.taskError,
          key: ValueKey('live-task-status-error'),
          tone: Tone.danger,
          dot: true,
          height: 22,
        );
    }
  }

  Widget _groupHeader(
    AppTokens t,
    String label,
    int count, {
    required bool highlight,
    required bool topPad,
  }) {
    return Padding(
      padding: EdgeInsets.fromLTRB(12, topPad ? 12 : 8, 12, 6),
      child: Row(
        children: [
          Text(
            label,
            style: AppText.xs.copyWith(
              color: highlight ? t.brand : t.fg3,
              fontWeight: AppText.semibold,
              letterSpacing: 0.3,
            ),
          ),
          const SizedBox(width: 6),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
            decoration: BoxDecoration(
              color: highlight ? t.brand50 : t.mutedBg,
              borderRadius: BorderRadius.circular(AppRadius.badge),
              border: Border.all(color: highlight ? t.brand100 : t.border),
            ),
            child: Text(
              '$count',
              style: monoStyle(
                AppText.xs.copyWith(
                  fontSize: 11,
                  color: highlight ? t.brand : t.fg3,
                  fontWeight: AppText.semibold,
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _sidebarItem(AppTokens t, LiveTaskState task) {
    final selected = task.key == _selectedKey;
    final clock = _formatClock(task.startedAt);
    final elapsed = _formatElapsed(task);
    final dotTone = switch (task.status) {
      'running' => Tone.brand,
      'done' => Tone.success,
      'error' => Tone.danger,
      _ => Tone.neutral,
    };
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      child: GestureDetector(
        key: ValueKey('live-task-item-${task.taskId}'),
        behavior: HitTestBehavior.opaque,
        onTap: () => _selectTask(task.key),
        child: Container(
          decoration: BoxDecoration(
            color: selected ? t.brand50 : t.transparent,
            border: Border(
              left: BorderSide(
                width: 3,
                color: selected ? t.brand : t.transparent,
              ),
              bottom: BorderSide(color: t.border.withValues(alpha: 0.6)),
            ),
          ),
          padding: const EdgeInsets.fromLTRB(10, 9, 12, 9),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  if (task.isRunning)
                    const SpinnerArc(size: 11)
                  else
                    StatusDot(dotTone, size: 7),
                  const SizedBox(width: 6),
                  TypeMark(task.adapterType),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      task.displayTitle,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: AppText.xs.copyWith(
                        color: selected ? t.brand : t.fg,
                        fontWeight: selected
                            ? AppText.semibold
                            : AppText.medium,
                      ),
                    ),
                  ),
                  if (clock.isNotEmpty) ...[
                    const SizedBox(width: 4),
                    Text(
                      clock,
                      style: monoStyle(
                        AppText.xs.copyWith(fontSize: 11, color: t.fg3),
                      ),
                    ),
                  ],
                ],
              ),
              const SizedBox(height: 5),
              Row(
                children: [
                  if (elapsed.isNotEmpty) ...[
                    Text(
                      elapsed,
                      style: monoStyle(
                        AppText.xs.copyWith(fontSize: 11, color: t.fg2),
                      ),
                    ),
                    Text(
                      ' · ',
                      style: AppText.xs.copyWith(fontSize: 11, color: t.fg3),
                    ),
                  ],
                  Expanded(
                    child: Text(
                      task.previewSnippet(_nowMs),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: AppText.xs.copyWith(
                        fontSize: 11,
                        color: task.status == 'error' ? t.danger : t.fg2,
                      ),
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

  Widget _sidebar(
    AppTokens t,
    List<LiveTaskState> running,
    List<LiveTaskState> recent,
  ) {
    return Container(
      key: const ValueKey('live-tasks-sidebar'),
      width: 244,
      color: t.subtle,
      child: Scrollbar(
        controller: _listScroll,
        thumbVisibility: true,
        child: ListView(
          controller: _listScroll,
          padding: const EdgeInsets.only(bottom: 8),
          children: [
            if (running.isNotEmpty) ...[
              _groupHeader(
                t,
                l10n.running,
                running.length,
                highlight: true,
                topPad: false,
              ),
              for (final task in running) _sidebarItem(t, task),
            ],
            if (recent.isNotEmpty) ...[
              _groupHeader(
                t,
                l10n.recent,
                recent.length,
                highlight: false,
                topPad: running.isNotEmpty,
              ),
              for (final task in recent) _sidebarItem(t, task),
            ],
          ],
        ),
      ),
    );
  }

  Widget _detailHeader(AppTokens t, LiveTaskState task) {
    final elapsed = _formatElapsed(task);
    final clock = _formatClock(task.startedAt);
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
      decoration: BoxDecoration(
        color: t.surface,
        border: Border(bottom: BorderSide(color: t.border)),
      ),
      child: Row(
        children: [
          TypeMark(task.adapterType),
          const SizedBox(width: 10),
          Expanded(
            child: Wrap(
              spacing: 8,
              runSpacing: 4,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                Text(
                  task.displayTitle,
                  style: AppText.sm.copyWith(
                    color: t.fg,
                    fontWeight: AppText.semibold,
                  ),
                ),
                if (task.model.isNotEmpty && task.model != task.displayTitle)
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 2,
                    ),
                    decoration: BoxDecoration(
                      color: t.subtle,
                      borderRadius: BorderRadius.circular(AppRadius.badge),
                      border: Border.all(color: t.border),
                    ),
                    child: Text(
                      task.model,
                      style: monoStyle(AppText.xs.copyWith(color: t.fg2)),
                    ),
                  ),
                if (task.saasName.isNotEmpty)
                  Text(
                    l10n.fromApp(task.saasName),
                    style: AppText.xs.copyWith(color: t.fg2),
                  ),
                if (clock.isNotEmpty)
                  Text(
                    clock,
                    style: monoStyle(AppText.xs.copyWith(color: t.fg3)),
                  ),
              ],
            ),
          ),
          const SizedBox(width: 10),
          _statusBadge(task),
          if (elapsed.isNotEmpty) ...[
            const SizedBox(width: 8),
            Text(elapsed, style: monoStyle(AppText.xs.copyWith(color: t.fg3))),
          ],
          const SizedBox(width: 8),
          AppIconButton(
            key: const ValueKey('live-task-copy'),
            icon: _copied ? LucideIcons.check : LucideIcons.copy,
            color: _copied ? t.success : null,
            outline: true,
            size: 28,
            tooltip: _copied ? l10n.copied : l10n.copyOutput,
            onPressed: task.hasAnyOutput ? () => _copyOutput(task) : null,
          ),
        ],
      ),
    );
  }

  Widget _thoughtCard(AppTokens t, LiveTaskState task) {
    final collapsed = _collapsedThoughts.contains(task.key);
    final activelyThinking = task.phaseAt(_nowMs) == LiveTaskPhase.thinking;
    return Container(
      key: const ValueKey('live-task-thought-box'),
      margin: const EdgeInsets.only(bottom: 12),
      decoration: BoxDecoration(
        color: t.subtle,
        borderRadius: BorderRadius.circular(AppRadius.control),
        border: Border.all(color: t.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          MouseRegion(
            cursor: SystemMouseCursors.click,
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: () => setState(() {
                if (collapsed) {
                  _collapsedThoughts.remove(task.key);
                } else {
                  _collapsedThoughts.add(task.key);
                }
              }),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 12,
                  vertical: 8,
                ),
                child: Row(
                  children: [
                    Icon(LucideIcons.sparkles, size: 13, color: t.brand),
                    const SizedBox(width: 6),
                    Text(
                      activelyThinking
                          ? l10n.thinkingNow
                          : l10n.reasoningPreview,
                      style: AppText.xs.copyWith(
                        color: t.fg2,
                        fontWeight: AppText.semibold,
                      ),
                    ),
                    const Spacer(),
                    Icon(
                      collapsed
                          ? LucideIcons.chevronRight
                          : LucideIcons.chevronDown,
                      size: 14,
                      color: t.fg3,
                    ),
                  ],
                ),
              ),
            ),
          ),
          if (!collapsed) ...[
            const Hairline(),
            Padding(
              padding: const EdgeInsets.all(12),
              child: SelectableText.rich(
                TextSpan(
                  style: AppText.xs.copyWith(color: t.fg2, height: 1.6),
                  children: [
                    TextSpan(text: task.thought),
                    if (activelyThinking)
                      TextSpan(
                        text: ' ▌',
                        style: TextStyle(color: t.brand),
                      ),
                  ],
                ),
                key: const ValueKey('live-task-thought-text'),
              ),
            ),
          ],
        ],
      ),
    );
  }

  Widget _rawDraftCard(AppTokens t, LiveTaskState task) {
    return Container(
      key: const ValueKey('live-task-raw-box'),
      margin: const EdgeInsets.only(bottom: 12),
      decoration: BoxDecoration(
        color: t.subtle,
        borderRadius: BorderRadius.circular(AppRadius.control),
        border: Border.all(color: t.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            child: Row(
              children: [
                if (task.isRunning) ...[
                  const SpinnerArc(size: 11),
                  const SizedBox(width: 6),
                ] else ...[
                  Icon(LucideIcons.fileCode, size: 13, color: t.fg2),
                  const SizedBox(width: 6),
                ],
                Expanded(
                  child: Text(
                    task.isRunning
                        ? l10n.structuredStream
                        : l10n.structuredDraft,
                    style: AppText.xs.copyWith(
                      color: t.fg2,
                      fontWeight: AppText.semibold,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const Hairline(),
          Padding(
            padding: const EdgeInsets.all(12),
            child: SelectableText.rich(
              TextSpan(
                style: monoStyle(
                  AppText.xs.copyWith(color: t.fg, height: 1.55),
                ),
                children: [
                  TextSpan(text: task.raw),
                  if (task.isRunning)
                    TextSpan(
                      text: ' ▌',
                      style: TextStyle(color: t.brand),
                    ),
                ],
              ),
              key: const ValueKey('live-task-raw-text'),
            ),
          ),
        ],
      ),
    );
  }

  Widget _toolCallCard(AppTokens t, LiveToolCallView tc) {
    return Container(
      margin: const EdgeInsets.only(top: 10),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: t.subtle,
        borderRadius: BorderRadius.circular(AppRadius.control),
        border: Border.all(color: t.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(LucideIcons.wrench, size: 13, color: t.brand),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  tc.name.isNotEmpty ? tc.name : l10n.toolNumber(tc.index + 1),
                  style: monoStyle(
                    AppText.xs.copyWith(
                      color: t.fg,
                      fontWeight: AppText.semibold,
                    ),
                  ),
                ),
              ),
              if (tc.id.isNotEmpty)
                Text(
                  tc.id,
                  style: monoStyle(AppText.xs.copyWith(color: t.fg3)),
                ),
            ],
          ),
          if (tc.arguments.isNotEmpty) ...[
            const SizedBox(height: 6),
            SelectableText(
              tc.arguments,
              style: monoStyle(AppText.xs.copyWith(color: t.fg2, height: 1.5)),
            ),
          ],
        ],
      ),
    );
  }

  Widget _detailPane(AppTokens t, LiveTaskState task) {
    // Show raw structured draft only before validated text/tool_calls land.
    final showRawDraft =
        task.raw.isNotEmpty && task.text.isEmpty && task.toolCalls.isEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _detailHeader(t, task),
        Expanded(
          child: Stack(
            children: [
              Positioned.fill(
                child: Container(
                  key: const ValueKey('live-task-output-box'),
                  color: t.surface,
                  child: Scrollbar(
                    controller: _outputScroll,
                    thumbVisibility: true,
                    child: SingleChildScrollView(
                      controller: _outputScroll,
                      padding: const EdgeInsets.all(16),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          if (task.thought.isNotEmpty) _thoughtCard(t, task),
                          if (showRawDraft) _rawDraftCard(t, task),
                          if (task.isRunning &&
                              (!task.hasAnyOutput ||
                                  task.phaseAt(_nowMs) ==
                                      LiveTaskPhase.retrying))
                            Row(
                              children: [
                                const SpinnerArc(size: 14),
                                const SizedBox(width: 8),
                                Text(
                                  l10n.liveProgress(
                                    task.phaseAt(_nowMs)!.label,
                                  ),
                                  style: AppText.sm.copyWith(color: t.fg2),
                                ),
                              ],
                            )
                          else if (!task.hasAnyOutput && task.error.isEmpty)
                            Text(
                              l10n.modelNoText,
                              style: AppText.sm.copyWith(color: t.fg3),
                            ),
                          if (task.text.isNotEmpty)
                            SelectableText.rich(
                              TextSpan(
                                style: AppText.sm.copyWith(
                                  color: t.fg,
                                  height: 1.65,
                                ),
                                children: [
                                  TextSpan(text: task.text),
                                  if (task.isRunning)
                                    TextSpan(
                                      text: ' ▌',
                                      style: TextStyle(color: t.brand),
                                    ),
                                ],
                              ),
                              key: const ValueKey('live-task-output-text'),
                            ),
                          for (final tc in task.toolCalls) _toolCallCard(t, tc),
                          if (task.truncated) ...[
                            const SizedBox(height: 12),
                            Text(
                              l10n.previewTruncated,
                              style: AppText.xs.copyWith(color: t.fg3),
                            ),
                          ],
                          if (task.error.isNotEmpty) ...[
                            const SizedBox(height: 12),
                            AppAlert(
                              tone: task.status == 'cancelled'
                                  ? Tone.neutral
                                  : Tone.danger,
                              compact: true,
                              message: task.error,
                            ),
                          ],
                        ],
                      ),
                    ),
                  ),
                ),
              ),
              if (!_autoScroll)
                Positioned(
                  right: 14,
                  bottom: 12,
                  child: AppButton(
                    key: const ValueKey('live-task-scroll-bottom'),
                    label: l10n.scrollToBottom,
                    icon: LucideIcons.arrowDown,
                    small: true,
                    onPressed: () {
                      setState(() => _autoScroll = true);
                      _scrollToBottom();
                    },
                  ),
                ),
            ],
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = AppTokens.of(context);
    final (running, recent) = _groupedTasks();
    final selected = _selectedKey == null ? null : _tasksByKey[_selectedKey];
    final subtitle = _loading
        ? l10n.connectingToOutput
        : running.isNotEmpty && recent.isNotEmpty
        ? l10n.runningAndRecent(running.length, recent.length)
        : running.isNotEmpty
        ? l10n.streamingCount(running.length)
        : recent.isNotEmpty
        ? l10n.recentCount(recent.length)
        : l10n.noRunningTasks;

    Widget body;
    if (_loading) {
      body = const SizedBox(
        height: 260,
        child: Center(child: SpinnerArc(size: 20)),
      );
    } else if (_pollError != null && selected == null) {
      body = AppAlert(
        tone: Tone.danger,
        message: l10n.liveTasksError('$_pollError'),
      );
    } else if (selected == null) {
      body = SizedBox(
        height: 260,
        child: EmptyState(
          icon: LucideIcons.list,
          title: l10n.noRunningTasks,
          message: l10n.liveTasksIntro,
        ),
      );
    } else {
      body = Container(
        height: 430,
        decoration: BoxDecoration(
          color: t.surface,
          borderRadius: BorderRadius.circular(AppRadius.control),
          border: Border.all(color: t.border),
        ),
        clipBehavior: Clip.antiAlias,
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _sidebar(t, running, recent),
            const Hairline(vertical: true),
            Expanded(child: _detailPane(t, selected)),
          ],
        ),
      );
    }

    final hasUsage =
        selected != null &&
        (selected.promptTokens > 0 || selected.completionTokens > 0);

    return AppDialog(
      title: Text(l10n.liveOutput),
      subtitle: Text(subtitle),
      maxWidth: 860,
      scrollContent: false,
      content: body,
      footer: Row(
        children: [
          Icon(LucideIcons.shieldCheck, size: 14, color: t.fg3),
          const SizedBox(width: 6),
          Flexible(
            child: Text(
              l10n.memoryOnly,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: AppText.xs.copyWith(color: t.fg3),
            ),
          ),
          if (hasUsage) ...[
            const SizedBox(width: 12),
            Text(
              l10n.tokenCounts(
                _formatTokens(selected.promptTokens),
                _formatTokens(selected.completionTokens),
              ),
              style: monoStyle(AppText.xs.copyWith(color: t.fg2)),
            ),
          ],
        ],
      ),
      actions: [
        AppButton(
          label: l10n.close,
          onPressed: () => Navigator.of(context).pop(),
        ),
      ],
    );
  }
}
