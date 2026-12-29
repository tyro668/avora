import 'i18n.dart';

/// App version injected via `--dart-define=AVORA_VERSION=...` by the build and
/// debug scripts; falls back to the current pubspec version when run directly.
const String appVersion = String.fromEnvironment(
  'AVORA_VERSION',
  defaultValue: '2.1.23',
);

/// Human-readable version label shown on the home page.
String get appVersionLabel {
  final v = appVersion.trim();
  if (v.isEmpty) return l10n.brand;
  final version = v.startsWith('v') ? v : 'v$v';
  return '${l10n.brand} $version';
}
