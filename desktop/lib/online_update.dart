import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:flutter/services.dart';
import 'package:shadcn_flutter/shadcn_flutter.dart';

import 'app_dialog.dart';
import 'app_version.dart';
import 'i18n.dart';
import 'native_api.dart';
import 'tray.dart';
import 'ui_kit.dart';

typedef UpdateData = Map<String, dynamic>;
typedef UpdateRunner = Future<UpdateData> Function(List<String> args);
typedef Kernel = Future<UpdateData> Function(String action, String transaction);

Future<UpdateData> runUpdater(List<String> args) async {
  final dir = File(Platform.resolvedExecutable).parent.path;
  final file = Platform.isMacOS
      ? '$dir/avora-updater'
      : '$dir/avora-updater.exe';
  if (!await File(file).exists()) return {'state': 'not_configured'};
  final process = await Process.run(file, args, stdoutEncoding: utf8);
  final data = jsonDecode(process.stdout as String) as UpdateData;
  if (data['current'] != appVersion) return {'state': 'untrusted'};
  if (process.exitCode != 0 && data.containsKey('candidate')) {
    return {'state': 'untrusted'};
  }
  return data;
}

// Match every resident component, not just the window title. The kernel
// must also have started successfully before issuing a success receipt.
bool matchingBuild(UpdateData part, String product) =>
    part['product'] == product &&
    part['current'] == appVersion &&
    part['build'] == const String.fromEnvironment('AVORA_BUILD') &&
    part['commit'] == const String.fromEnvironment('AVORA_COMMIT') &&
    part['commit'] != '';

Future<bool> verifyInstallation() async {
  try {
    if (!matchingBuild(NativeApi.instance.buildIdentity(), 'kernel')) {
      return false;
    }
    final helper = await runUpdater(['identity']);
    if (helper['state'] != 'identity' || !matchingBuild(helper, 'desktop')) {
      return false;
    }
    final dir = File(Platform.resolvedExecutable).parent.path;
    final command = Platform.isWindows
        ? '$dir/avora-cli.exe'
        : '$dir/avora-cli';
    final out = await Process.run(command, [
      '--update-self-test',
    ], stdoutEncoding: utf8).timeout(const Duration(seconds: 10));
    if (out.exitCode != 0) return false;
    final cli = jsonDecode(out.stdout as String) as UpdateData;
    return cli['state'] == 'identity' && matchingBuild(cli, 'cli');
  } catch (_) {
    return false;
  }
}

// This receipt never grants permission to install. It can only reconcile a
// just-launched, verified file set with the user's original transaction.
String? windowsStartupOutcome(
  UpdateData prefs,
  UpdateData status,
  String? launchToken,
  String version,
) {
  final tx = prefs['transaction'];
  final id = prefs['candidateID'];
  if (tx is! String ||
      !RegExp(r'^[0-9a-f]{32}$').hasMatch(tx) ||
      id is! String ||
      !RegExp(r'^[0-9a-f]{64}$').hasMatch(id) ||
      tx != launchToken ||
      tx != status['transaction'] ||
      id != status['candidateID'] ||
      status['state'] != 'status' ||
      status['current'] != version ||
      prefs['from'] == prefs['target']) {
    return null;
  }
  if (prefs['target'] == version && status['last'] == 'relaunched') {
    return 'installed';
  }
  if (prefs['from'] == version &&
      const ['cancelled', 'recovered'].contains(status['last'])) {
    return 'resumed';
  }
  return null;
}

