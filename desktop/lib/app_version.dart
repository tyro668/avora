/// App version injected via `--dart-define=AVORA_VERSION=...` by the build and
/// debug scripts; falls back to the current pubspec version when run directly.
const String appVersion = String.fromEnvironment(
  'AVORA_VERSION',
  defaultValue: '2.1.18',
);

/// Human-readable version label shown on the home page.
String get appVersionLabel {
  final v = appVersion.trim();
  if (v.isEmpty) return 'Avora';
  return v.startsWith('v') ? 'Avora $v' : 'Avora v$v';
}
