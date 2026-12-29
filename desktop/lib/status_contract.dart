import 'dart:convert';

import 'i18n.dart';

// Desktop status contract (docs/desktop-status-contract.md): the kernel's
// `connections[]` is the only source of connection state and access rules.

class ConnectionInfo {
  const ConnectionInfo({
    required this.id,
    required this.saasName,
    required this.issuer,
    required this.tenant,
    required this.state,
    required this.connected,
    required this.runningTasks,
    required this.maxConcurrency,
    required this.allow,
    required this.paused,
    required this.lastError,
    required this.deviceId,
    required this.displayUrl,
    required this.transport,
    required this.e2ee,
  });

  final String id;
  final String saasName;
  final String issuer;
  final String tenant;

  /// online | connecting | disconnected | revoked | error
  final String state;
  final bool connected;
  final int runningTasks;
  final int maxConcurrency;

  /// Models this SaaS may use ("adapter/model", "adapter/*" or "*").
  final List<String> allow;
  final bool paused;
  final String lastError;
  final String deviceId;
  final String displayUrl;
  final String transport;
  final bool e2ee;

  String get title =>
      saasName.isNotEmpty ? saasName : (tenant.isNotEmpty ? tenant : id);

  /// Localized label for the badge; never the raw kernel string.
  String get stateLabel => switch (state) {
    'online' => l10n.online,
    'connecting' => l10n.connecting,
    'disconnected' ||
    'paused' => paused || state == 'paused' ? l10n.paused : l10n.disconnected,
    'revoked' => l10n.revoked,
    'error' => l10n.error,
    'unknown' => l10n.unknownState,
    _ => connected ? l10n.online : l10n.unknownState,
  };

  /// Colour level of the state badge/dot. Green only when the LMBP session
  /// is actually up (`connected`).
  StatusLevel get level => connected
      ? StatusLevel.ok
      : switch (state) {
          'connecting' => StatusLevel.warn,
          'error' || 'revoked' => StatusLevel.error,
          _ => StatusLevel.off,
        };

  bool get failed => !connected && (state == 'error' || state == 'revoked');

  bool allows(String model) {
    final adapter = model.split('/').first;
    return allow.any((e) => e == '*' || e == model || e == '$adapter/*');
  }

  static String _s(Object? v) => v == null ? '' : '$v';
  static int _i(Object? v) => v is num ? v.toInt() : 0;

  factory ConnectionInfo.fromJson(Map<String, dynamic> m) => ConnectionInfo(
    id: _s(m['id']),
    saasName: _s(m['saas_name']),
    issuer: _s(m['issuer']),
    tenant: _s(m['tenant']),
    state: _s(m['state']).isEmpty
        ? (m['connected'] == true ? 'online' : 'connecting')
        : _s(m['state']),
    connected: m['connected'] == true,
    runningTasks: _i(m['running_tasks']),
    maxConcurrency: _i(m['max_concurrency']),
    allow: ((m['allow'] as List?) ?? const []).map((e) => '$e').toList(),
    paused: m['paused'] == true,
    lastError: _s(m['last_error']),
    deviceId: _s(m['device_id']),
    displayUrl: _s(m['display_url']).isNotEmpty
        ? _s(m['display_url'])
        : _s(m['remote_url']),
    transport: _s(m['transport']),
    e2ee: m['e2ee'] == true,
  );
}

class DesktopStatus {
  const DesktopStatus({
    required this.connections,
    required this.runningTasks,
    this.stale = false,
    this.cleanupWarning,
    this.cleanupPending = 0,
  });

  /// Number of revoked connections whose key files are not deleted yet.
  final int cleanupPending;

  /// Kernel `warning` while revoked connections still have undeleted key
  /// files (`cleanup_pending`); kept until a retry at startup succeeds.
  final String? cleanupWarning;

  final List<ConnectionInfo> connections;

  final int runningTasks;

  int get total => connections.length;
  int get online => connections.where((c) => c.connected).length;
  bool get paired => connections.isNotEmpty;
  bool get anyConnected => online > 0;

  String get label {
    if (stale) return l10n.unknownState;
    if (total == 0) return l10n.notConnected;
    return '${anyConnected ? l10n.connected : l10n.notConnected} $online/$total';
  }

  /// True when the last status refresh failed: the connections below are
  /// the last known ones and their live state is unknown.
  final bool stale;