// A macOS handoff is valid for exactly one installed distribution. Only the
// independent helper can acknowledge both phases of an ad-hoc launch.
const macUpdateMode = String.fromEnvironment('AVORA_MAC_UPDATE_MODE');
String? adHocOutcome(
  UpdateData prefs,
  UpdateData reply,
  String? token,
  String phase,
  String version,
  String build,
) {
  if (prefs['distribution'] != 'adhoc' ||
      token == null ||
      !RegExp(r'^[0-9a-f]{32}$').hasMatch(token) ||
      prefs['transaction'] != token ||
      reply['transaction'] != token ||
      prefs['candidateID'] is! String ||
      !RegExp(r'^[0-9a-f]{64}$').hasMatch(prefs['candidateID'] as String) ||
      prefs['candidateID'] != reply['candidateID'] ||
      reply['last'] != phase ||
      reply['state'] != 'status' ||
      reply['current'] != version ||
      reply['build'] != build ||
      prefs['target'] == prefs['from']) {
    return null;
  }
  if (prefs['target'] == version && prefs['targetBuild'] == build) {
    return 'installed';
  }
  if (prefs['from'] == version && prefs['fromBuild'] == build) return 'resumed';
  return null;
}

class UpdateController extends ChangeNotifier {
  UpdateController({
    required this.canStart,
    required this.onStop,
    required this.restart,
    this.runner = runUpdater,
    this.kernel = updateKernel,
  });
  final bool Function() canStart;
  final VoidCallback onStop;
  final Future<void> Function() restart;
  final UpdateRunner runner;
  final Kernel kernel;
  String state = 'checking';
  UpdateData? candidate;
  bool automatic = true;
  bool working = false;
  bool handingOff = false;
  bool receipt = false;
  String? _startupOutcome;

  void _clearTransaction() {
    for (final key in [
      'target',
      'from',
      'entry',
      'transaction',
      'candidateID',
      'targetBuild',
      'fromBuild',
      'distribution',
    ]) {
      _prefs.remove(key);
    }
  }

  String? _launchToken;
  RandomAccessFile? _running;
  Future<String?> _adHocReceipt(String phase) async {
    final tx = _launchToken;
    if (tx == null || tx != _prefs['transaction']) return null;
    final info = await runner([phase, tx, _prefs['candidateID'] as String]);
    return adHocOutcome(
      _prefs,
      info,
      tx,
      phase,
      appVersion,
      const String.fromEnvironment('AVORA_BUILD'),
    );
  }

  Future<String?> _startup() async {
    if (_prefs['entry'] != Platform.resolvedExecutable ||
        !await verifyInstallation()) {
      return null;
    }
    if (Platform.isMacOS) {
      if (_prefs['distribution'] != macUpdateMode) return null;
      if (macUpdateMode == 'adhoc') return _adHocReceipt('mac-start');
      if (macUpdateMode != 'sparkle') return null;
      return _prefs['target'] == appVersion &&
              _prefs['targetBuild'] ==
                  const String.fromEnvironment('AVORA_BUILD')
          ? 'installed'
          : null;
    }
    if (!Platform.isWindows) return null;
    final token = Platform.environment['AVORA_UPDATE_TRANSACTION'];
    for (var i = 0; i < 30; i++) {
      final info = await runner(['status']);
      if (info['state'] != 'busy') {
        return windowsStartupOutcome(_prefs, info, token, appVersion);
      }
      await Future<void>.delayed(const Duration(milliseconds: 100));
    }
    return null;
  }

  bool _disposed = false;
  bool _cancel = false;
  bool _pauseNow = false;
  int active = 0, pending = 0;
  Timer? _timer;
  File? _file;
  UpdateData _prefs = {};
  final Random _rng = Random.secure();
  static const _macChannel = MethodChannel('avora/update');
  double? downloadFraction;
  bool _macCanCancel = false;

  Future<void> _macInstall(UpdateData target) async {
    _macChannel.setMethodCallHandler((call) async {
      if (call.method != 'progress' || _disposed || !handingOff) return;
      final data = call.arguments as Map;
      final stage = data['stage'];
      _macCanCancel = stage == 'checking' || stage == 'downloading';
      final total = data['total'] as int;
      final bytes = data['bytes'] as int;
      downloadFraction = stage == 'downloading' && total > 0
          ? (bytes / total).clamp(0.0, 1.0)
          : null;
      _show(switch (stage) {
        'checking' => 'checking',
        'downloading' => 'download',
        'extracting' => 'extracting',
        _ => 'installing',
      });
    });
    try {
      await _macChannel.invokeMethod<void>('install', target);
      // A clean restart never returns to this process.
      throw const _Stop('repair_required');
    } finally {
      _macCanCancel = false;
      downloadFraction = null;
      _macChannel.setMethodCallHandler(null);
    }
  }

