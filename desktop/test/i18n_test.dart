import 'dart:convert';
import 'dart:io';
import 'dart:ui' show Locale;

import 'package:avora_ui/app_version.dart';
import 'package:avora_ui/i18n.dart';
import 'package:avora_ui/native_api.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('system language, regional variants, override and fallback', () {
    const zh = Locale('zh', 'CN');
    const fr = Locale('fr');
    expect(resolveLocale(zh).languageCode, 'zh');
    expect(resolveLocale(fr).languageCode, 'en');
    expect(resolveLocale(fr, override: ' ZH-Hans ').languageCode, 'zh');
    expect(resolveLocale(zh, override: 'en_US.UTF-8').languageCode, 'en');
    expect(resolveLocale(zh, override: 'unsupported').languageCode, 'zh');
  });

  test('translations and named placeholders stay in sync', () {
    Map<String, dynamic> messages(String lang) =>
        (jsonDecode(File('lib/l10n/app_$lang.arb').readAsStringSync())
              as Map<String, dynamic>)
          ..removeWhere((key, value) => key.startsWith('@'));
    final en = messages('en'), zh = messages('zh');
    expect(en.keys.toSet(), zh.keys.toSet());
    Set<String> vars(String text) =>
        RegExp(r'\{\w+\}').allMatches(text).map((m) => m[0]!).toSet();
    for (final key in en.keys) {
      expect(en[key], isNot(matches(RegExp(r'[\u3400-\u9fff]'))), reason: key);
      expect(vars(en[key]), vars(zh[key]), reason: key);
    }
  });

  test('brand, tray and live hints use the same locale', () {
    addTearDown(() {
      NativeApi.debugTransport = null;
      initializeLocale(const Locale('zh'));
    });
    for (final lang in ['zh', 'en']) {
      initializeLocale(Locale(lang));
      expect(l10n.brand, lang == 'zh' ? 'Avora · 安若拉' : 'Avora');
      expect(appVersionLabel, startsWith(l10n.brand));
      expect(l10n.traySettings, lang == 'zh' ? '配置' : 'Settings');
      expect(l10n.trayQuit, lang == 'zh' ? '退出' : 'Quit');
      NativeApi.debugTransport = (p) {
        expect(p['locale'], lang);
        return <String, dynamic>{};
      };
      NativeApi.instance.liveTasks();
    }
  });
}