  factory DesktopStatus.parse(Map<String, dynamic>? s) {
    final running = s?['running_tasks'] is num
        ? (s!['running_tasks'] as num).toInt()
        : 0;
    final stale = s?['stale'] == true;
    final raw = s?['connections'];
    final connections = raw is List ? raw.whereType<Map>() : const <Map>[];
    final pending = s?['cleanup_pending'];
    return DesktopStatus(
      stale: stale,
      cleanupWarning: cleanupDetails(s),
      cleanupPending: pending is List ? pending.length : 0,
      runningTasks: running,
      connections: connections.map((entry) {
        final m = entry.cast<String, dynamic>();
        return ConnectionInfo.fromJson(
          stale ? {...m, 'state': 'unknown', 'connected': false} : m,
        );
      }).toList(),
    );
  }
}

/// Keep filenames and localized remediation, not raw OS diagnostics. Both
/// the persistent banner and immediate revoke result share this formatter.
String? cleanupDetails(Map<String, dynamic>? status) {
  if (status == null) return null;
  final pending = status['cleanup_pending'];
  final files = pending is List
      ? pending.whereType<String>().toList()
      : <String>[];
  final errors = status['cleanup_errors'];
  final issues = errors is List
      ? errors.whereType<String>().toList()
      : <String>[];
  final warning = status['warning'];
  if (files.isEmpty &&
      issues.isEmpty &&
      (warning is! String || warning.isEmpty)) {
    return null;
  }
  final diagnostic = [
    ...issues,
    if (warning is String) warning,
  ].join(' ').toLowerCase();
  final access =
      diagnostic.contains('permission denied') ||
      diagnostic.contains('access is denied') ||
      diagnostic.contains('operation not permitted');
  final reason = access ? l10n.cleanupPermission : l10n.cleanupCheck;
  return [reason, ...files].join('\n');
}

/// Colour level shared by the status bar pill, connection badges and the
/// connection dialog summary: ok = green, warn = amber, error = red,
/// off = grey.
enum StatusLevel { ok, warn, error, off }

/// The status bar pill: label and colour from the per-connection states
/// (same source as the connection dialog), never from "paired" alone.
class BarStatus {
  const BarStatus(this.level, this.label, {this.errors = 0});
  final StatusLevel level;
  final String label;
  final int errors;
}

BarStatus barStatus(DesktopStatus ds) {
  if (ds.stale) return BarStatus(StatusLevel.off, l10n.unknownState);
  final total = ds.total;
  if (total == 0) return BarStatus(StatusLevel.off, l10n.notConnected);
  final online = ds.online;
  final errors = ds.connections.where((c) => c.failed).length;
  final err = errors > 0 ? l10n.errorsSuffix(errors) : '';
  if (online == total) {
    return BarStatus(StatusLevel.ok, l10n.allOnline(online, total));
  }
  if (online > 0) {
    return BarStatus(
      StatusLevel.warn,
      l10n.someOnlineCount(online, total, err),
      errors: errors,
    );
  }
  if (errors > 0) {
    return BarStatus(
      StatusLevel.error,
      l10n.connectionErrorsCount(total, err),
      errors: errors,
    );
  }
  if (ds.connections.any((c) => c.state == 'connecting')) {
    return BarStatus(StatusLevel.warn, l10n.connectingCount(total));
  }
  return BarStatus(StatusLevel.off, l10n.offlineCount(total));
}

/// Readable kernel start error: drops the Dart "Exception: " prefix.
String cleanError(Object e) {
  var s = '$e'.trim();
  for (final p in ['Exception: ', 'StateError: ', 'Bad state: ']) {
    if (s.startsWith(p)) s = s.substring(p.length);
  }
  return s;
}

// Diagnostics can contain a URL, a server-supplied message or wire terms.
// Only use them to choose copy; never use them to grant access or retry.
String pairingHint(Object error) {
  final e = cleanError(error).toLowerCase();
  if (e.startsWith('already connected to this saas')) {
    return l10n.alreadyPaired;
  }
  if (e.startsWith('consent_denied')) return l10n.notAuthorized;
  if (e.startsWith('pairing code expired')) return l10n.pairAgain;
  if (e.startsWith('signed gateway metadata') ||
      e.startsWith('gateway identity') ||
      e.startsWith('gateway metadata') ||
      e.startsWith('gateway jwks') ||
      e.startsWith('gateway token key') ||
      e.contains('certificate')) {
    return l10n.unsafeApp;
  }
  if (e.startsWith('save identity.json') ||
      e.contains('no space left') ||
      e.contains('permission denied')) {
    return l10n.saveConnectionError;
  }
  if (e.startsWith('unsupported pair link') ||
      e.startsWith('not an lmbp://pair') ||
      e.startsWith('duplicate parameter') ||
      e.startsWith('not an origin') ||
      e.startsWith('invalid tenant')) {
    return l10n.invalidPairingLink;
  }
  return l10n.pairingFailed;
}