  Future<void> _cancelMac() async {
    try {
      await _macChannel.invokeMethod<bool>('cancel');
    } on PlatformException {
      // Only the install completion can disarm Sparkle and resume service.
    }
  }

  bool get hasUpdate => candidate != null;
  bool get cancellable =>
      working &&
      !receipt &&
      !_cancel &&
      (_macCanCancel || (!handingOff && state != 'checking'));
  bool get available => !working && hasUpdate && state == 'available';
  String get message => switch (state) {
    'checking' => l10n.updateChecking,
    'up_to_date' => l10n.updateCurrent,
    'not_configured' || 'managed_elsewhere' => l10n.updateDisabled,
    'offline' => l10n.updateOffline,
    'io_error' => l10n.updateIO,
    'busy' => l10n.updateBusy,
    'cancelled' => l10n.updateStopped,
    'available' => l10n.updateNew,
    'waiting' => l10n.updateWaiting,
    'download' => l10n.updateDownload,
    'draining' => l10n.updateDraining(active, pending),
    'verify' => l10n.updateVerify,
    'deferred' => l10n.updateDeferred,
    'expired' => l10n.updateExpired,
    'installing' => l10n.updateInstalling,
    'extracting' => l10n.updateExtracting,
    'resumed' => l10n.updateResumed,
    'installed' => l10n.updateReceipt(appVersion),
    'failed' => l10n.updateFailed,
    'repair_required' => l10n.updateRepair,
    _ => l10n.updateBlocked,
  };
  void _show(String next) {
    state = next;
    if (!_disposed) notifyListeners();
  }

  // On a pending handoff, verify the on-disk build before the kernel can
  // reopen its business data or accept work. This marker is never consent.
  Future<bool> beforeKernel(String dataDir) async {
    if (dataDir.isEmpty) return false;
    _file ??= File('${Directory(dataDir).parent.path}/avora-updates/ui.json');
    try {
      if (macUpdateMode == 'adhoc' && Platform.isMacOS && _running == null) {
        _file!.parent.createSync(recursive: true);
        final file = File('${_file!.parent.path}/mac-running.lock');
        final handle = file.openSync(mode: FileMode.append);
        try {
          handle.lockSync();
          _running = handle;
        } catch (_) {
          handle.closeSync();
          rethrow;
        }
        _launchToken = await _macChannel.invokeMethod<String>(
          'launchTransaction',
        );
      }
      _prefs = _file!.existsSync()
          ? jsonDecode(_file!.readAsStringSync()) as UpdateData
          : {};
    } catch (_) {
      receipt = true;
      _show('repair_required');
      return false;
    }
    automatic = _prefs['automatic'] != false;
    if (_prefs['target'] == null && _launchToken == null) return true;
    receipt = true;
    working = true;
    _show('verify');
    try {
      _startupOutcome = await _startup();
    } catch (_) {
      _startupOutcome = null;
    }
    if (_startupOutcome == null) kernelFailed();
    return _startupOutcome != null && !_disposed;
  }

  // When a helper-launched replacement cannot even start, release it via
  // the normal quit path. Never kill or swap beneath a live kernel.
  bool get _failedReplacement =>
      _launchToken != null &&
      _launchToken == _prefs['transaction'] &&
      _prefs['target'] == appVersion &&
      _prefs['distribution'] == 'adhoc';

  Future<bool> quitFailedReplacement() async {
    if (!_failedReplacement) return false;
    try {
      // Route through applicationShouldTerminate. Closing the last window
      // alone leaves this menu-bar application alive on macOS.
      return await _macChannel.invokeMethod<bool>(
            'rejectLaunch',
            _launchToken,
          ) ==
          true;
    } catch (_) {
      return false;
    }
  }

