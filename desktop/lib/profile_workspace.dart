// ignore_for_file: curly_braces_in_flow_control_structures, implicit_call_tearoffs
import 'dart:async';
import 'dart:io';

import 'package:shadcn_flutter/shadcn_flutter.dart';

import 'i18n.dart';
import 'app_dialog.dart';
import 'app_version.dart';
import 'backend_catalog.dart';
import 'model_capabilities.dart';

import 'native_api.dart';
import 'status_contract.dart';
import 'tokens.dart';
import 'ui_kit.dart';

enum _TestPhase { testing, completed, failed }

/// Result of the last connection test of a scheme (this session only).
class SchemeTest {
  const SchemeTest(
    this.ok,
    this.ms,
    this.at,
    this.message,
    this.models, {
    this.limits = const {},
  });
  final bool ok;
  final int ms;
  final DateTime at;
  final String message;
  final List<String> models;

  /// Token-limit states from test_adapter (context_window, max_output_tokens).
  final Map<String, dynamic> limits;
}

class ProfileWorkspace extends StatefulWidget {
  const ProfileWorkspace({
    super.key,
    required this.api,
    required this.adapters,
    required this.onChanged,
    this.status,
    this.onConnectionTap,
    this.onUsageTap,
    this.onTasksTap,
    this.onUpdateTap,
    this.hasUpdate = false,
    this.usage = const {},
    this.usageError = false,
  });

  /// Total tokens of the last 7 days per scheme id (usage_stats by adapter).
  final Map<String, int> usage;
  final bool usageError;

  final NativeApi api;
  final List<Map<String, dynamic>> adapters;
  final Future<void> Function() onChanged;
  final Map<String, dynamic>? status;
  final VoidCallback? onConnectionTap;
  final VoidCallback? onUsageTap;
  final VoidCallback? onTasksTap;
  final VoidCallback? onUpdateTap;
  final bool hasUpdate;

  @override
  State<ProfileWorkspace> createState() => _ProfileWorkspaceState();
}

class _ProfileWorkspaceState extends State<ProfileWorkspace> {
  final name = TextEditingController();
  final model = TextEditingController();
  final baseURL = TextEditingController();
  final apiKey = TextEditingController();
  final cliPath = TextEditingController(text: 'codex');
  final contextWindow = TextEditingController();
  final maxTokens = TextEditingController();
  String? selectedID;
  String provider = 'codex';
  String reasoning = '';
  String reasoningModel = '';
  List<ModelCapabilities> modelCatalog = [];
  (String?, String, String)? catalogSource;
  int catalogRequest = 0;
  bool isDefault = false;
  bool skipModelProbe = false;
  // A new draft gets a name once, from user input or a committed model choice.
  // Later model changes never rename the scheme.
  bool nameAssigned = true;
  bool dirty = false;
  bool working = false;
  bool codexConnected = false;
  bool checkingCodex = false;
  bool loginPending = false;
  String? loginURL;
  _TestPhase? _phase;
  bool editorOpen = false;
  String? error;
  List<String> codexModels = [];
  // Models fetched from a provider (GET /models or /api/tags) for the picker.
  List<String> providerModels = [];
  bool fetchingModels = false;
  List<String> originalModels = [];
  String originalModel = '';
  Timer? loginPoll;
  String? highlightedID;
  final List<Map<String, dynamic>> pending = [];
  final Map<String, SchemeTest> lastTests = {};
  SchemeTest? editorTest;
  bool advancedOpen = false;

  List<Map<String, dynamic>> get schemes => [...pending, ...widget.adapters];

  Map<String, dynamic>? _schemeById(String? id) {
    if (id == null) return null;
    for (final item in schemes) {
      if (item['id'] == id) return item;
    }
    return null;
  }

  Map<String, dynamic>? get selected => _schemeById(selectedID);

  Map<String, dynamic>? get highlighted => _schemeById(highlightedID);

  bool get creating => selected?['draft'] == true;
  bool get hasReusableKey =>
      selected?['has_api_key'] == true &&
      selected?['type'] == type &&
      selected?['base_url'] == baseURL.text.trim();
  BackendProfile get backend => backendForProvider(provider);
  bool get isCLI => backend.isCLI;
  String get type => backend.type;
  String get executable => cliPath.text.trim().isEmpty
      ? (backend.executable ?? '')
      : cliPath.text.trim();

  (String?, String, String) get discoverySource =>
      (selectedID, provider, executable);

  ModelCapabilities? get currentModelCapabilities {
    if (catalogSource != discoverySource) return null;
    for (final m in modelCatalog) {
      if (m.id == model.text.trim()) return m;
    }
    return null;
  }

  List<EffortOption> get effortOptions => [
    const EffortOption(''),
    if (!isCLI)
      for (final e in backend.efforts) EffortOption(e)
    else if (currentModelCapabilities?.known == true)
      ...currentModelCapabilities!.efforts,
  ];

  String? get effortIssue {
    if (!isCLI || reasoning.isEmpty) return null;
    final info = currentModelCapabilities;
    if (info?.known == true && info!.option(reasoning) == null) {
      return l10n.unsupportedEffort;
    }
    return null;
  }

  void syncModelEffort() {
    if (reasoningModel == model.text.trim()) return;
    reasoningModel = model.text.trim();
    final info = currentModelCapabilities;
    // Default always follows the selected model. Explicit choices follow a
    // pinned variant, or reset when the new model cannot support the old level.
    if (isCLI && reasoning.isNotEmpty) {
      reasoning = info?.hasVariants == true
          ? info!.defaultEffort
          : (info?.option(reasoning) != null ? reasoning : '');
    }
  }

  void selectEffort(String value) {
    setState(() {
      reasoning = value;
      final variant = currentModelCapabilities?.option(value)?.model ?? '';
      if (variant.isNotEmpty) {
        model.text = variant;
        reasoningModel = variant;
        _fillNameFromModel();
      }
      dirty = true;
      _phase = null;
      editorTest = null;
    });
  }

  @override
  void initState() {
    super.initState();
    for (final c in [
      name,
      model,
      baseURL,
      apiKey,
      cliPath,
      contextWindow,
      maxTokens,
    ]) {
      c.addListener(markDirty);
    }
    _pickHighlight();
  }

  @override
  void didUpdateWidget(covariant ProfileWorkspace oldWidget) {
    super.didUpdateWidget(oldWidget);
    _pickHighlight();
    if (selectedID != null && _schemeById(selectedID) == null) {
      selectedID = null;
      editorOpen = false;
    }
  }

  void _pickHighlight() {
    if (_schemeById(highlightedID) != null) return;
    if (schemes.isEmpty) {
      highlightedID = null;
      return;
    }
    final defaults = schemes.where((item) => item['is_default'] == true);
    highlightedID =
        (defaults.isNotEmpty ? defaults.first : schemes.first)['id'] as String?;
  }

  void _stopCodexLogin() {
    loginPoll?.cancel();
    loginPoll = null;
    if (loginPending) {
      loginPending = false;
      loginURL = null;
      unawaited(cancelCodexLoginAsync().catchError((_) {}));
    }
  }

  @override
  void dispose() {
    _stopCodexLogin();
    for (final c in [
      name,
      model,
      baseURL,
      apiKey,
      cliPath,
      contextWindow,
      maxTokens,
    ]) {
      c.removeListener(markDirty);
    }
    apiKey.clear();
    for (final c in [
      name,
      model,
      baseURL,
      apiKey,
      cliPath,
      contextWindow,
      maxTokens,
    ]) {
      c.dispose();
    }
    super.dispose();
  }

  /// Saved scheme names except the one being edited.
  List<String> takenNames() => [
    for (final a in widget.adapters)
      if ('${a['id']}' != selectedID) '${a['name'] ?? ''}',
  ];

  String? get nameError =>
      schemeNameError(name.text, widget.adapters, exceptId: selectedID);

  void _fillNameFromModel() {
    final previousEffort = reasoning;
    syncModelEffort();
    if (mounted && previousEffort != reasoning) setState(() {});
    if (!creating || nameAssigned || !editorOpen) return;
    final chosen = model.text.trim();
    if (chosen.isEmpty || name.text.trim().isNotEmpty) return;
    nameAssigned = true;
    name.text = defaultSchemeName(chosen, takenNames());
  }

  void _selectModel(String value) {
    setState(() {
      model.text = value;
      _fillNameFromModel();
    });
  }

  void markDirty() {
    if (!mounted) return;
    setState(() {
      dirty = true;
      _phase = null;
      editorTest = null;
    });
  }

  void load(Map<String, dynamic> a) {
    _stopCodexLogin();
    selectedID = a['id'] as String;
    highlightedID = selectedID;
    editorOpen = true;
    provider = backendForType(a['type'] as String?).provider;
    // Untitled drafts start empty; saved or manually renamed schemes keep their name.
    nameAssigned = a['draft'] != true || a['name_custom'] == true;
    name.text = nameAssigned
        ? ((a['name'] as String?)?.isNotEmpty == true
              ? a['name'] as String
              : selectedID!)
        : '';
    originalModels = (a['models'] as List?)?.cast<String>() ?? [];
    model.text = originalModels.isEmpty ? '' : originalModels.first;
    originalModel = model.text;
    baseURL.text = a['base_url'] as String? ?? '';
    apiKey.clear();
    cliPath.text =
        (provider == 'codex' ? a['codex_bin'] : a['executable']) as String? ??
        backend.executable ??
        '';
    contextWindow.text = (a['context_window'] as int? ?? 0) == 0
        ? ''
        : '${a['context_window']}';
    maxTokens.text = (a['max_output_tokens'] as int? ?? 0) == 0
        ? ''
        : '${a['max_output_tokens']}';
    reasoning = normalizeEffort(a['reasoning_effort'] as String?);
    reasoningModel = model.text;
    modelCatalog = [];
    catalogSource = null;
    catalogRequest++;
    fetchingModels = false;
    checkingCodex = false;
    codexModels = [];
    isDefault = a['is_default'] == true;
    skipModelProbe = a['skip_model_probe'] == true;
    dirty = false;
    _phase = null;
    editorTest = null;
    advancedOpen = false;
    error = null;
    providerModels = [];
    codexConnected = a['auth_state'] != 'required' && a['health'] == 'ready';
    if (mounted) setState(() {});
    if (isCLI) fetchModels();
  }