/// Use provider diagnostics only for classification. They may include request
/// contents, credentials, paths or a message in the wrong language.
String schemeHint(Object error) {
  final e = cleanError(error).toLowerCase();
  if (e.contains('scheme name already exists')) return l10n.nameTaken;
  if (e.contains('deadline exceeded') ||
      e.contains('timed out') ||
      e.contains('timeout')) {
    return l10n.schemeTimeout;
  }
  if (e.contains('reasoning effort')) return l10n.schemeEffortUnavailable;
  if (e.contains('login required') || e.contains('not logged in')) {
    return l10n.signInRequired;
  }
  if (e.contains('executable file not found')) return l10n.schemeCliMissing;
  if (e.contains('connection refused') || e.contains('no such host')) {
    return l10n.schemeUnreachable;
  }
  return kernelErrorHint(e)?.message ?? l10n.checkSetup;
}

String connectionHint(ConnectionInfo c) {
  if (c.state == 'revoked') return l10n.expiredGrant;
  if (c.state == 'error') return l10n.savedConnectionFailed;
  if (c.paused) return l10n.connectionPaused;
  final e = c.lastError.toLowerCase();
  if (e.contains('gateway refused lmbp')) {
    return l10n.versionMismatch;
  }
  if (e.contains('certificate') || e.contains('gateway identity mismatch')) {
    return l10n.verifyFailed;
  }
  return l10n.networkFailed;
}

/// Plain-language hint for well-known kernel start failures, or null.
({String title, String message})? kernelErrorHint(String error) {
  final e = error.toLowerCase();
  if (e.contains('historical profile in use')) {
    return (title: l10n.legacyBusy, message: l10n.legacyBusyHelp);
  }
  if (e.contains('data directory in use')) {
    return (title: l10n.dataBusy, message: l10n.dataBusyHelp);
  }
  if (e.contains('database is locked') ||
      e.contains('resource temporarily unavailable')) {
    return (title: l10n.databaseBusy, message: l10n.databaseBusyHelp);
  }
  if (e.contains('permission denied') || e.contains('access is denied')) {
    return (title: l10n.noFolderAccess, message: l10n.folderHelp);
  }
  if (e.contains('no space left')) {
    return (title: l10n.diskFull, message: l10n.diskHelp);
  }
  return null;
}

/// One row of the per-connection model permission editor.
class PolicyEntry {
  const PolicyEntry(this.id, this.note, {this.label = '', this.detail = ''});

  /// Display only (never stored): the scheme name, e.g. "gpt-6.1-sol_1".
  final String label;

  /// Display only: secondary text, e.g. the upstream model "gpt-6.1-sol".
  final String detail;

  /// "adapter/model", "adapter/*" or "*" — exactly what is stored in allow.
  final String id;

  /// Why the row is special (disabled adapter, wildcard, unknown model).
  final String note;

  bool get isWildcard => id == '*' || id.endsWith('/*');
}

/// Rows for editing allow: every adapter model (enabled or disabled), plus
/// every allow entry that is not a concrete current model (wildcards and
/// models that no longer exist), so that saving never drops an
/// authorization the user did not touch.
List<PolicyEntry> policyEntries(
  List<Map<String, dynamic>> adapters,
  List<String> allow,
) {
  final out = <PolicyEntry>[];
  final seen = <String>{};
  final labels = schemeLabels(adapters);
  final names = schemeNames(adapters);
  for (final e in allow) {
    if ((e == '*' || e.endsWith('/*')) && seen.add(e)) {
      final scheme = e == '*' ? '' : names[e.substring(0, e.length - 2)] ?? '';
      out.add(
        PolicyEntry(
          e,
          e == '*' ? l10n.allWildcard : l10n.profileWildcard,
          label: e == '*'
              ? l10n.allLocalModels
              : (scheme.isEmpty ? e : l10n.allProfileModels(scheme)),
        ),
      );
    }
  }
  for (final a in adapters) {
    for (final m
        in (a['models'] as List?)?.cast<String>() ?? const <String>[]) {
      final id = '${a['id']}/$m';
      if (seen.add(id)) {
        out.add(
          PolicyEntry(
            id,
            a['enabled'] == true ? '' : l10n.disabledGrant,
            label: labels[id] ?? id,
            detail: m,
          ),
        );
      }
    }
  }
  for (final e in allow) {
    if (seen.add(e)) out.add(PolicyEntry(e, l10n.missingGrant));
  }
  return out;
}