  void kernelFailed() {
    if (!receipt) return;
    working = false;
    _show('repair_required');
  }

  Future<void> kernelStarted() async {
    if (_prefs['target'] != null) {
      if (_startupOutcome == null) {
        kernelFailed();
        return;
      }
      if (_prefs['distribution'] == 'adhoc') {
        try {
          if (await _adHocReceipt('mac-confirm') != _startupOutcome) {
            kernelFailed();
            return;
          }
        } catch (_) {
          kernelFailed();
          return;
        }
      }
      _launchToken = null;
      _clearTransaction();
      working = false;
      _show(_save() ? _startupOutcome! : 'repair_required');
      _startupOutcome = null;
    }
    _schedule(initial: true);
  }

  bool _save() {
    if (_file == null) return false;
    try {
      _file!.parent.createSync(recursive: true);
      final tmp = File('${_file!.path}.$pid.tmp');
      tmp.writeAsStringSync(jsonEncode(_prefs), flush: true);
      tmp.renameSync(_file!.path);
      return true;
    } catch (_) {
      return false;
    }
  }

  void _schedule({bool initial = false}) {
    _timer?.cancel();
    if (!automatic || _disposed) return;
    final delay = initial
        ? Duration(seconds: 60 + _rng.nextInt(121))
        : Duration(hours: 24, minutes: _rng.nextInt(61));
    _timer = Timer(delay, () {
      if (!working && !receipt) unawaited(check(background: true));
      _schedule();
    });
  }

  void toggle() {
    automatic = !automatic;
    _prefs['automatic'] = automatic;
    _save();
    _schedule(initial: true);
    notifyListeners();
  }

  void dismiss({bool skip = false}) {
    if (working) return;
    if (skip) {
      _prefs['skip'] = candidate?['version'];
    } else {
      _prefs['later'] = DateTime.now()
          .add(const Duration(hours: 24))
          .millisecondsSinceEpoch;
    }
    _save();
    candidate = null;
    _show('deferred');
  }

  Future<void> check({bool background = false}) async {
    if (working || _disposed) return;
    receipt = false;
    working = true;
    candidate = null;
    _show('checking');
    try {
      if (Platform.isMacOS &&
          runner == runUpdater &&
          await const MethodChannel(
                'avora/update',
              ).invokeMethod<bool>('supported') !=
              true) {
        state = 'not_configured';
        return;
      }
      final data = await runner(['check']);
      state = data['state'] as String;
      if (state == 'available') {
        final c = data['candidate'] as UpdateData;
        if (c['product'] != 'desktop' ||
            (Platform.isMacOS &&
                runner == runUpdater &&
                c['distribution'] != macUpdateMode) ||
            c['id'] is! String ||
            c['length'] is! int ||
            c['notes'] is! Map) {
          state = 'untrusted';
          return;
        }
        if (background &&
            (_prefs['skip'] == c['version'] ||
                (_prefs['later'] ?? 0) >
                    DateTime.now().millisecondsSinceEpoch)) {
          state = 'deferred';
          return;
        }
        candidate = c;
      }
    } catch (_) {
      state = 'offline';
    } finally {
      working = false;
      _show(state);
    }
  }

  void cancel() {
    if (cancellable) {
      _cancel = true;
      if (_macCanCancel) unawaited(_cancelMac());
      notifyListeners();
    }
  }

  void pauseNow() {
    _pauseNow = true;
  }

