import 'package:flutter/foundation.dart' show SynchronousFuture;
import 'package:flutter/widgets.dart';
import 'package:shadcn_flutter/shadcn_flutter.dart' show ShadcnLocalizations;
// The pinned shadcn_flutter ships only English and does not export its
// concrete fallback from the public barrel. Reuse it for unused controls.
// ignore: implementation_imports
import 'package:shadcn_flutter/src/components/locale/shadcn_localizations_en.dart';

import 'l10n/generated/app_localizations.dart';
export 'l10n/generated/app_localizations.dart' show AppLocalizations;

/// Resolve once per launch, before loading the native catalog. The same
/// translations also serve status formatters without a BuildContext, the
/// tray and worker isolates. Never persist translated strings as IDs.
Locale resolveLocale(Locale system, {String? override}) {
  final code = override?.trim().toLowerCase().split(RegExp('[-_.]')).first;
  final languages = AppLocalizations.supportedLocales;
  for (final language in [code, system.languageCode]) {
    for (final locale in languages) {
      if (locale.languageCode == language) return locale;
    }
  }
  return const Locale('en');
}

Locale _locale = const Locale('en');
Locale get appLocale => _locale;
AppLocalizations? _messages;
AppLocalizations get l10n => _messages ??= lookupAppLocalizations(_locale);

void initializeLocale(Locale system, {String? override}) {
  _locale = resolveLocale(system, override: override);
  _messages = null;
}

const appDelegates = [
  ...AppLocalizations.localizationsDelegates,
  _ChineseControlsDelegate(),
];

class _ChineseControlsDelegate
    extends LocalizationsDelegate<ShadcnLocalizations> {
  const _ChineseControlsDelegate();
  @override
  bool isSupported(Locale locale) => locale.languageCode == 'zh';
  @override
  Future<ShadcnLocalizations> load(Locale locale) =>
      SynchronousFuture(_ChineseControls(lookupAppLocalizations(locale)));
  @override
  bool shouldReload(_ChineseControlsDelegate old) => false;
}

/// Text editing menus are supplied by shadcn, not by Material.
class _ChineseControls extends ShadcnLocalizationsEn {
  _ChineseControls(this.messages) : super('zh');
  final AppLocalizations messages;
  @override
  String get buttonCancel => messages.cancel;
  @override
  String get buttonSave => messages.save;
  @override
  String get menuCut => messages.cut;
  @override
  String get menuCopy => messages.copy;
  @override
  String get menuPaste => messages.paste;
  @override
  String get menuSelectAll => messages.selectAll;
  @override
  String get menuUndo => messages.undo;
  @override
  String get menuRedo => messages.redo;
  @override
  String get menuDelete => messages.delete;
  @override
  String get menuShare => messages.share;
  @override
  String get menuSearchWeb => messages.webSearch;
  @override
  String get menuLiveTextInput => messages.liveText;
}