  Future<void> addScheme() async {
    if (editorOpen && !await allowDiscard() || !mounted) return;
    final draft = <String, dynamic>{
      'id': 'draft_${DateTime.now().microsecondsSinceEpoch}',
      'name': l10n.unnamedProfile,
      'type': 'codex_app_server',
      'provider': 'codex',
      'models': <String>[],
      'codex_bin': 'codex',
      'enabled': true,
      'is_default': false,
      'draft': true,
    };
    setState(() {
      editorOpen = false;
      dirty = false;
      selectedID = null;
      pending.insert(0, draft);
      highlightedID = draft['id'] as String;
    });
    load(draft);
  }

  Future<void> selectScheme(Map<String, dynamic> scheme) async {
    if (highlightedID == scheme['id'] && !editorOpen) return;
    if (editorOpen && !await allowDiscard() || !mounted) return;
    setState(() {
      highlightedID = scheme['id'] as String?;
      editorOpen = false;
      dirty = false;
      selectedID = null;
    });
  }

  Future<bool> confirm(
    String title,
    String message,
    String action, {
    bool destructive = false,
    Widget? content,
    double maxWidth = 440,
  }) async {
    final result = await showOverlay<bool>(
      context,
      DialogConfiguration<bool>(
        builder: (ctx) => AppDialog(
          title: Text(title),
          maxWidth: maxWidth,
          content: content ?? Text(message),
          actions: [
            AppButton(
              label: l10n.cancel,
              onPressed: () => Navigator.of(ctx).pop(false),
            ),
            AppButton(
              label: action,
              variant: destructive
                  ? ButtonVariant.destructive
                  : ButtonVariant.primary,
              onPressed: () => Navigator.of(ctx).pop(true),
            ),
          ],
        ),
      ),
    ).future;
    return result == true;
  }

  /// Connections whose allow list covers any model of scheme [a].
  List<ConnectionInfo> affectedConnections(Map<String, dynamic> a) {
    final models = (a['models'] as List?)?.cast<String>() ?? const <String>[];
    return [
      for (final c in DesktopStatus.parse(widget.status).connections)
        if (models.any((m) => c.allows('${a['id']}/$m'))) c,
    ];
  }

  Future<bool> allowDiscard() async {
    if (!dirty) return true;
    return confirm(l10n.discardQuestion, l10n.unsavedChanges, l10n.discard);
  }

  Future<void> openEditor(Map<String, dynamic> existing) async {
    if (!mounted ||
        (editorOpen && selectedID != existing['id'] && !await allowDiscard())) {
      return;
    }
    load(existing);
  }

  Future<void> setDefault(Map<String, dynamic> a) async {
    if (a['is_default'] == true) return;
    if (a['draft'] == true) {
      setState(() => error = l10n.saveBeforeDefault);
      return;
    }
    if (!await allowDiscard() || !mounted) return;
    try {
      final body = adapterEditBody(a, {'is_default': true});
      await updateAdapterAsync(body);
      await widget.onChanged();
    } catch (e) {
      if (mounted) setState(() => error = schemeHint(e));
    }
  }

  Future<void> deleteProfile(Map<String, dynamic> a) async {
    if (!await confirm(
          l10n.deleteProfile,
          '',
          l10n.deleteProfile,
          destructive: true,
          content: DeleteSchemeMessage(
            name: '${a['name'] ?? a['id']}',
            affected: [for (final c in affectedConnections(a)) c.title],
          ),
        ) ||
        !mounted)
      return;
    try {
      if (a['draft'] == true) {
        setState(() {
          pending.removeWhere((item) => item['id'] == a['id']);
          if (selectedID == a['id']) {
            _stopCodexLogin();
            apiKey.clear();
            selectedID = null;
            editorOpen = false;
            dirty = false;
          }
          if (highlightedID == a['id']) highlightedID = null;
          _pickHighlight();
        });
        return;
      }
      await deleteAdapterAsync(a['id'] as String);
      if (selectedID == a['id']) {
        _stopCodexLogin();
        apiKey.clear();
        selectedID = null;
      }
      dirty = false;
      await widget.onChanged();
    } catch (e) {
      if (mounted) setState(() => error = schemeHint(e));
    }
  }

  /// ⋮ menu anchored to the row button (not a modal dialog).
  Future<void> options(Map<String, dynamic> a, BuildContext anchor) async {
    String? picked;
    await showDropdown<void>(
      context: anchor,
      alignment: Alignment.topRight,
      anchorAlignment: Alignment.bottomRight,
      offset: const Offset(0, 4),
      builder: (ctx) => SchemeMenu(
        onSelected: (v) {
          picked = v;
          closeOverlay(ctx);
        },
      ),
    ).future;
    if (!mounted) return;
    switch (picked) {
      case 'rename':
        await renameProfile(a);
      case 'default':
        await setDefault(a);
      case 'test':
        await testSaved(a);
      case 'delete':
        await deleteProfile(a);
    }
  }

  /// 测试连接 from the menu: tests the stored configuration of a scheme.
  Future<void> testSaved(Map<String, dynamic> a) async {
    if (a['draft'] == true) {
      openEditor(a);
      return;
    }
    final sw = Stopwatch()..start();
    try {
      final r = await testAdapterAsync(adapterEditBody(a, {}));
      if (!mounted) return;
      setState(() => lastTests['${a['id']}'] = _record(r, sw));
    } catch (e) {
      if (mounted) {
        setState(
          () => lastTests['${a['id']}'] = SchemeTest(
            false,
            sw.elapsedMilliseconds,
            DateTime.now(),
            schemeHint(e),
            const [],
          ),
        );
      }
    }
  }

  SchemeTest _record(Map<String, dynamic> r, Stopwatch sw) {
    final ok = r['health'] == 'ready';
    final models = ((r['models'] as List?) ?? const [])
        .map((e) => '$e')
        .toList();
    return SchemeTest(
      ok,
      sw.elapsedMilliseconds,
      DateTime.now(),
      ok
          ? (models.isEmpty
                ? l10n.modelReady
                : l10n.modelsFound(
                    models.length,
                    models.join(l10n.listSeparator),
                  ))
          : (r['auth_state'] == 'required'
                ? l10n.signInRequired
                : schemeHint(r['error'] ?? '')),
      models,
      limits: (r['limits'] as Map?)?.cast<String, dynamic>() ?? const {},
    );
  }