  // Consent exists only in this controller, for this exact immutable target.
  // Neither a scheduled check nor a persisted preference can enter this method.
  Future<void> install({required bool idle}) async {
    if (!available) return;
    if (!canStart()) {
      candidate = null;
      _show('busy');
      return;
    }
    if (_prefs['target'] != null) {
      receipt = true;
      candidate = null;
      _show('repair_required');
      return;
    }
    final c = candidate!;
    final id = c['id'] as String;
    final tx = List.generate(
      16,
      (_) => _rng.nextInt(256).toRadixString(16).padLeft(2, '0'),
    ).join();
    final elapsed = Stopwatch()..start();
    final sparkle = c['distribution'] == 'sparkle';
    final adHoc = c['distribution'] == 'adhoc';
    bool lease = false, committed = false, reserved = false;
    working = true;
    _cancel = false;
    _pauseNow = false;
    void guard() {
      if (_cancel || _disposed) throw const _Stop('cancelled');
      if (elapsed.elapsed >= const Duration(hours: 1)) {
        throw const _Stop('expired');
      }
      if (!canStart()) throw const _Stop('busy');
    }

    try {
      if (runner == runUpdater && !await verifyInstallation()) {
        throw const _Stop('repair_required');
      }
      guard();
      if (!sparkle) {
        _show('download');
        final r = await runner(['download', '--id', id]);
        guard();
        if (r['state'] != 'downloaded' || r['candidate']?['id'] != id) {
          throw _Stop(r['state'] as String);
        }
      }
      if (idle) {
        _show('waiting');
        int seconds = 0;
        while (seconds < 15 && !_pauseNow) {
          guard();
          final s = await kernel('status', tx);
          seconds = s['running_tasks'] == 0 ? seconds + 1 : 0;
          await Future<void>.delayed(const Duration(seconds: 1));
        }
      }
      guard();
      if (sparkle || adHoc) {
        reserved = await _macChannel.invokeMethod<bool>('reserve', tx) == true;
        if (!reserved) throw const _Stop('busy');
        guard();
      }
      lease = true;
      AppTray.instance.updateOwnsExit = true;
      final until = elapsed.elapsed + const Duration(minutes: 10);
      var reply = await kernel('prepare_update', tx);
      while (reply['ready'] != true) {
        guard();
        if (elapsed.elapsed >= until) throw const _Stop('expired');
        active = reply['active'] as int;
        pending = reply['pendingResults'] as int;
        _show('draining');
        await Future<void>.delayed(const Duration(milliseconds: 500));
        guard();
        reply = await kernel('update_readiness', tx);
      }
      guard();
      _show('verify');
      final fresh = await runner(['check']);
      guard();
      if (fresh['state'] != 'available' || fresh['candidate']?['id'] != id) {
        throw const _Stop('revoked');
      }
      if (elapsed.elapsed >= until) throw const _Stop('expired');
      handingOff = true;
      _show('installing');
      final stopped = await kernel('commit_update_stop', tx);
      if (stopped['ready'] != true) throw const _Stop('failed');
      committed = true;
      lease = false;
      _prefs['target'] = c['version'];
      _prefs['from'] = appVersion;
      _prefs['distribution'] = c['distribution'];
      _prefs['fromBuild'] = const String.fromEnvironment('AVORA_BUILD');
      _prefs['targetBuild'] = c['build'];
      _prefs['candidateID'] = id;
      _prefs['transaction'] = tx;
      _prefs['entry'] = Platform.resolvedExecutable;
      if (!_save()) throw const _Stop('cancelled');
      final r = await runner([
        'handoff',
        '--id',
        id,
        '--transaction',
        tx,
        '--pid',
        '$pid',
      ]);
      if (r['candidate']?['id'] != id) {
        // Only an explicit pre-install failure is safe to resume from.
        if (const [
          'busy',
          'revoked',
          'offline',
          'untrusted',
          'managed_elsewhere',
          'not_configured',
        ].contains(r['state'])) {
          throw const _Stop('cancelled');
        }
        throw const _Stop('repair_required');
      }
      if (sparkle && r['state'] == 'ready') {
        await _macInstall({...c, 'transaction': tx});
      } else if (adHoc && r['state'] == 'armed') {
        if (await _macChannel.invokeMethod<bool>('exitAdHoc', tx) != true) {
          throw const _Stop('repair_required');
        }
      } else if (!sparkle && !adHoc && r['state'] == 'armed') {
        await AppTray.instance.exitForUpdate();
      } else {
        throw const _Stop('repair_required');
      }
      return;
    } on _Stop catch (e) {
      state = e.state;
    } on PlatformException catch (e) {
      state = adHoc && committed
          ? 'repair_required'
          : switch (e.code) {
              'cancelled' => 'cancelled',
              'failed' || 'timeout' || 'mismatch' || 'unavailable' => 'resumed',
              _ => 'repair_required',
            };
    } catch (_) {
      state = committed ? 'repair_required' : 'failed';
    }
    if (lease) {
      try {
        await kernel('cancel_update', tx);
      } catch (_) {
        state = 'repair_required';
      }
    }
    if (committed) {
      if (state == 'cancelled' || state == 'resumed') {
        _clearTransaction();
        try {
          if (!_save()) throw const _Stop('repair_required');
          if (runner == runUpdater && !await verifyInstallation()) {
            throw const _Stop('repair_required');
          }
          await restart();
        } catch (_) {
          state = 'repair_required';
          onStop();
          receipt = true;
        }
      } else {
        onStop();
        receipt = true;
      }
    }
    if (reserved) {
      try {
        if (await _macChannel.invokeMethod<bool>('release', tx) != true) {
          state = 'repair_required';
        }
      } catch (_) {
        state = 'repair_required';
      }
    }
    AppTray.instance.updateOwnsExit = false;
    handingOff = false;
    candidate = null;
    working = false;
    _show(state);
  }