/// Whether model id is already granted by a wildcard in selected.
bool coveredByWildcard(String id, Set<String> selected) {
  if (id == '*' || id.endsWith('/*')) return false;
  final adapter = id.split('/').first;
  return selected.contains('*') || selected.contains('$adapter/*');
}

/// Editing state of one connection's allow list with the 允许全部模型
/// switch. The switch stands for "*"; the per-model selection is kept
/// while it is on, so turning it off restores what the user had picked.
class ModelAccess {
  /// [models]: the concrete model ids shown in the list. A policy that
  /// already is "*" starts with all of them checked once the switch is off.
  ModelAccess(Iterable<String> allow, {Iterable<String> models = const []})
    : all = allow.contains('*'),
      selected = {
        for (final e in allow)
          if (e != '*') e,
      } {
    if (all) {
      selected.addAll([
        for (final m in models)
          if (m != '*' && !m.endsWith('/*')) m,
      ]);
    }
  }

  /// 允许全部模型 (stored as "*").
  bool all;

  /// Per-model selection ("adapter/model", "adapter/*", unknown ids).
  final Set<String> selected;

  /// Whether model id is granted (checked) under the current state.
  bool covers(String id) =>
      all || selected.contains(id) || coveredByWildcard(id, selected);

  /// What is stored: exactly ["*"] with the switch on, else the selection.
  List<String> get allow => all ? const ['*'] : (selected.toList()..sort());
}

/// Result lines of connection_revoke: the removal and, separately, a failed
/// key cleanup (the kernel sets `warning` but the connection is gone).
List<({String text, bool error})> revokeOutcome(
  Map<String, dynamic> r,
  String title,
) {
  final out = <({String text, bool error})>[
    (text: l10n.connectionRemoved(title), error: false),
  ];
  final details = cleanupDetails(r);
  if (details != null) {
    out.add((text: l10n.keyRemovalFailed(details), error: true));
  }
  return out;
}

/// After a failed pair_approve: true when the kernel still holds the
/// consent request (pair_status state "consent"), so the same consent page
/// can simply retry; otherwise the UI must restart pairing.
bool approveRetryable(Map<String, dynamic>? pairStatus) =>
    pairStatus?['state'] == 'consent';

/// Scheme (adapter) id -> trimmed display name ("" when unnamed).
Map<String, String> schemeNames(List<Map<String, dynamic>> adapters) => {
  for (final a in adapters) '${a['id']}': '${a['name'] ?? ''}'.trim(),
};

/// Display label per stored model id ("adapter/model"): the scheme name,
/// plus the model when a scheme serves several, and the adapter id when two
/// schemes still share a name (older configs). Falls back to the id.
/// Display only: allow lists and requests keep the ids.
Map<String, String> schemeLabels(List<Map<String, dynamic>> adapters) {
  final raw = <String, String>{};
  for (final a in adapters) {
    final name = '${a['name'] ?? ''}'.trim();
    final models = (a['models'] as List?)?.cast<String>() ?? const <String>[];
    for (final m in models) {
      final id = '${a['id']}/$m';
      raw[id] = name.isEmpty ? id : (models.length > 1 ? '$name · $m' : name);
    }
  }
  final count = <String, int>{};
  for (final v in raw.values) {
    count[v.toLowerCase()] = (count[v.toLowerCase()] ?? 0) + 1;
  }
  return {
    for (final e in raw.entries)
      e.key: (count[e.value.toLowerCase()] ?? 0) > 1 && e.value != e.key
          ? '${e.value} (${e.key.split('/').first})'
          : e.value,
  };
}