  Future<void> renameProfile(Map<String, dynamic> a) async {
    final input = TextEditingController(text: '${a['name'] ?? a['id']}');
    final result = await showOverlay<bool>(
      context,
      DialogConfiguration<bool>(
        builder: (ctx) => AppDialog(
          title: Text(l10n.renameProfile),
          content: SizedBox(
            width: 360,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                appTextField(context, controller: input),
                const SizedBox(height: 4),
                Text(
                  l10n.uniqueName,
                  style: AppText.xs.copyWith(color: AppTokens.of(context).fg3),
                ),
              ],
            ),
          ),
          actions: [
            AppButton(
              label: l10n.cancel,
              onPressed: () => Navigator.of(ctx).pop(false),
            ),
            AppButton(
              label: l10n.ok,
              variant: ButtonVariant.primary,
              onPressed: () => Navigator.of(ctx).pop(true),
            ),
          ],
        ),
      ),
    ).future;
    final next = input.text.trim();
    input.dispose();
    if (result != true || !mounted || next.isEmpty || next == a['name']) {
      return;
    }
    final dup = schemeNameError(
      next,
      widget.adapters,
      exceptId: a['draft'] == true ? null : '${a['id']}',
    );
    if (dup != null) {
      setState(() => error = dup);
      return;
    }
    if (a['draft'] == true) {
      setState(() {
        a['name'] = next;
        a['name_custom'] = true;
      });
      return;
    }
    try {
      final body = adapterEditBody(a, {'name': next});
      await updateAdapterAsync(body);
      await widget.onChanged();
    } catch (e) {
      if (mounted) setState(() => error = schemeHint(e));
    }
  }

  Future<void> closeEditor() async {
    if (!await allowDiscard() || !mounted) return;
    _stopCodexLogin();
    apiKey.clear();
    setState(() {
      dirty = false;
      editorOpen = false;
    });
  }

  void changeProvider(String? value) {
    if (value == null || value == provider) return;
    _stopCodexLogin();
    setState(() {
      provider = value;
      cliPath.text = backend.executable ?? '';
      baseURL.text = value == 'ollama' ? 'http://127.0.0.1:11434' : '';
      model.clear();
      reasoning = '';
      reasoningModel = '';
      modelCatalog = [];
      codexModels = [];
      catalogSource = null;
      catalogRequest++;
      fetchingModels = false;
      checkingCodex = false;
      skipModelProbe = false;
      apiKey.clear();
      _phase = null;
      editorTest = null;
      error = null;
      providerModels = [];
      dirty = true;
    });
    if (provider == 'codex') refreshCodex();
  }

  /// Discover models using the configured CLI or provider endpoint.
  Future<void> fetchModels() async {
    if (isCLI) return fetchCatalog();
    if (!isCLI && baseURL.text.trim().isEmpty) {
      setState(() => error = l10n.addressFirst);
      return;
    }
    if (!isCLI &&
        provider != 'ollama' &&
        apiKey.text.trim().isEmpty &&
        !hasReusableKey) {
      setState(() => error = l10n.keyFirst);
      return;
    }
    setState(() {
      fetchingModels = true;
      error = null;
    });
    final requestedProvider = provider;
    final requestedID = selectedID;
    final requestedExecutable = executable;
    try {
      final list = await providerModelsAsync({
        'id': selectedID ?? '',
        'type': type,
        if (isCLI) 'executable': executable,
        'base_url': baseURL.text.trim(),
        'api_key': apiKey.text.trim(),
      });
      if (!mounted ||
          provider != requestedProvider ||
          selectedID != requestedID ||
          executable != requestedExecutable)
        return;
      setState(() {
        providerModels = list;
        if (list.isEmpty) error = l10n.noModelsReturned;
      });
    } catch (e) {
      if (mounted && provider == requestedProvider && selectedID == requestedID)
        setState(() => error = l10n.fetchModelsFailed(schemeHint(e)));
    } finally {
      if (mounted) setState(() => fetchingModels = false);
    }
  }

  Future<void> refreshCodex() async {
    if (provider == 'codex') await fetchCatalog();
  }

  Future<void> fetchCatalog() async {
    final source = discoverySource;
    final request = ++catalogRequest;
    final requestedProvider = provider;
    setState(() {
      if (provider == 'codex') {
        checkingCodex = true;
      } else {
        fetchingModels = true;
      }
      error = null;
    });
    bool current() =>
        mounted && request == catalogRequest && source == discoverySource;
    try {
      final data = await providerCatalogAsync({
        'id': selectedID ?? '',
        'type': type,
        if (provider == 'codex')
          'codex_bin': executable
        else
          'executable': executable,
      });
      if (!current()) return;
      final catalog = data.map(ModelCapabilities.fromJson).toList();
      setState(() {
        modelCatalog = catalog;
        catalogSource = source;
        final ids = catalog.map((m) => m.id).toList();
        if (provider == 'codex') {
          codexModels = ids;
          codexConnected = true;
        } else {
          providerModels = ids;
        }
        // Existing variant/effort mismatches are resolved just as at execution.
        // Discovery never selects an initial model or assigns a scheme name.
        final variant =
            currentModelCapabilities?.option(reasoning)?.model ?? '';
        if (variant.isNotEmpty && variant != model.text) {
          model.text = variant;
          reasoningModel = variant;
        }
      });
    } catch (e) {
      if (current()) {
        setState(() {
          modelCatalog = [];
          catalogSource = null;
          if (provider == 'codex') {
            codexConnected = false;
            codexModels = [];
          } else {
            providerModels = [];
            error = l10n.fetchModelsFailed(schemeHint(e));
          }
        });
      }
    } finally {
      if (mounted && request == catalogRequest) {
        setState(() {
          if (requestedProvider == 'codex') {
            checkingCodex = false;
          } else {
            fetchingModels = false;
          }
        });
      }
    }
  }

  Future<void> connectCodex() async {
    setState(() {
      working = true;
      error = null;
    });
    try {
      final url = await startCodexLoginAsync(
        cliPath.text.trim().isEmpty ? 'codex' : cliPath.text.trim(),
      );
      if (!mounted) return;
      final parsed = Uri.tryParse(url);
      final scheme = parsed?.scheme.toLowerCase() ?? '';
      final host = parsed?.host.toLowerCase() ?? '';
      final safeUrl =
          parsed != null &&
          host.isNotEmpty &&
          !RegExp(r'[\s\x00-\x1F\x7F]').hasMatch(url) &&
          (scheme == 'https' ||
              (scheme == 'http' &&
                  (host == 'localhost' ||
                      host == '::1' ||
                      RegExp(r'^127\.\d+\.\d+\.\d+$').hasMatch(host))));
      if (!safeUrl) {
        unawaited(cancelCodexLoginAsync().catchError((_) {}));
        setState(() => error = l10n.loginBlocked);
        return;
      }
      setState(() {
        loginURL = url;
        loginPending = true;
      });
      if (Platform.isMacOS) {
        await Process.run('open', ['--', url]);
      } else if (Platform.isWindows) {
        await Process.run('explorer.exe', [url]);
      } else {
        await Process.run('xdg-open', [url]);
      }
      loginPoll?.cancel();
      loginPoll = Timer.periodic(
        const Duration(seconds: 3),
        (_) => checkLogin(),
      );
    } catch (e) {
      if (mounted) setState(() => error = l10n.loginStartError(schemeHint(e)));
    } finally {
      if (mounted) setState(() => working = false);
    }
  }

  Future<void> checkLogin() async {
    if (!loginPending || checkingCodex) return;
    checkingCodex = true;
    try {
      final data = await checkCodexLoginAsync();
      if (!mounted) return;
      if (data['complete'] == true) {
        loginPoll?.cancel();
        setState(() {
          loginPending = false;
          loginURL = null;
          codexConnected = true;
          codexModels = (data['models'] as List?)?.cast<String>() ?? [];
        });
      }
    } catch (e) {
      if (mounted) setState(() => error = l10n.loginCheckError(schemeHint(e)));
    } finally {
      checkingCodex = false;
    }
    if (mounted && !loginPending && codexConnected) await refreshCodex();
  }

  Future<void> cancelLogin() async {
    loginPoll?.cancel();
    await cancelCodexLoginAsync();
    if (mounted)
      setState(() {
        loginPending = false;
        loginURL = null;
      });
  }

  Future<void> logoutCodex() async {
    if (!await confirm(
          l10n.disconnectProvider(backend.label),
          l10n.signOutWarning,
          l10n.disconnectAction,
          destructive: true,
        ) ||
        !mounted)
      return;
    setState(() => working = true);
    try {
      await logoutCodexAsync(
        cliPath.text.trim().isEmpty ? 'codex' : cliPath.text.trim(),
      );
      if (mounted)
        setState(() {
          codexConnected = false;
          codexModels = [];
          modelCatalog = [];
          catalogSource = null;
          catalogRequest++;
          checkingCodex = false;
          _phase = null;
        });
    } catch (e) {
      if (mounted) setState(() => error = schemeHint(e));
    } finally {
      if (mounted) setState(() => working = false);
    }
  }

  Map<String, dynamic> body() {
    final chosenModel = model.text.trim();
    final models =
        selectedID != null &&
            chosenModel == originalModel &&
            originalModels.isNotEmpty
        ? originalModels
        : [chosenModel];
    return {
      'id': selectedID ?? 'profile_${DateTime.now().microsecondsSinceEpoch}',
      'name': name.text.trim(),
      'type': type,
      'provider':
          selected != null &&
              selected?['type'] == type &&
              selected?['base_url'] == baseURL.text.trim()
          ? (selected?['provider'] ?? provider)
          : provider,
      'models': models,
      'base_url': isCLI ? '' : baseURL.text.trim(),
      'api_key': apiKey.text.trim(),
      if (provider == 'codex') 'codex_bin': executable,
      if (isCLI && provider != 'codex') 'executable': executable,
      // A limit the backend cannot enforce is never sent (the kernel refuses it).
      'context_window': backend.limits.contextWindow
          ? int.tryParse(contextWindow.text.trim()) ?? 0
          : 0,
      'max_output_tokens': backend.limits.maxOutput
          ? int.tryParse(maxTokens.text.trim()) ?? 0
          : 0,
      'reasoning_effort': reasoning,
      'is_default': isDefault,
      'enabled': creating ? true : (selected?['enabled'] ?? true),
      'skip_model_probe': skipModelProbe,
    };
  }

  String? validate() {
    if (model.text.trim().isEmpty) return l10n.enterModel;
    _fillNameFromModel(); // Testing/saving also commits a manually entered model.
    if (name.text.trim().isEmpty) return l10n.enterProfileName;
    final dup = nameError;
    if (dup != null) return dup;
    if (backend.limits.contextWindow &&
        contextWindow.text.trim().isNotEmpty &&
        (int.tryParse(contextWindow.text.trim()) ?? -1) < 1)
      return l10n.contextPositive;
    if (backend.limits.maxOutput &&
        maxTokens.text.trim().isNotEmpty &&
        (int.tryParse(maxTokens.text.trim()) ?? -1) < 1)
      return l10n.maxOutputPositive;
    if (effortIssue != null) return effortIssue;
    if (!isCLI && baseURL.text.trim().isEmpty) return l10n.enterApiUrl;
    if (backend.needsApiKey && apiKey.text.trim().isEmpty && !hasReusableKey)
      return l10n.enterApiKey;
    return null;
  }

  Future<void> test() async {
    final issue = validate();
    if (issue != null) {
      setState(() => error = issue);
      return;
    }
    setState(() {
      working = true;
      error = null;
      _phase = _TestPhase.testing;
    });
    final sw = Stopwatch()..start();
    final reqID = selectedID;
    final reqCreating = creating;
    try {
      final draft = body();
      final result = await testAdapterAsync(draft);
      if (!mounted || selectedID != reqID) return;
      setState(() {
        editorTest = _record(result, sw);
        if (reqID != null && !reqCreating) {
          lastTests[reqID] = editorTest!;
        }
        _phase = _TestPhase.completed;
      });
    } catch (e) {
      if (mounted && selectedID == reqID)
        setState(() {
          _phase = _TestPhase.failed;
          editorTest = SchemeTest(
            false,
            sw.elapsedMilliseconds,
            DateTime.now(),
            schemeHint(e),
            const [],
          );
        });
    } finally {
      if (mounted && selectedID == reqID) setState(() => working = false);
    }
  }

  Future<void> save() async {
    final issue = validate();
    if (issue != null) {
      setState(() => error = issue);
      return;
    }
    setState(() {
      working = true;
      error = null;
    });
    final draftID = selectedID;
    final wasCreating = creating;
    try {
      final draft = body();
      if (wasCreating) {
        await createAdapterAsync(draft);
        pending.removeWhere((item) => item['id'] == draftID);
      } else {
        await updateAdapterAsync(draft);
      }
      apiKey.clear();
      if (!mounted) return;
      selectedID = draft['id'] as String;
      highlightedID = selectedID;
      dirty = false;
      editorOpen = false;
      await widget.onChanged();
    } catch (e) {
      if (mounted && selectedID == draftID) {
        setState(
          () => error = cleanError(e).contains('scheme name already exists')
              ? l10n.nameTaken
              : l10n.saveFailed(schemeHint(e)),
        );
      }
    } finally {
      if (mounted) setState(() => working = false);
    }
  }

  String _providerLabel(Map<String, dynamic> adapter) =>
      backendForType(adapter['type'] as String?).label;

  AppTokens get t => AppTokens.of(context);

  Widget _schemeRow(Map<String, dynamic> adapter) {
    final active = adapter['id'] == highlightedID;
    final h = schemeHealth(adapter);
    final editingDraft =
        adapter['draft'] == true && editorOpen && selectedID == adapter['id'];
    final name = editingDraft && name_.isNotEmpty
        ? name_
        : '${adapter['name'] ?? adapter['id']}';
    final off = adapter['enabled'] != true;
    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: () => selectScheme(adapter),
      child: Container(
        key: ValueKey('scheme-row-${adapter['id']}'),
        height: AppSize.row,
        decoration: BoxDecoration(
          color: active ? t.brand50 : t.surface,
          border: Border(
            left: BorderSide(color: active ? t.brand : t.transparent, width: 3),
            bottom: BorderSide(color: t.border),
          ),
        ),
        padding: const EdgeInsets.fromLTRB(21, 0, 24, 0),
        child: Opacity(
          opacity: off ? 0.55 : 1,
          child: Row(
            children: [
              Expanded(
                flex: 4,
                child: Row(
                  children: [
                    StatusDot(h.dot),
                    const SizedBox(width: 8),
                    Flexible(
                      child: Text(
                        name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: AppText.sm.copyWith(
                          color: t.fg,
                          fontWeight: AppText.medium,
                        ),
                      ),
                    ),
                    if (adapter['is_default'] == true) ...[
                      const SizedBox(width: 8),
                      StatusBadge(l10n.defaultLabel, tone: Tone.brand),
                    ],
                    if (h.badge != null) ...[
                      const SizedBox(width: 8),
                      StatusBadge(h.badge!, tone: h.badgeTone),
                    ],
                    if (adapter['draft'] == true) ...[
                      const SizedBox(width: 8),
                      StatusBadge(l10n.draft),
                    ],
                  ],
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                flex: 5,
                child: Row(
                  children: [
                    TypeMark(adapter['type'] as String?),
                    const SizedBox(width: 8),
                    Flexible(
                      child: Text(
                        _providerLabel(adapter),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: AppText.sm.copyWith(color: t.fg2),
                      ),
                    ),
                  ],
                ),
              ),
              Builder(
                builder: (anchor) => AppIconButton(
                  key: ValueKey('scheme-menu-${adapter['id']}'),
                  icon: LucideIcons.ellipsisVertical,
                  tooltip: l10n.moreActions,
                  onPressed: () => options(adapter, anchor),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  String get name_ => name.text.trim();

  Widget _statusBar() {
    final ds = DesktopStatus.parse(widget.status);
    final paired = ds.paired;
    final bar = barStatus(ds);
    final tone = toneOf(bar.level);
    final c = ToneColors.of(context, tone);
    final device =
        '${widget.status?['device_name'] ?? widget.status?['device_id'] ?? l10n.thisDevice}';
    final runningCount = ds.stale
        ? 0
        : ((widget.status?['running_tasks'] as num?)?.toInt() ?? 0);
    final count = ds.stale ? '—' : '$runningCount';
    final pillFg = tone == Tone.neutral ? t.neutral : c.fg;
    return Container(
      key: const ValueKey('status-bar'),
      height: AppSize.statusBar,
      padding: const EdgeInsets.symmetric(horizontal: AppSpace.page),
      decoration: BoxDecoration(
        color: t.surface,
        border: Border(top: BorderSide(color: t.border)),
      ),
      child: Row(
        children: [
          Expanded(
            child: Row(
              children: [
                MouseRegion(
                  cursor: SystemMouseCursors.click,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: widget.onConnectionTap,
                    child: Container(
                      key: ValueKey('status-pill-${bar.level.name}'),
                      height: 32,
                      padding: const EdgeInsets.symmetric(horizontal: 12),
                      decoration: BoxDecoration(
                        color: c.bg,
                        border: Border.all(color: c.border),
                        borderRadius: BorderRadius.circular(AppRadius.control),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          if (bar.level == StatusLevel.warn ||
                              bar.level == StatusLevel.error)
                            Icon(
                              LucideIcons.triangleAlert,
                              size: 16,
                              color: pillFg,
                            )
                          else
                            StatusDot(tone),
                          const SizedBox(width: 8),
                          Text(
                            bar.label,
                            style: AppText.sm.copyWith(
                              color: pillFg,
                              fontWeight: AppText.semibold,
                            ),
                          ),
                          const SizedBox(width: 8),
                          Container(
                            width: 1,
                            height: 16,
                            color: pillFg.withValues(alpha: 0.25),
                          ),
                          const SizedBox(width: 8),
                          Text(
                            paired ? l10n.connectionDetails : l10n.connectNow,
                            style: AppText.sm.copyWith(
                              color: pillFg,
                              fontWeight: AppText.medium,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
                const SizedBox(width: 16),
                const Hairline(vertical: true, length: 20),
                const SizedBox(width: 16),
                Icon(LucideIcons.monitor, size: 16, color: t.fg2),
                const SizedBox(width: 6),
                Flexible(
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 200),
                    child: Text(
                      device,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: AppText.sm.copyWith(color: t.fg2),
                    ),
                  ),
                ),
                const SizedBox(width: 16),
                const Hairline(vertical: true, length: 20),
                const SizedBox(width: 16),
                if (runningCount > 0 && widget.onTasksTap != null)
                  Tooltip(
                    tooltip: (_) =>
                        TooltipContainer(child: Text(l10n.showLiveOutput)),
                    child: MouseRegion(
                      cursor: SystemMouseCursors.click,
                      child: GestureDetector(
                        key: const ValueKey('running-tasks-button'),
                        behavior: HitTestBehavior.opaque,
                        onTap: widget.onTasksTap,
                        child: Container(
                          height: 28,
                          padding: const EdgeInsets.symmetric(horizontal: 10),
                          decoration: BoxDecoration(
                            color: t.brand50,
                            border: Border.all(color: t.brand100),
                            borderRadius: BorderRadius.circular(
                              AppRadius.control,
                            ),
                          ),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(
                                LucideIcons.activity,
                                size: 14,
                                color: t.brand,
                              ),
                              const SizedBox(width: 6),
                              Text(
                                l10n.taskCount(count),
                                style: AppText.sm.copyWith(
                                  color: t.brand,
                                  fontWeight: AppText.semibold,
                                ),
                              ),
                              const SizedBox(width: 2),
                              Icon(
                                LucideIcons.chevronRight,
                                size: 14,
                                color: t.brand,
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  )
                else ...[
                  Icon(LucideIcons.list, size: 16, color: t.fg2),
                  const SizedBox(width: 6),
                  Text(
                    l10n.taskCount(count),
                    style: AppText.sm.copyWith(color: t.fg2),
                  ),
                ],
              ],
            ),
          ),
          const SizedBox(width: 12),
          AppButton(
            label: l10n.usage,
            icon: LucideIcons.chartColumn,
            variant: ButtonVariant.ghost,
            onPressed: widget.onUsageTap,
          ),
          const SizedBox(width: 12),
          const Hairline(vertical: true, length: 18),
          const SizedBox(width: 12),
          MouseRegion(
            cursor: SystemMouseCursors.click,
            child: GestureDetector(
              onTap: widget.onUpdateTap,
              child: Semantics(
                button: true,
                label: l10n.updateCheck,
                child: Container(
                  key: const ValueKey('app-version'),
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 3,
                  ),
                  decoration: BoxDecoration(
                    color: t.subtle,
                    borderRadius: BorderRadius.circular(AppRadius.badge),
                    border: Border.all(color: t.border),
                  ),
                  child: Text(
                    widget.hasUpdate ? '$appVersionLabel •' : appVersionLabel,
                    style: AppText.xs.copyWith(
                      color: widget.hasUpdate ? t.brand : t.fg3,
                    ),
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _paneHeader({
    required Widget title,
    List<Widget> actions = const [],
  }) => Container(
    height: AppSize.header,
    padding: const EdgeInsets.symmetric(horizontal: AppSpace.page),
    decoration: BoxDecoration(
      border: Border(bottom: BorderSide(color: t.border)),
    ),
    child: Row(
      children: [
        Expanded(child: title),
        for (final a in actions) ...[const SizedBox(width: 12), a],
      ],
    ),
  );

  Widget _title(String s) => Text(s, style: AppText.lg.copyWith(color: t.fg));

  Widget _leftPane() => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      _paneHeader(
        title: Row(
          children: [
            ClipRRect(
              borderRadius: BorderRadius.circular(AppRadius.control),
              child: Image.asset(
                'assets/brand/avora_mark.png',
                width: 28,
                height: 28,
              ),
            ),
            const SizedBox(width: 12),
            Flexible(child: _title(l10n.profiles)),
          ],
        ),
        actions: [
          AppButton(
            label: l10n.addProfile,
            icon: LucideIcons.plus,
            variant: ButtonVariant.primary,
            onPressed: addScheme,
          ),
        ],
      ),
      if (schemes.isEmpty)
        Expanded(
          child: EmptyState(
            icon: LucideIcons.layers,
            title: l10n.firstProfile,
            message: l10n.profilesIntro,
            action: AppButton(
              key: const ValueKey('empty-add-scheme'),
              label: l10n.addProfile,
              icon: LucideIcons.plus,
              variant: ButtonVariant.primary,
              onPressed: addScheme,
            ),
          ),
        )
      else ...[
        Container(
          height: AppSize.tableHeader,
          padding: const EdgeInsets.fromLTRB(24, 0, 24, 0),
          decoration: BoxDecoration(
            color: t.subtle,
            border: Border(bottom: BorderSide(color: t.border)),
          ),
          child: Row(
            children: [
              Expanded(flex: 4, child: _th(l10n.profileName)),
              const SizedBox(width: 12),
              Expanded(flex: 5, child: _th(l10n.provider)),
              const SizedBox(width: AppSize.button),
            ],
          ),
        ),
        Expanded(
          child: ListView.builder(
            itemCount: schemes.length,
            itemBuilder: (_, index) => _schemeRow(schemes[index]),
          ),
        ),
      ],
    ],
  );

  Widget _th(String s) => Text(
    s,
    style: AppText.xs.copyWith(color: t.fg2, fontWeight: AppText.medium),
  );

  Widget _field(
    String label,
    Widget child, {
    String? hint,
    String? error,
    double bottom = 14,
  }) => Padding(
    padding: EdgeInsets.only(bottom: bottom),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (label.isNotEmpty) ...[
          Text(
            label,
            style: AppText.xs.copyWith(
              color: t.fg2,
              fontWeight: AppText.medium,
            ),
          ),
          const SizedBox(height: 6),
        ],
        child,
        if (error != null) ...[
          const SizedBox(height: 4),
          Text(error, style: AppText.xs.copyWith(color: t.danger)),
        ] else if (hint != null) ...[
          const SizedBox(height: 6),
          Text(hint, style: AppText.xs.copyWith(color: t.fg3)),
        ],
      ],
    ),
  );

  Widget _sectionCard({
    required IconData icon,
    required String title,
    Widget? trailing,
    required Widget child,
    EdgeInsetsGeometry padding = const EdgeInsets.all(16),
  }) => Container(
    margin: const EdgeInsets.only(bottom: 14),
    decoration: BoxDecoration(
      color: t.surface,
      borderRadius: BorderRadius.circular(AppRadius.card),
      border: Border.all(color: t.border),
    ),
    clipBehavior: Clip.antiAlias,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          height: 38,
          padding: const EdgeInsets.symmetric(horizontal: 16),
          decoration: BoxDecoration(
            color: t.subtle,
            border: Border(bottom: BorderSide(color: t.border)),
          ),
          child: Row(
            children: [
              Icon(icon, size: 14, color: t.fg3),
              const SizedBox(width: 8),
              Text(
                title,
                style: AppText.xs.copyWith(
                  color: t.fg2,
                  fontWeight: AppText.semibold,
                  letterSpacing: 0.2,
                ),
              ),
              if (trailing != null) ...[const Spacer(), trailing],
            ],
          ),
        ),
        Padding(padding: padding, child: child),
      ],
    ),
  );

  Widget _providerSelect() => _fieldSelect(
    Select<String>(
      expandIcon: Icon(
        LucideIcons.chevronDown,
        size: 16,
        color: AppTokens.of(context).fg2,
      ),
      value: provider,
      constraints: const BoxConstraints(minHeight: AppSize.input),
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
      borderRadius: BorderRadius.circular(AppRadius.control),
      popoverAlignment: Alignment.topLeft,
      popoverAnchorAlignment: Alignment.bottomLeft,
      popupWidthConstraint: PopoverConstraint.anchorFixedSize,
      popupConstraints: const BoxConstraints(maxHeight: 320),
      itemBuilder: (context, value) => Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          TypeMark(backendForProvider(value).type),
          const SizedBox(width: 8),
          Flexible(
            child: Text(
              backendForProvider(value).label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: AppText.md.copyWith(color: t.fg),
            ),
          ),
        ],
      ),
      onChanged: changeProvider,
      popup: SelectPopup(
        surfaceOpacity: 1.0,
        items: SelectItemList(
          children: [
            for (final item in backendProfiles)
              SelectItemButton(
                value: item.provider,
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    TypeMark(item.type),
                    const SizedBox(width: 8),
                    Flexible(
                      child: Text(
                        item.label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: AppText.sm.copyWith(color: t.fg),
                      ),
                    ),
                  ],
                ),
              ),
          ],
        ),
      ),
    ),
  );

  static const _customItem = '__custom_model__';

  List<String> get modelChoices => isCLI && catalogSource != discoverySource
      ? []
      : provider == 'codex'
      ? codexModels
      : <String>{...providerModels, ...?editorTest?.models}.toList();

  /// Selects drawn like the text fields: white surface, hairline border
  /// (the default outline style tints the background grey).
  Widget _fieldSelect(Widget select) {
    final theme = Theme.of(context);
    final t = AppTokens.of(context);
    return Theme(
      data: theme.copyWith(
        colorScheme: () => theme.colorScheme.copyWith(
          input: () => t.surface,
          border: () => t.checkboxBorder,
        ),
      ),
      child: select,
    );
  }

  Widget _modelSelect() {
    final choices = <String>{
      if (model.text.isNotEmpty) model.text,
      ...modelChoices,
    }.toList();
    if (modelChoices.isEmpty) {
      return Focus(
        onFocusChange: (focused) {
          if (!focused && mounted) _fillNameFromModel();
        },
        child: appTextField(
          context,
          controller: model,
          onSubmitted: (_) => _fillNameFromModel(),
          placeholder: switch (provider) {
            'codex' => l10n.enterModelId,
            'ollama' => l10n.localModelExample,
            _ => l10n.providerModelId,
          },
        ),
      );
    }
    return _fieldSelect(
      Select<String>(
        expandIcon: Icon(
          LucideIcons.chevronDown,
          size: 16,
          color: AppTokens.of(context).fg2,
        ),
        value: model.text.isEmpty ? null : model.text,
        placeholder: Text(l10n.selectModel),
        constraints: const BoxConstraints(minHeight: AppSize.input),
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
        borderRadius: BorderRadius.circular(AppRadius.control),
        popoverAlignment: Alignment.topLeft,
        popoverAnchorAlignment: Alignment.bottomLeft,
        popupWidthConstraint: PopoverConstraint.anchorFixedSize,
        popupConstraints: const BoxConstraints(maxHeight: 280),
        itemBuilder: (context, value) => Text(
          value == _customItem ? l10n.addCustomModel : value,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: AppText.md.copyWith(color: t.fg),
        ),
        onChanged: (value) {
          if (value == null || value == model.text) return;
          if (value == _customItem) {
            _customModel();
            return;
          }
          _selectModel(value);
        },
        popup: SelectPopup.noVirtualization(
          surfaceOpacity: 1.0,
          items: SelectItemList(
            children: [
              for (final choice in choices)
                SelectItemButton(
                  value: choice,
                  child: Text(
                    choice,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: AppText.sm.copyWith(color: t.fg),
                  ),
                ),
              SelectItemButton(
                value: _customItem,
                child: Text(
                  l10n.addCustomModel,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: AppText.sm.copyWith(
                    color: t.brand,
                    fontWeight: AppText.medium,
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _customModel() async {
    final input = TextEditingController(text: model.text);
    final result = await showOverlay<bool>(
      context,
      DialogConfiguration<bool>(
        builder: (ctx) => AppDialog(
          title: Text(l10n.customModel),
          content: SizedBox(
            width: 380,
            child: appTextField(
              ctx,
              controller: input,
              placeholder: l10n.providerModelId,
            ),
          ),
          actions: [
            AppButton(
              label: l10n.cancel,
              onPressed: () => Navigator.of(ctx).pop(false),
            ),
            AppButton(
              label: l10n.ok,
              variant: ButtonVariant.primary,
              onPressed: () => Navigator.of(ctx).pop(true),
            ),
          ],
        ),
      ),
    ).future;
    if (result == true && mounted) _selectModel(input.text.trim());
    input.dispose();
  }

  Widget _reasoningSelect() {
    final opts = effortOptions;
    final single = opts.length <= 2;
    final bar = Container(
      height: 34,
      padding: const EdgeInsets.all(3),
      decoration: BoxDecoration(
        color: t.subtle,
        border: Border.all(color: t.border),
        borderRadius: BorderRadius.circular(AppRadius.control),
      ),
      child: Row(
        mainAxisSize: single ? MainAxisSize.min : MainAxisSize.max,
        children: [
          for (final option in opts)
            single
                ? _effortPill(option, minWidth: 72)
                : Expanded(child: _effortPill(option)),
        ],
      ),
    );
    return single ? Align(alignment: Alignment.centerLeft, child: bar) : bar;
  }

  Widget _effortPill(EffortOption option, {double minWidth = 0}) {
    final active = reasoning == option.value;
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      child: GestureDetector(
        key: ValueKey(
          'effort-${option.value.isEmpty ? 'default' : option.value}',
        ),
        behavior: HitTestBehavior.opaque,
        onTap: () => selectEffort(option.value),
        child: Container(
          constraints: BoxConstraints(minWidth: minWidth),
          padding: const EdgeInsets.symmetric(horizontal: 10),
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: active ? t.brand : null,
            borderRadius: BorderRadius.circular(AppRadius.badge),
          ),
          child: Text(
            reasoningLabel(option.value),
            style: AppText.xs.copyWith(
              color: active ? t.brandFg : t.fg2,
              fontWeight: active ? AppText.semibold : AppText.medium,
            ),
          ),
        ),
      ),
    );
  }

  /// Context window / max output: only the limits this backend enforces
  /// are editable; the rest is stated as unsupported instead of offered.
  Widget _limitFields() {
    final l = backend.limits;
    final detected = editorTest?.limits['context_window'];
    String? cwHint;
    if (l.contextWindow) {
      cwHint = detected is Map && detected['state'] == 'detected'
          ? l10n.modelDetected(
              limitStateLabel(detected.cast<String, dynamic>()),
            )
          : l10n.precheckHelp;
    }
    final missing = [
      if (!l.contextWindow) l10n.contextWindow,
      if (!l.maxOutput) l10n.maxOutputTokens,
    ];
    return Column(
      key: const Key('limitFields'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (l.any)
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (l.contextWindow)
                Expanded(
                  child: _field(
                    l10n.contextWindow,
                    appTextField(
                      context,
                      controller: contextWindow,
                      placeholder: l.contextPlaceholder,
                    ),
                    hint: cwHint,
                  ),
                ),
              if (l.contextWindow && l.maxOutput) const SizedBox(width: 16),
              if (l.maxOutput)
                Expanded(
                  child: _field(
                    l10n.maxOutputTokens,
                    appTextField(
                      context,
                      controller: maxTokens,
                      placeholder: l.maxOutputPlaceholder,
                    ),
                    hint: l.maxOutputVia.isEmpty
                        ? null
                        : l10n.sentVia(l.maxOutputVia),
                  ),
                ),
            ],
          ),
        if (missing.isNotEmpty)
          Container(
            margin: const EdgeInsets.only(bottom: 14),
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            decoration: BoxDecoration(
              color: t.subtle,
              borderRadius: BorderRadius.circular(AppRadius.control),
              border: Border.all(color: t.border),
            ),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Padding(
                  padding: const EdgeInsets.only(top: 1),
                  child: Icon(LucideIcons.info, size: 13, color: t.fg3),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    l10n.missingLimits(
                      backend.short,
                      missing.join(l10n.listAnd),
                    ),
                    key: const Key('limitsUnsupported'),
                    style: AppText.xs.copyWith(color: t.fg3),
                  ),
                ),
              ],
            ),
          ),
      ],
    );
  }

  String get _advancedSummary {
    final l = backend.limits;
    String v(TextEditingController c, String empty) =>
        c.text.trim().isEmpty ? empty : c.text.trim();
    final parts = [
      if (l.contextWindow)
        l10n.contextSummary(
          v(
            contextWindow,
            l.contextDetect.isNotEmpty ? l10n.autoDetect : l10n.unknown,
          ),
        ),
      if (l.maxOutput) l10n.outputSummary(v(maxTokens, l.maxOutputPlaceholder)),
    ];
    if (provider != 'anthropic' && provider != 'ollama') {
      parts.add(l10n.effortSummary(_reasoningLabel(reasoning)));
    }
    return parts.join(' · ');
  }

  static String _reasoningLabel(String? r) => reasoningLabel(r);

  Widget _testAlert() {
    final r = editorTest;
    if (r == null) return const SizedBox.shrink();
    final failedCall = !r.ok && r.models.isEmpty && _phase == _TestPhase.failed;
    return Padding(
      padding: const EdgeInsets.only(bottom: 16),
      child: AppAlert(
        key: const ValueKey('test-result'),
        tone: r.ok ? Tone.success : Tone.danger,
        inline: true,
        title: r.ok
            ? l10n.testPassed
            : (failedCall
                  ? l10n.connectionTestFailed
                  : l10n.connectionUnavailable),
        message: '${r.ms} ms · ${r.message}',
      ),
    );
  }

  Widget _editorFields() {
    final codex = provider == 'codex';
    final codexTone = ToneColors.of(
      context,
      codexConnected ? Tone.success : Tone.neutral,
    );
    return ColoredBox(
      color: t.subtle,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(24, 18, 24, 18),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _testAlert(),
                  if (error != null)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 14),
                      child: AppAlert(
                        key: const ValueKey('editor-error'),
                        tone: Tone.danger,
                        message: error,
                      ),
                    ),
                  _sectionCard(
                    icon: LucideIcons.slidersHorizontal,
                    title: l10n.basicInfo,
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Expanded(
                          child: _field(
                            l10n.profileName,
                            appTextField(
                              context,
                              controller: name,
                              placeholder: l10n.nameOrModel,
                              onChanged: (value) {
                                if (value.trim().isNotEmpty) {
                                  nameAssigned = true;
                                }
                              },
                            ),
                            error: nameError,
                            bottom: 0,
                          ),
                        ),
                        const SizedBox(width: 14),
                        Expanded(
                          child: _field(
                            l10n.provider,
                            _providerSelect(),
                            bottom: 0,
                          ),
                        ),
                      ],
                    ),
                  ),
                  _sectionCard(
                    icon: isCLI ? LucideIcons.terminal : LucideIcons.globe,
                    title: l10n.connect,
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        if (codex) ...[
                          Container(
                            margin: const EdgeInsets.only(bottom: 14),
                            padding: const EdgeInsets.symmetric(
                              horizontal: 12,
                              vertical: 10,
                            ),
                            decoration: BoxDecoration(
                              color: codexTone.bg,
                              borderRadius: BorderRadius.circular(
                                AppRadius.control,
                              ),
                              border: Border.all(color: codexTone.border),
                            ),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                Row(
                                  children: [
                                    StatusDot(
                                      codexConnected
                                          ? Tone.success
                                          : Tone.neutral,
                                    ),
                                    const SizedBox(width: 8),
                                    Expanded(
                                      child: Text(
                                        codexConnected
                                            ? l10n.providerConnected(
                                                backend.label,
                                              )
                                            : checkingCodex
                                            ? l10n.checkingLogin(backend.label)
                                            : l10n.providerDisconnected(
                                                backend.label,
                                              ),
                                        style: AppText.sm.copyWith(
                                          color: codexConnected
                                              ? t.successFg
                                              : t.fg2,
                                          fontWeight: AppText.medium,
                                        ),
                                      ),
                                    ),
                                    AppButton(
                                      label: codexConnected
                                          ? l10n.disconnectAction
                                          : l10n.connectSubscription,
                                      variant: codexConnected
                                          ? ButtonVariant.ghost
                                          : ButtonVariant.outline,
                                      small: true,
                                      onPressed: working
                                          ? null
                                          : (codexConnected
                                                ? logoutCodex
                                                : connectCodex),
                                    ),
                                  ],
                                ),
                                if (loginPending) ...[
                                  const SizedBox(height: 10),
                                  const Hairline(),
                                  const SizedBox(height: 10),
                                  Text(
                                    l10n.browserLogin,
                                    style: AppText.xs.copyWith(color: t.fg2),
                                  ),
                                  if (loginURL != null) ...[
                                    const SizedBox(height: 4),
                                    SelectableText(
                                      loginURL!,
                                      style: AppText.xs.copyWith(
                                        color: t.brand,
                                      ),
                                    ),
                                  ],
                                  const SizedBox(height: 10),
                                  Row(
                                    children: [
                                      AppButton(
                                        label: l10n.checkLogin,
                                        small: true,
                                        onPressed: checkLogin,
                                      ),
                                      const SizedBox(width: 8),
                                      AppButton(
                                        label: l10n.cancel,
                                        variant: ButtonVariant.ghost,
                                        small: true,
                                        onPressed: cancelLogin,
                                      ),
                                    ],
                                  ),
                                ],
                              ],
                            ),
                          ),
                          _field(
                            l10n.codexPath,
                            appTextField(
                              context,
                              controller: cliPath,
                              placeholder: 'codex',
                            ),
                            bottom: 0,
                          ),
                        ] else if (isCLI) ...[
                          _field(
                            l10n.cliPath(backend.short),
                            appTextField(
                              context,
                              controller: cliPath,
                              placeholder: backend.executable,
                            ),
                            hint: l10n.cliLoginHelp('${backend.loginCommand}'),
                            bottom: 0,
                          ),
                        ] else ...[
                          _field(
                            l10n.apiUrl,
                            appTextField(
                              context,
                              controller: baseURL,
                              placeholder: provider == 'ollama'
                                  ? 'http://127.0.0.1:11434'
                                  : 'https://example.com/v1',
                            ),
                            hint: provider == 'ollama' ? l10n.ollamaHelp : null,
                            bottom: provider == 'ollama' ? 0 : 14,
                          ),
                          if (provider != 'ollama')
                            _field(
                              l10n.apiKey,
                              appTextField(
                                context,
                                controller: apiKey,
                                placeholder: hasReusableKey
                                    ? l10n.savedKeyHint
                                    : l10n.apiKeyHint,
                                password: true,
                              ),
                              bottom: 0,
                            ),
                        ],
                      ],
                    ),
                  ),
                  _sectionCard(
                    icon: LucideIcons.cpu,
                    title: l10n.model,
                    child: Row(
                      children: [
                        Expanded(child: _modelSelect()),
                        const SizedBox(width: 8),
                        AppButton(
                          label: fetchingModels || checkingCodex
                              ? l10n.fetching
                              : l10n.fetchModels,
                          icon: LucideIcons.refreshCw,
                          onPressed: working || fetchingModels || checkingCodex
                              ? null
                              : fetchModels,
                        ),
                        const SizedBox(width: 6),
                        AppButton(
                          label: l10n.customModel,
                          icon: LucideIcons.pencil,
                          variant: ButtonVariant.ghost,
                          onPressed: working ? null : _customModel,
                        ),
                      ],
                    ),
                  ),
                  Container(
                    decoration: BoxDecoration(
                      color: t.surface,
                      borderRadius: BorderRadius.circular(AppRadius.card),
                      border: Border.all(color: t.border),
                    ),
                    clipBehavior: Clip.antiAlias,
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        MouseRegion(
                          cursor: SystemMouseCursors.click,
                          child: GestureDetector(
                            key: const ValueKey('advanced-toggle'),
                            behavior: HitTestBehavior.opaque,
                            onTap: () =>
                                setState(() => advancedOpen = !advancedOpen),
                            child: Container(
                              height: 40,
                              padding: const EdgeInsets.symmetric(
                                horizontal: 16,
                              ),
                              decoration: advancedOpen
                                  ? BoxDecoration(
                                      color: t.subtle,
                                      border: Border(
                                        bottom: BorderSide(color: t.border),
                                      ),
                                    )
                                  : null,
                              child: Row(
                                children: [
                                  Icon(
                                    advancedOpen
                                        ? LucideIcons.chevronDown
                                        : LucideIcons.chevronRight,
                                    size: 15,
                                    color: t.fg2,
                                  ),
                                  const SizedBox(width: 8),
                                  Text(
                                    l10n.advanced,
                                    style: AppText.xs.copyWith(
                                      color: t.fg,
                                      fontWeight: AppText.semibold,
                                    ),
                                  ),
                                  const SizedBox(width: 8),
                                  Expanded(
                                    child: Text(
                                      _advancedSummary,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      textAlign: TextAlign.right,
                                      style: AppText.xs.copyWith(color: t.fg3),
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                        if (advancedOpen)
                          Padding(
                            padding: const EdgeInsets.all(16),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                _limitFields(),
                                if (isCLI || backend.efforts.isNotEmpty)
                                  _field(
                                    l10n.reasoningEffort,
                                    _reasoningSelect(),
                                    bottom: backend.needsApiKey ? 14 : 0,
                                  ),
                                if (backend.needsApiKey)
                                  Container(
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 12,
                                      vertical: 10,
                                    ),
                                    decoration: BoxDecoration(
                                      color: t.subtle,
                                      borderRadius: BorderRadius.circular(
                                        AppRadius.control,
                                      ),
                                      border: Border.all(color: t.border),
                                    ),
                                    child: Row(
                                      children: [
                                        AppCheckbox(
                                          key: const ValueKey(
                                            'skip-model-probe',
                                          ),
                                          checked: skipModelProbe,
                                          onChanged: (v) => setState(() {
                                            skipModelProbe = v;
                                            dirty = true;
                                          }),
                                        ),
                                        const SizedBox(width: 10),
                                        Expanded(
                                          child: Text(
                                            l10n.skipModelProbe,
                                            style: AppText.sm.copyWith(
                                              color: t.fg,
                                              fontWeight: AppText.medium,
                                            ),
                                          ),
                                        ),
                                      ],
                                    ),
                                  ),
                              ],
                            ),
                          ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
          _actionBar(),
        ],
      ),
    );
  }

  Widget _actionBar() {
    final r = editorTest;
    final testing = working && _phase == _TestPhase.testing;
    final (String label, Tone tone) = testing
        ? (l10n.testing, Tone.neutral)
        : r == null
        ? (l10n.notTested, Tone.neutral)
        : r.ok
        ? (l10n.passed, Tone.success)
        : (l10n.failed, Tone.danger);
    return Container(
      key: const ValueKey('editor-action-bar'),
      height: AppSize.actionBar,
      padding: const EdgeInsets.symmetric(horizontal: AppSpace.page),
      decoration: BoxDecoration(
        color: t.surface,
        border: Border(top: BorderSide(color: t.border)),
      ),
      child: Row(
        children: [
          AppButton(
            label: l10n.testConnection,
            icon: LucideIcons.play,
            onPressed: working ? null : test,
          ),
          const SizedBox(width: 10),
          StatusBadge(label, tone: tone, height: 22),
          const Spacer(),
          AppButton(
            label: l10n.cancel,
            onPressed: working ? null : closeEditor,
          ),
          const SizedBox(width: 8),
          AppButton(
            label: working && !testing ? l10n.processing : l10n.save,
            variant: ButtonVariant.primary,
            onPressed: working ? null : save,
          ),
        ],
      ),
    );
  }

  Widget _detailRow(String label, Widget value, {bool divider = true}) =>
      Container(
        constraints: const BoxConstraints(minHeight: 40),
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
        decoration: divider
            ? BoxDecoration(
                border: Border(bottom: BorderSide(color: t.border)),
              )
            : null,
        child: Row(
          children: [
            SizedBox(
              width: 148,
              child: Padding(
                padding: const EdgeInsets.only(right: 12),
                child: Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: AppText.xs.copyWith(color: t.fg3),
                ),
              ),
            ),
            Expanded(
              child: DefaultTextStyle.merge(
                style: AppText.sm.copyWith(color: t.fg),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                child: Align(alignment: Alignment.centerLeft, child: value),
              ),
            ),
          ],
        ),
      );

  Widget _detailMetricCard({
    required IconData icon,
    required String label,
    required Widget value,
    Tone? tone,
  }) {
    final tc = tone == null ? null : ToneColors.of(context, tone);
    return Expanded(
      child: Container(
        padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
        decoration: BoxDecoration(
          color: tc?.bg ?? t.surface,
          borderRadius: BorderRadius.circular(AppRadius.card),
          border: Border.all(color: tc?.border ?? t.border),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(icon, size: 13, color: tc?.fg ?? t.fg3),
                const SizedBox(width: 6),
                Text(label, style: AppText.xs.copyWith(color: t.fg2)),
              ],
            ),
            const SizedBox(height: 6),
            DefaultTextStyle.merge(
              style: AppText.sm.copyWith(
                color: t.fg,
                fontWeight: AppText.semibold,
                fontFeatures: const [FontFeature.tabularFigures()],
              ),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              child: value,
            ),
          ],
        ),
      ),
    );
  }

  Widget _detailView(Map<String, dynamic> scheme) {
    final models = (scheme['models'] as List?)?.cast<String>() ?? [];
    Widget auto(String v) => Text(v, style: AppText.sm.copyWith(color: t.fg3));
    Widget val(String v) => Text(v.isEmpty ? '—' : v);
    final limits = (scheme['limits'] as Map?)?.cast<String, dynamic>() ?? {};
    Widget limitCell(String key) {
      final s = (limits[key] as Map?)?.cast<String, dynamic>();
      final text = limitStateLabel(s);
      return s?['state'] == 'user' ? val(text) : auto(text);
    }

    final profile = backendForType(scheme['type'] as String?);
    final cli = profile.isCLI;
    final h = schemeHealth(scheme);
    final usage = widget.usage['${scheme['id']}'];
    final last = lastTests['${scheme['id']}'];
    final schemeName = '${scheme['name'] ?? scheme['id']}';
    final hasHealthError =
        scheme['health'] == 'unavailable' &&
        (scheme['health_error'] as String?)?.isNotEmpty == true;
    String hm(DateTime d) =>
        '${d.hour.toString().padLeft(2, '0')}:${d.minute.toString().padLeft(2, '0')}';

    final basicRows = <(String, Widget)>[
      (l10n.profileName, val(schemeName)),
      (
        l10n.provider,
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            TypeMark(scheme['type'] as String?),
            const SizedBox(width: 8),
            Flexible(
              child: Text(
                _providerLabel(scheme),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ],
        ),
      ),
      (l10n.status, StatusBadge(h.detail, tone: h.dot, dot: true)),
      if (cli)
        (
          l10n.cliPath(profile.short),
          Text(
            '${scheme['type'] == 'codex_app_server' ? (scheme['codex_bin'] ?? 'codex') : (scheme['executable'] ?? profile.executable)}',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: monoStyle(AppText.sm.copyWith(color: t.fg)),
          ),
        )
      else ...[
        (
          l10n.apiUrl,
          Text(
            '${scheme['base_url'] ?? ''}',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: monoStyle(AppText.sm.copyWith(color: t.fg)),
          ),
        ),
        if (profile.needsApiKey)
          (
            l10n.apiKey,
            scheme['has_api_key'] == true
                ? StatusBadge(
                    l10n.saved,
                    tone: Tone.success,
                    icon: LucideIcons.keyRound,
                  )
                : auto(l10n.notSet),
          ),
      ],
      (
        l10n.model,
        models.isEmpty
            ? auto(l10n.notSet)
            : Text(
                models.join(l10n.listSeparator),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: monoStyle(AppText.sm.copyWith(color: t.fg)),
              ),
      ),
      if (cli || profile.efforts.isNotEmpty)
        (
          l10n.reasoningEffort,
          val(
            _reasoningLabel(
              normalizeEffort(scheme['reasoning_effort'] as String?),
            ),
          ),
        ),
    ];

    return ColoredBox(
      color: t.subtle,
      child: SingleChildScrollView(
        padding: const EdgeInsets.fromLTRB(24, 18, 24, 24),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Container(
              padding: const EdgeInsets.all(16),
              decoration: BoxDecoration(
                color: t.surface,
                borderRadius: BorderRadius.circular(AppRadius.card),
                border: Border.all(color: t.border),
              ),
              child: Row(
                children: [
                  Transform.scale(
                    scale: 1.5,
                    child: Padding(
                      padding: const EdgeInsets.all(6),
                      child: TypeMark(scheme['type'] as String?),
                    ),
                  ),
                  const SizedBox(width: 14),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            Flexible(
                              child: Text(
                                schemeName,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: AppText.lg.copyWith(color: t.fg),
                              ),
                            ),
                            if (scheme['is_default'] == true) ...[
                              const SizedBox(width: 8),
                              StatusBadge(
                                l10n.defaultProfile,
                                tone: Tone.brand,
                              ),
                            ],
                            if (scheme['draft'] == true) ...[
                              const SizedBox(width: 8),
                              StatusBadge(l10n.draft),
                            ],
                          ],
                        ),
                        const SizedBox(height: 4),
                        Row(
                          children: [
                            Flexible(
                              child: Text(
                                _providerLabel(scheme),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: AppText.xs.copyWith(color: t.fg2),
                              ),
                            ),
                            if (models.isNotEmpty) ...[
                              Padding(
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 6,
                                ),
                                child: Text(
                                  '·',
                                  style: AppText.xs.copyWith(color: t.fg3),
                                ),
                              ),
                              Flexible(
                                child: Text(
                                  models.first,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: monoStyle(
                                    AppText.xs.copyWith(color: t.fg2),
                                  ),
                                ),
                              ),
                            ],
                          ],
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  StatusBadge(h.detail, tone: h.dot, dot: true, height: 24),
                ],
              ),
            ),
            if (hasHealthError) ...[
              const SizedBox(height: 12),
              AppAlert(
                tone: Tone.danger,
                title: l10n.unavailableReason,
                message: schemeHint(scheme['health_error'] as String),
              ),
            ],
            const SizedBox(height: 14),
            Row(
              children: [
                _detailMetricCard(
                  icon: LucideIcons.chartColumn,
                  label: l10n.weeklyUsage,
                  value: widget.usageError
                      ? Text(l10n.queryFailed)
                      : usage == null || usage == 0
                      ? Text(
                          l10n.noRecords,
                          style: AppText.sm.copyWith(
                            color: t.fg3,
                            fontWeight: AppText.regular,
                          ),
                        )
                      : Text('${fmtTokens(usage)} tokens'),
                ),
                const SizedBox(width: 12),
                _detailMetricCard(
                  icon: LucideIcons.activity,
                  label: l10n.lastTest,
                  tone: last == null
                      ? null
                      : (last.ok ? Tone.success : Tone.danger),
                  value: last == null
                      ? Text(
                          l10n.noTestYet,
                          style: AppText.sm.copyWith(
                            color: t.fg3,
                            fontWeight: AppText.regular,
                          ),
                        )
                      : Text(
                          last.ok
                              ? l10n.lastTestPassed(last.ms, hm(last.at))
                              : l10n.lastTestFailed(last.message, hm(last.at)),
                          style: AppText.sm.copyWith(
                            color: last.ok ? t.successFg : t.dangerFg,
                            fontWeight: AppText.medium,
                          ),
                        ),
                ),
              ],
            ),
            const SizedBox(height: 14),
            _sectionCard(
              icon: LucideIcons.slidersHorizontal,
              title: l10n.basicInfo,
              padding: EdgeInsets.zero,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (var i = 0; i < basicRows.length; i++)
                    _detailRow(
                      basicRows[i].$1,
                      basicRows[i].$2,
                      divider: i < basicRows.length - 1,
                    ),
                ],
              ),
            ),
            _sectionCard(
              icon: LucideIcons.gauge,
              title: l10n.advanced,
              padding: EdgeInsets.zero,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _detailRow(l10n.contextWindow, limitCell('context_window')),
                  _detailRow(
                    l10n.maxOutputTokens,
                    limitCell('max_output_tokens'),
                    divider: false,
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _rightPane() => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      _paneHeader(
        title: Row(
          children: [
            _title(editorOpen ? l10n.editProfile : l10n.profileDetails),
          ],
        ),
        actions: [
          // right-aligned, as in the design
          if (editorOpen && (dirty || creating))
            StatusBadge(
              l10n.unsaved,
              key: ValueKey('unsaved-badge'),
              tone: Tone.warning,
            ),
          if (!editorOpen &&
              highlighted != null &&
              backendForType(highlighted!['type'] as String?).known)
            AppButton(
              label: l10n.edit,
              icon: LucideIcons.pencil,
              onPressed: () => openEditor(highlighted!),
            ),
        ],
      ),
      Expanded(
        child: editorOpen
            ? _editorFields()
            : highlighted == null
            ? Center(
                child: Text(
                  schemes.isEmpty ? l10n.addToSeeDetails : l10n.selectOrAdd,
                  style: AppText.sm.copyWith(color: t.fg2),
                ),
              )
            : _detailView(highlighted!),
      ),
    ],
  );

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, size) {
      final leftWidth = size.maxWidth * (size.maxWidth < 1100 ? 0.45 : 0.5);
      return ColoredBox(
        color: t.bg,
        child: Column(
          children: [
            Expanded(
              child: Row(
                children: [
                  SizedBox(width: leftWidth, child: _leftPane()),
                  const Hairline(vertical: true),
                  Expanded(child: _rightPane()),
                ],
              ),
            ),
            _statusBar(),
          ],
        ),
      );
    },
  );
}

/// Scheme health for the list dot, badge and detail status.
class SchemeHealth {
  const SchemeHealth(
    this.dot,
    this.detail, {
    this.badge,
    this.badgeTone = Tone.neutral,
  });
  final Tone dot;
  final String detail;
  final String? badge;
  final Tone badgeTone;
}

SchemeHealth schemeHealth(Map<String, dynamic> a) {
  if (a['draft'] == true) return SchemeHealth(Tone.neutral, l10n.unsaved);
  if (a['enabled'] != true) {
    return SchemeHealth(Tone.neutral, l10n.inactive, badge: l10n.inactive);
  }
  if (a['auth_state'] == 'required') {
    return SchemeHealth(
      Tone.warning,
      l10n.signInRequired,
      badge: l10n.signInRequired,
      badgeTone: Tone.warning,
    );
  }
  return switch (a['health']) {
    'ready' => SchemeHealth(
      Tone.success,
      backendForType(a['type'] as String?).isCLI
          ? l10n.readySignedIn
          : l10n.available,
    ),
    'unavailable' => SchemeHealth(
      Tone.danger,
      l10n.unavailable,
      badge: l10n.unavailable,
      badgeTone: Tone.danger,
    ),
    'storage_full' => SchemeHealth(
      Tone.danger,
      l10n.storageFull,
      badge: l10n.storageFull,
      badgeTone: Tone.danger,
    ),
    _ => SchemeHealth(Tone.neutral, l10n.checking),
  };
}

Tone toneOf(StatusLevel l) => switch (l) {
  StatusLevel.ok => Tone.success,
  StatusLevel.warn => Tone.warning,
  StatusLevel.error => Tone.danger,
  StatusLevel.off => Tone.neutral,
};

String fmtTokens(num n) {
  String trim(double v) {
    final s = v.toStringAsFixed(n >= 1000000 ? 2 : 1);
    var r = s;
    while (r.contains('.') && (r.endsWith('0') || r.endsWith('.'))) {
      r = r.substring(0, r.length - 1);
    }
    return r;
  }

  if (n >= 1000000) return '${trim(n / 1000000)}M';
  if (n >= 1000) return '${trim(n / 1000)}k';
  return '$n';
}

/// Outlined 36px text field from the tokens.
Widget appTextField(
  BuildContext context, {
  Key? key,
  required TextEditingController controller,
  String? placeholder,
  ValueChanged<String>? onChanged,
  ValueChanged<String>? onSubmitted,
  bool password = false,
  bool clear = false,
  bool enabled = true,
}) {
  final t = AppTokens.of(context);
  return TextField(
    key: key,
    controller: controller,
    enabled: enabled,
    onChanged: onChanged,
    onSubmitted: onSubmitted,
    filled: false,
    // white field with a hairline border (the default tints it grey)
    decoration: BoxDecoration(
      color: enabled ? t.surface : t.subtle,
      borderRadius: BorderRadius.circular(AppRadius.control),
      border: Border.all(color: t.checkboxBorder),
    ),
    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
    style: AppText.md.copyWith(color: t.fg),
    placeholder: placeholder == null
        ? null
        : Text(placeholder, style: AppText.md.copyWith(color: t.fg3)),
    features: [
      if (password) const InputFeature.passwordToggle(),
      if (clear) const InputFeature.clear(),
    ],
  );
}

/// Anchored ⋮ menu of a scheme row.
class SchemeMenu extends StatelessWidget {
  const SchemeMenu({super.key, required this.onSelected});
  final ValueChanged<String> onSelected;

  @override
  Widget build(BuildContext context) {
    final t = AppTokens.of(context);
    Widget item(String v, IconData icon, String label, {bool danger = false}) =>
        _MenuItem(
          key: ValueKey('menu-$v'),
          icon: icon,
          label: label,
          color: danger ? t.danger : null,
          onTap: () => onSelected(v),
        );
    return Container(
      key: const ValueKey('scheme-menu'),
      width: 184,
      padding: const EdgeInsets.all(4),
      decoration: BoxDecoration(
        color: t.surface,
        borderRadius: BorderRadius.circular(AppRadius.control),
        border: Border.all(color: t.border),
        boxShadow: [
          BoxShadow(
            color: t.shadow,
            blurRadius: 16,
            offset: const Offset(0, 4),
          ),
        ],
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          item('rename', LucideIcons.pencil, l10n.rename),
          item('default', LucideIcons.star, l10n.setDefault),
          item('test', LucideIcons.play, l10n.testConnection),
          Container(
            height: 1,
            margin: const EdgeInsets.symmetric(vertical: 4),
            color: t.border,
          ),
          item('delete', LucideIcons.trash2, l10n.deleteProfile, danger: true),
        ],
      ),
    );
  }
}

class _MenuItem extends StatefulWidget {
  const _MenuItem({
    super.key,
    required this.icon,
    required this.label,
    required this.onTap,
    this.color,
  });
  final IconData icon;
  final String label;
  final VoidCallback onTap;
  final Color? color;

  @override
  State<_MenuItem> createState() => _MenuItemState();
}

class _MenuItemState extends State<_MenuItem> {
  bool hover = false;

  @override
  Widget build(BuildContext context) {
    final t = AppTokens.of(context);
    return MouseRegion(
      cursor: SystemMouseCursors.click,
      onEnter: (_) => setState(() => hover = true),
      onExit: (_) => setState(() => hover = false),
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: widget.onTap,
        child: Container(
          height: 32,
          padding: const EdgeInsets.symmetric(horizontal: 8),
          decoration: BoxDecoration(
            color: hover ? t.mutedBg : null,
            borderRadius: BorderRadius.circular(AppRadius.badge),
          ),
          child: Row(
            children: [
              Icon(widget.icon, size: 16, color: widget.color ?? t.fg2),
              const SizedBox(width: 8),
              Text(
                widget.label,
                style: AppText.sm.copyWith(color: widget.color ?? t.fg),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Body of the 删除方案 confirmation: red icon, name, impact, irreversible.
class DeleteSchemeMessage extends StatelessWidget {
  const DeleteSchemeMessage({
    super.key,
    required this.name,
    required this.affected,
  });
  final String name;
  final List<String> affected;

  @override
  Widget build(BuildContext context) {
    final t = AppTokens.of(context);
    final impact = affected.isEmpty
        ? l10n.noGrants
        : l10n.loseAccess(affected.length, affected.join(l10n.listSeparator));
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          width: 40,
          height: 40,
          alignment: Alignment.center,
          decoration: BoxDecoration(color: t.danger50, shape: BoxShape.circle),
          child: Icon(LucideIcons.trash2, size: 20, color: t.danger),
        ),
        const SizedBox(width: 16),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                l10n.deleteProfileQuestion(name),
                style: AppText.sm.copyWith(
                  color: t.fg,
                  fontWeight: AppText.semibold,
                ),
              ),
              const SizedBox(height: 4),
              Text(impact, style: AppText.sm.copyWith(color: t.fg2)),
            ],
          ),
        ),
      ],
    );
  }
}

/// Converts an AdapterView (list_adapters output) into an edit body. The view
/// carries computed, display-only values (effective capabilities incl. param
/// markers, effective concurrency, health…); only the stored configuration
/// may be sent back, so the kernel never persists derived data.
Map<String, dynamic> adapterEditBody(
  Map<String, dynamic> view,
  Map<String, dynamic> changes,
) {
  const editable = {
    'id',
    'type',
    'name',
    'provider',
    'base_url',
    'codex_bin',
    'executable',
    'models',
    'context_window',
    'max_output_tokens',
    'reasoning_effort',
    'is_default',
    'enabled',
    'skip_model_probe',
  };
  final body = <String, dynamic>{
    for (final e in view.entries)
      if (editable.contains(e.key)) e.key: e.value,
  };
  if (view.containsKey('configured_capabilities')) {
    body['capabilities'] = view['configured_capabilities'] ?? <String>[];
  }
  if (view.containsKey('configured_concurrency')) {
    body['concurrency'] = view['configured_concurrency'] ?? 0;
  }
  body.addAll(changes);
  return body;
}