  @override
  void dispose() {
    _disposed = true;
    _running?.closeSync();
    _timer?.cancel();
    super.dispose();
  }
}

class _Stop implements Exception {
  const _Stop(this.state);
  final String state;
}

class UpdateDialog extends StatelessWidget {
  const UpdateDialog({super.key, required this.controller});
  final UpdateController controller;
  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: controller,
    builder: (context, _) {
      final u = controller;
      final c = u.candidate;
      void close() => Navigator.of(context).pop();
      return AppDialog(
        maxWidth: 510,
        title: Text(l10n.updateCheck),
        subtitle: Text(u.message),
        closeEnabled: !u.handingOff,
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (u.downloadFraction != null)
              Text('${(u.downloadFraction! * 100).floor()}%'),
            if (c != null) ...[
              Text(
                '$appVersion → ${c['version']}  ·  ${c['platform']}  ·  ${((c['length'] as int) / 1048576).toStringAsFixed(1)} MiB',
              ),
              const SizedBox(height: 12),
              Text(c['notes'][appLocale.languageCode] as String),
              const SizedBox(height: 14),
              Text(l10n.updateConfirm),
              if (c['distribution'] == 'sparkle') Text(l10n.updateMac),
              if (c['distribution'] == 'adhoc') Text(l10n.updateAdHoc),
            ],
            if (!u.working) ...[
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 6,
                children: [
                  AppButton(
                    small: true,
                    label: u.automatic ? l10n.updateAutoOn : l10n.updateAutoOff,
                    onPressed: u.toggle,
                  ),
                  if (u.available)
                    AppButton(
                      small: true,
                      label: l10n.updateSkip,
                      variant: ButtonVariant.ghost,
                      onPressed: () {
                        u.dismiss(skip: true);
                        close();
                      },
                    ),
                ],
              ),
            ],
          ],
        ),
        footer: Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            if (u.available) ...[
              AppButton(
                label: l10n.updateLater,
                onPressed: () {
                  u.dismiss();
                  close();
                },
              ),
              AppButton(
                label: l10n.updateWait,
                onPressed: () => u.install(idle: true),
              ),
              AppButton(
                label: l10n.updateNow,
                variant: ButtonVariant.primary,
                onPressed: () => u.install(idle: false),
              ),
            ] else if (u.cancellable) ...[
              AppButton(label: l10n.updateCancel, onPressed: u.cancel),
              if (u.state == 'waiting')
                AppButton(label: l10n.updateStop, onPressed: u.pauseNow),
            ] else if (!u.working)
              AppButton(label: l10n.updateCheck, onPressed: u.check),
          ],
        ),
      );
    },
  );
}