/// The allow list as readable text for the connection tile.
String allowSummary(List<String> allow, List<Map<String, dynamic>> adapters) {
  if (allow.isEmpty) return l10n.noGrantedModels;
  if (allow.contains('*')) return l10n.allLocalModels;
  final byId = {for (final e in policyEntries(adapters, allow)) e.id: e.label};
  return allow.map((e) => (byId[e] ?? '').isEmpty ? e : byId[e]!).join(', ');
}

/// Default name for a new scheme: the model itself when free, else `<model>_<n>` with the smallest n >= 2
/// not used by another scheme (trimmed, case-insensitive), so a new scheme
/// usually needs no renaming. Mirrors connector.DefaultSchemeName.
String defaultSchemeName(String model, Iterable<String> taken) {
  var m = model.trim();
  if (m.isEmpty) m = 'scheme';
  final used = {for (final t in taken) t.trim().toLowerCase()};
  final first = _withSuffix(m, '');
  if (!used.contains(first.toLowerCase())) return first;
  for (var n = 2; ; n++) {
    final c = _withSuffix(m, '_$n');
    if (!used.contains(c.toLowerCase())) return c;
  }
}

/// Scheme name limit in UTF-8 bytes (connector.MaxSchemeNameBytes).
const maxSchemeNameBytes = 100;

/// Cuts s to at most n UTF-8 bytes at a character boundary.
String clipSchemeNameBytes(String s, int n) {
  var used = 0;
  final out = StringBuffer();
  for (final r in s.runes) {
    final b = utf8.encode(String.fromCharCode(r)).length;
    if (used + b > n) break;
    used += b;
    out.writeCharCode(r);
  }
  return out.toString().trim();
}

String _withSuffix(String base, String suffix) =>
    clipSchemeNameBytes(base, maxSchemeNameBytes - utf8.encode(suffix).length) +
    suffix;

/// Inline validation for a scheme name; null when acceptable. exceptId is
/// the scheme being edited (its own name never conflicts).
String? schemeNameError(
  String name,
  List<Map<String, dynamic>> adapters, {
  String? exceptId,
}) {
  final k = name.trim().toLowerCase();
  if (k.isEmpty) return null; // the kernel fills a default
  if (utf8.encode(name.trim()).length > maxSchemeNameBytes) {
    return l10n.profileTooLong(maxSchemeNameBytes);
  }
  for (final a in adapters) {
    if (exceptId != null && '${a['id']}' == exceptId) continue;
    if ('${a['name'] ?? ''}'.trim().toLowerCase() == k) {
      return l10n.duplicateProfile(name.trim());
    }
  }
  return null;
}

/// Overall state of the paired connections, for the connection dialog
/// header. Derived only from per-connection `state` so it never contradicts
/// the status bar (which uses the same `connected` flags).
enum ConnSummaryKind {
  online,
  partial,
  connecting,
  disconnected,
  revoked,
  error,
  unknown,
  none,
}

class ConnSummary {
  const ConnSummary(this.kind, this.title);
  final ConnSummaryKind kind;
  final String title;
}

ConnSummary connectionSummary(DesktopStatus ds) {
  final total = ds.total;
  if (total == 0) return ConnSummary(ConnSummaryKind.none, l10n.notConnected);
  if (ds.stale) return ConnSummary(ConnSummaryKind.unknown, l10n.unknownState);
  final online = ds.online;
  String agg(String s) => total > 1 ? l10n.onlineCount(s, online, total) : s;
  if (online == total) {
    return ConnSummary(ConnSummaryKind.online, agg(l10n.connected));
  }
  if (online > 0) {
    return ConnSummary(ConnSummaryKind.partial, agg(l10n.someOnline));
  }
  final states = ds.connections.map((c) => c.state).toSet();
  if (states.contains('connecting')) {
    return ConnSummary(ConnSummaryKind.connecting, agg(l10n.connecting));
  }
  if (states.contains('error')) {
    return ConnSummary(ConnSummaryKind.error, agg(l10n.connectionProblem));
  }
  if (states.length == 1 && states.single == 'revoked') {
    return ConnSummary(ConnSummaryKind.revoked, agg(l10n.accessRevoked));
  }
  if (states.length == 1 && states.single == 'disconnected') {
    return ConnSummary(ConnSummaryKind.disconnected, agg(l10n.disconnected));
  }
  if (states.contains('unknown')) {
    return ConnSummary(ConnSummaryKind.unknown, agg(l10n.unknownState));
  }
  return ConnSummary(ConnSummaryKind.disconnected, agg(l10n.notConnected));
}
