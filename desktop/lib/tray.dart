import 'dart:async';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:window_manager/window_manager.dart';

import 'i18n.dart';
import 'native_api.dart';

/// 系统托盘（macOS/Windows 原生实现，经 MethodChannel 接收菜单事件）：
/// 托盘菜单提供「配置 / 退出」；「配置」显示并聚焦主窗口，「退出」先停止本机内核再终止进程。
/// 窗口关闭按钮被拦截为隐藏到托盘，只有通过托盘「退出」才会真正退出。
class AppTray with WindowListener {
  AppTray._();
  static final AppTray instance = AppTray._();

  static const _channel = MethodChannel('avora/tray');
  bool _initialized = false;
  Future<void> _closeFuture = Future.value();
  Future<void>? _quitting;
  void Function()? checkUpdate;
  bool updateOwnsExit = false;
  bool get quitting => _quitting != null;

  /// Upper bound for the kernel's graceful stop on quit: a hung kernel must
  /// not keep the app (or a macOS Cmd-Q / logout) waiting forever.
  static Duration quitTimeout = const Duration(seconds: 5);

  /// Stops the local kernel off the UI isolate (tests replace it).
  static Future<void> Function() stopKernel = () => stopAsync();

  Future<void> init() async {
    if (_initialized) return;
    _initialized = true;
    _channel.setMethodCallHandler((call) async {
      switch (call.method) {
        case 'config':
          await showConfig();
        case 'checkUpdate':
          await showConfig();
          checkUpdate?.call();
        case 'quit':
          await quit();
      }
    });
    windowManager.addListener(this);
    await windowManager.setPreventClose(true);
    if (Platform.isWindows || Platform.isMacOS) {
      await _channel.invokeMethod<void>('setLabels', {
        'settings': l10n.traySettings,
        'update': l10n.updateCheck,
        'quit': l10n.trayQuit,
      });
    }
  }

  Future<void> showConfig() async {
    await _closeFuture;
    if (Platform.isMacOS) {
      await _channel.invokeMethod<void>('showDock');
    }
    await windowManager.show();
    await windowManager.focus();
  }

  /// The one quit path (tray 退出, macOS Cmd-Q / Dock / logout via the
  /// native side, audit3 P2-11): stop the kernel gracefully within
  /// [quitTimeout], tell the native side termination may proceed, then
  /// destroy the window. Re-entrant calls share the same run.
  Future<void> quit() =>
      updateOwnsExit ? Future.value() : _quitting ??= _quit();

  Future<void> exitForUpdate() async {
    if (Platform.isMacOS) await _channel.invokeMethod<void>('quitReady');
    await windowManager.setPreventClose(false);
    await windowManager.destroy();
  }

  Future<void> _quit() async {
    try {
      await _closeFuture;
      try {
        await stopKernel().timeout(quitTimeout);
      } catch (_) {}
      try {
        await _channel.invokeMethod<void>('quitReady');
      } catch (_) {}
      await windowManager.setPreventClose(false);
      await windowManager.destroy();
    } catch (_) {
      _quitting = null;
      rethrow;
    }
  }

  @override
  void onWindowClose() {
    _closeFuture = _hideConfig();
  }

  Future<void> _hideConfig() async {
    try {
      await windowManager.hide();
      if (Platform.isMacOS) {
        await _channel.invokeMethod<void>('hideDock');
      }
    } catch (_) {}
  }
}
