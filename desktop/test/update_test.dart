import 'dart:async';
import 'dart:io';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:avora_ui/online_update.dart';
import 'package:avora_ui/tray.dart';

void main() {
  const candidate = {
    'version': '2.10.0',
    'id': 'target',
    'product': 'desktop',
    'length': 1024,
    'distribution': 'portable',
    'notes': {'zh': '测试', 'en': 'test'},
  };
  late List<String> actions;
  late UpdateController u;
  late bool revoked;
  late bool ready;
  late bool canStart;
  setUp(() {
    actions = [];
    revoked = false;
    ready = true;
    canStart = true;
    u = UpdateController(
      canStart: () => canStart,
      onStop: () {
        actions.add('stop');
      },
      restart: () async {
        actions.add('restart');
      },
      runner: (args) async {
        actions.add(args.first);
        if (args.first == 'download') {
          return {'state': 'downloaded', 'candidate': candidate};
        }
        if (revoked) return {'state': 'up_to_date'};
        return {'state': 'available', 'candidate': candidate};
      },
      kernel: (op, tx) async {
        actions.add(op);
        expect(tx, matches(RegExp(r'^[a-f0-9]{32}$')));
        if (op == 'prepare_update') {
          revoked = true;
          return {'ready': ready, 'active': 1, 'pendingResults': 2};
        }
        if (op == 'cancel_update') return {'ready': false};
        throw StateError('unexpected operation');
      },
    );
  });
  tearDown(() {
    u.dispose();
    expect(AppTray.instance.updateOwnsExit, isFalse);
  });
  test('discovery and skip never prepare or install', () async {
    await u.check();
    expect(u.available, isTrue);
    u.dismiss(skip: true);
    await u.check(background: true);
    expect(u.hasUpdate, isFalse);
    await u.check();
    expect(u.available, isTrue);
    expect(actions, ['check', 'check', 'check']);
  });
  test(
    'withdrawal after verified download releases admission barrier',
    () async {
      await u.check();
      await u.install(idle: false);
      expect(actions, [
        'check',
        'download',
        'prepare_update',
        'check',
        'cancel_update',
      ]);
      expect(u.state, 'revoked');
      expect(u.hasUpdate, isFalse);
    },
  );
  test('cancel during pending delivery never calls regular stop', () async {
    ready = false;
    await u.check();
    final drain = Completer<void>();
    u.addListener(() {
      if (u.state == 'draining' && !drain.isCompleted) drain.complete();
    });
    final work = u.install(idle: false);
    await drain.future;
    expect(u.active, 1);
    expect(u.pending, 2);
    u.cancel();
    await work;
    expect(actions, ['check', 'download', 'prepare_update', 'cancel_update']);
    expect(u.state, 'cancelled');
  });
  test('pairing blocks update before download', () async {
    await u.check();
    canStart = false;
    await u.install(idle: true);
    expect(actions, ['check']);
    expect(u.state, 'busy');
  });

  TestWidgetsFlutterBinding.ensureInitialized();
  for (final outcome in ['cancelled', 'repair', 'mismatch']) {
    test(
      'Sparkle $outcome: reserve before stop, one installer, resume only when safe',
      () async {
        const channel = MethodChannel('avora/update');
        final messenger =
            TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
        final temp = Directory.systemTemp.createTempSync();
        addTearDown(() {
          messenger.setMockMethodCallHandler(channel, null);
          temp.deleteSync(recursive: true);
        });
        String? token;
        messenger.setMockMethodCallHandler(channel, (call) async {
          actions.add(call.method);
          if (call.method == 'reserve') token = call.arguments as String;
          if (call.method == 'install') {
            expect(call.arguments['transaction'], token);
            expect(call.arguments['feedURL'], 'fixture');
            throw PlatformException(code: outcome);
          }
          expect(call.arguments, token);
          return true;
        });
        u.dispose();
        u = UpdateController(
          canStart: () => true,
          onStop: () => actions.add('stop'),
          restart: () async {
            actions.add('restart');
          },
          kernel: (op, tx) async {
            actions.add(op);
            expect(tx, token);
            return {'ready': true};
          },
          runner: (args) async {
            actions.add(args.first);
            return {
              'state': args.first == 'check' ? 'available' : 'ready',
              'candidate': {
                ...candidate,
                'distribution': 'sparkle',
                'feedURL': 'fixture',
              },
            };
          },
        );
        expect(await u.beforeKernel('${temp.path}/avora'), isTrue);
        await u.kernelStarted();
        await u.check();
        await u.install(idle: false);
        expect(actions, [
          'check',
          'reserve',
          'prepare_update',
          'check',
          'commit_update_stop',
          'handoff',
          'install',
          outcome == 'repair' ? 'stop' : 'restart',
          'release',
        ]);
        expect(
          u.state,
          {
            'cancelled': 'cancelled',
            'repair': 'repair_required',
            'mismatch': 'resumed',
          }[outcome],
        );
        expect(u.receipt, outcome == 'repair');
      },
    );
  }

  test(
    'incomplete switch must not open the old kernel on next start',
    () async {
      final temp = Directory.systemTemp.createTempSync();
      addTearDown(() => temp.deleteSync(recursive: true));
      final file = File('${temp.path}/avora-updates/ui.json');
      file.parent.createSync();
      for (final broken in ['{', '{"target":"99.0.0"}']) {
        file.writeAsStringSync(broken);
        expect(await u.beforeKernel('${temp.path}/avora'), isFalse);
        expect(u.state, 'repair_required');
        expect(actions, isEmpty);
        expect(file.readAsStringSync(), broken);
      }
    },
  );

  test('Windows receipt binds launch, build, outcome and exact target', () {
    final tx = 'a' * 32;
    final id = 'b' * 64;
    final p = {
      'target': '2.10.0',
      'from': '2.9.0',
      'candidateID': id,
      'transaction': tx,
    };
    final ok = {
      'state': 'status',
      'current': '2.10.0',
      'last': 'relaunched',
      'candidateID': id,
      'transaction': tx,
    };
    expect(windowsStartupOutcome(p, ok, tx, '2.10.0'), 'installed');
    for (final change in [
      {'last': 'cancelled'},
      {'state': 'busy'},
      {'last': 'pending_restart'},
      {'transaction': 'c' * 32},
      {'candidateID': 'd' * 64},
      {'current': '2.9.0'},
    ]) {
      expect(
        windowsStartupOutcome(p, {...ok, ...change}, tx, '2.10.0'),
        isNull,
      );
    }
    expect(windowsStartupOutcome(p, ok, null, '2.10.0'), isNull);
    for (final last in ['cancelled', 'recovered']) {
      final old = {...ok, 'last': last, 'current': '2.9.0'};
      expect(windowsStartupOutcome(p, old, tx, '2.9.0'), 'resumed');
      expect(windowsStartupOutcome(p, old, tx, '2.10.0'), isNull);
    }
  });
  for (final outcome in [
    'armed',
    'untrusted',
    'ambiguous',
    'badExit',
    'badZip',
  ]) {
    test('Ad-hoc: explicit handoff / $outcome', () async {
      const channel = MethodChannel('avora/update');
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      final temp = Directory.systemTemp.createTempSync();
      addTearDown(() {
        messenger.setMockMethodCallHandler(channel, null);
        temp.deleteSync(recursive: true);
      });
      final target = {...candidate, 'distribution': 'adhoc', 'build': '56'};
      String? tx;
      messenger.setMockMethodCallHandler(channel, (call) async {
        actions.add(call.method);
        if (call.method == 'reserve') tx = call.arguments as String;
        expect(call.arguments, tx);
        if (call.method == 'exitAdHoc' && outcome == 'badExit') {
          throw PlatformException(code: 'unavailable');
        }
        return true;
      });
      u.dispose();
      u = UpdateController(
        canStart: () => true,
        onStop: () => actions.add('stop'),
        restart: () async {
          actions.add('restart');
        },
        kernel: (op, token) async {
          actions.add(op);
          expect(token, tx);
          return {'ready': true};
        },
        runner: (args) async {
          actions.add(args.first);
          switch (args.first) {
            case 'check':
              return {'state': 'available', 'candidate': target};
            case 'download':
              return outcome == 'badZip'
                  ? {'state': 'untrusted'}
                  : {'state': 'downloaded', 'candidate': target};
            case 'handoff':
              expect(args, [
                'handoff',
                '--id',
                'target',
                '--transaction',
                tx,
                '--pid',
                '$pid',
              ]);
              if (outcome == 'untrusted') return {'state': 'untrusted'};
              if (outcome == 'ambiguous') return {'state': 'armed'};
              return {'state': 'armed', 'candidate': target};
            default:
              throw StateError('unexpected command');
          }
        },
      );
      expect(await u.beforeKernel('${temp.path}/avora'), isTrue);
      await u.kernelStarted();
      await u.check();
      await u.install(idle: false);
      if (outcome == 'badZip') {
        expect(actions, ['check', 'download']);
        expect(u.state, 'untrusted');
        return;
      }
      expect(actions, [
        'check',
        'download',
        'reserve',
        'prepare_update',
        'check',
        'commit_update_stop',
        'handoff',
        if (outcome == 'armed' || outcome == 'badExit') 'exitAdHoc',
        if (outcome != 'armed') ...[
          outcome == 'untrusted' ? 'restart' : 'stop',
          'release',
        ],
      ]);
      if (outcome == 'armed') {
        expect(AppTray.instance.updateOwnsExit, isTrue);
        expect(u.handingOff, isTrue);
        AppTray.instance.updateOwnsExit = false;
      } else {
        expect(
          u.state,
          outcome == 'untrusted' ? 'cancelled' : 'repair_required',
        );
      }
    });
  }
  test('Ad-hoc receipt binds both phases and both version/build pairs', () {
    final tx = 'd' * 32;
    final id = 'a' * 64;
    final prefs = {
      'target': '2.10.0',
      'from': '2.9.0',
      'distribution': 'adhoc',
      'targetBuild': '56',
      'fromBuild': '55',
      'transaction': tx,
      'candidateID': id,
    };
    for (final phase in ['mac-start', 'mac-confirm']) {
      final ok = {
        'state': 'status',
        'current': '2.10.0',
        'build': '56',
        'transaction': tx,
        'candidateID': id,
        'last': phase,
      };
      expect(adHocOutcome(prefs, ok, tx, phase, '2.10.0', '56'), 'installed');
      expect(
        adHocOutcome(
          prefs,
          {...ok, 'current': '2.9.0', 'build': '55'},
          tx,
          phase,
          '2.9.0',
          '55',
        ),
        'resumed',
      );
      for (final field in ok.keys) {
        expect(
          adHocOutcome(
            prefs,
            {...ok, field: 'invalid'},
            tx,
            phase,
            '2.10.0',
            '56',
          ),
          isNull,
        );
      }
      expect(adHocOutcome(prefs, ok, null, phase, '2.10.0', '56'), isNull);
      expect(
        adHocOutcome(
          {...prefs, 'distribution': 'sparkle'},
          ok,
          tx,
          phase,
          '2.10.0',
          '56',
        ),
        isNull,
      );
    }
  });
}
