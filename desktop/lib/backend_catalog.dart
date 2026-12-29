import 'i18n.dart';

/// Scheme types as described by the kernel's `backends` action. The desktop
/// draws its forms from these; capabilities and validation stay in Go.
class BackendProfile {
  const BackendProfile({
    required this.provider,
    required this.type,
    required this.label,
    required this.short,
    this.executable,
    this.loginCommand,
    this.needsApiKey = false,
    this.cloud = false,
    this.defaultBaseURL = '',
    this.efforts = const [],
    this.limits = const BackendLimits(),
    this.known = true,
  });

  factory BackendProfile.fromJson(Map<String, dynamic> j) {
    String? text(String key) {
      final v = j[key] as String?;
      return v == null || v.isEmpty ? null : v;
    }

    return BackendProfile(
      provider: j['short'] as String,
      type: j['type'] as String,
      label: j['label'] as String,
      short: j['name'] as String,
      executable: text('executable'),
      loginCommand: text('login_command'),
      needsApiKey: j['needs_api_key'] == true,
      cloud: j['cloud'] == true,
      defaultBaseURL: j['default_base_url'] as String? ?? '',
      efforts: [
        for (final e in (j['efforts'] as List? ?? const []))
          if (e != 'default') e as String,
      ],
      limits: BackendLimits.fromJson(
        (j['limits'] as Map?)?.cast<String, dynamic>() ?? const {},
      ),
    );
  }

  /// A stored scheme whose type this build does not know: shown, not edited.
  factory BackendProfile.unknown(String? type) => BackendProfile(
    provider: type ?? '',
    type: type ?? '',
    label: l10n.unknownType(type ?? l10n.emptyType),
    short: type ?? l10n.unknown,
    known: false,
  );

  final String provider;
  final String type;
  final String label;
  final String short;
  final String? executable;
  final String? loginCommand;
  final bool needsApiKey;
  final bool cloud;
  final String defaultBaseURL;

  /// Reasoning efforts a scheme may store, besides default.
  final List<String> efforts;

  /// Which scheme token limits this backend type enforces.
  final BackendLimits limits;
  final bool known;
  bool get isCLI => executable != null;
}

List<BackendProfile> backendProfiles = const [];

/// Replaces the catalog with the kernel's `backends` answer.
void loadBackendProfiles(List<dynamic> data) {
  backendProfiles = [
    for (final b in data)
      BackendProfile.fromJson((b as Map).cast<String, dynamic>()),
  ];
}

BackendProfile backendForProvider(String provider) =>
    backendProfiles.firstWhere(
      (p) => p.provider == provider,
      orElse: () => BackendProfile.unknown(provider),
    );
BackendProfile backendForType(String? type) => backendProfiles.firstWhere(
  (p) => p.type == type,
  orElse: () => BackendProfile.unknown(type),
);

/// The kernel's backend.Limits: a limit the backend cannot enforce is not
/// offered (and the kernel refuses to store it).
class BackendLimits {
  const BackendLimits({
    this.maxOutput = false,
    this.maxOutputVia = '',
    this.defaultMaxOutput = 0,
    this.contextWindow = false,
    this.contextVia = '',
    this.contextDetect = '',
  });

  factory BackendLimits.fromJson(Map<String, dynamic> j) => BackendLimits(
    maxOutput: j['max_output'] == true,
    maxOutputVia: j['max_output_via'] as String? ?? '',
    defaultMaxOutput: j['default_max_output'] as int? ?? 0,
    contextWindow: j['context_window'] == true,
    contextVia: j['context_via'] as String? ?? '',
    contextDetect: j['context_detect'] as String? ?? '',
  );

  final bool maxOutput;
  final String maxOutputVia;
  final int defaultMaxOutput;
  final bool contextWindow;
  final String contextVia;
  final String contextDetect;
  bool get any => maxOutput || contextWindow;

  /// Placeholder of an empty field: what applies when the user sets nothing.
  String get maxOutputPlaceholder => defaultMaxOutput > 0
      ? l10n.avoraDefaultValue(defaultMaxOutput)
      : l10n.providerDefault;
  String get contextPlaceholder => contextDetect.isNotEmpty
      ? l10n.detectFrom(contextDetect)
      : l10n.unknownNoCheck;
}

/// Display text of one kernel limit state ({state, value, source, estimate}),
/// keeping unknown, vendor default, detected and user-set apart.
String limitStateLabel(Map<String, dynamic>? s) {
  if (s == null) return l10n.unknown;
  final v = s['value'] as int? ?? 0;
  final src = s['source'] as String? ?? '';
  final est = s['estimate'] == true ? l10n.estimateSuffix : '';
  switch (s['state']) {
    case 'user':
      return l10n.userLimit(v, est);
    case 'detected':
      return l10n.detectedLimit(v, src, est);
    case 'vendor_default':
      return l10n.vendorLimit;
    case 'avora_default':
      return l10n.avoraLimit(v);
    case 'unsupported':
      return l10n.limitUnsupported;
    case 'unknown':
      return src.isEmpty ? l10n.limitUnknown : l10n.limitDeferred(src);
  }
  return l10n.unknown;
}
