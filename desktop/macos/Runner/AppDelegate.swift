import Cocoa
import CoreFoundation
import FlutterMacOS

// Cmd-Q、托盘退出和更新共用一个状态；主线程上先取得退出权的一方独占到释放或退出。
enum RunnerLifecycle: Equatable {
  case idle, reserved(String), quitting, ready

  var canShowWindow: Bool { self != .quitting && self != .ready }

  private static func isAdHocBuild(_ info: [String: Any]?) -> Bool {
    #if AVORA_SPARKLE
    // 即使误写了 plist 开关，Sparkle 构建也绝不切换更新器。
    return false
    #else
    // Swift 的 as? Bool 也可能接受数值 1，必须确认 plist 中的类型是布尔。
    guard let enabled = info?["AvoraAdHocUpdates"] as? NSNumber else { return false }
    return CFGetTypeID(enabled) == CFBooleanGetTypeID() && enabled.boolValue
    #endif
  }

  static func supportsAdHoc(info: [String: Any]?, bundle: URL, home: URL) -> Bool {
    guard isAdHocBuild(info), info?["CFBundleIdentifier"] as? String == UpdateTarget.bundleID,
          bundle.isFileURL, !bundle.pathComponents.contains("AppTranslocation") else { return false }
    let path = bundle.path
    let userInstall = home.appendingPathComponent("Applications/Avora.app", isDirectory: true)
    return (path == "/Applications/Avora.app" || path == userInstall.path) &&
      path == bundle.standardizedFileURL.path && path == bundle.resolvingSymlinksInPath().path
  }

  private static func validTransaction(_ token: String) -> Bool {
    token.utf8.count == 32 && token.range(of: #"\A[a-f0-9]{32}\z"#, options: .regularExpression) != nil
  }

  // 新进程的回执只认启动参数，与旧进程的预留无关；重复或损坏的参数不能择一使用。
  static func launchTransaction(info: [String: Any]?, arguments: [String]) -> String? {
    guard isAdHocBuild(info) else { return nil }
    let flag = "--avora-update-transaction"
    let prefix = flag + "="
    var transaction: String?
    for argument in arguments.dropFirst() {
      guard argument != flag else { return nil }
      guard argument.hasPrefix(prefix) else { continue }
      let token = String(argument.dropFirst(prefix.count))
      guard transaction == nil, validTransaction(token) else { return nil }
      transaction = token
    }
    return transaction
  }

  mutating func reserve(_ transaction: Any?) -> Bool {
    guard self == .idle, let token = transaction as? String, Self.validTransaction(token) else { return false }
    self = .reserved(token)
    return true
  }

  mutating func release(_ transaction: Any?) -> Bool {
    guard let token = transaction as? String, self == .reserved(token) else { return false }
    self = .idle
    return true
  }

  mutating func exitAdHoc(_ transaction: Any?, supported: Bool) -> Bool {
    guard supported, let token = transaction as? String, self == .reserved(token) else { return false }
    // 先消费预留再回调 Dart，退出前不能再 release、二次交接或启动普通停核流程。
    self = .ready
    return true
  }

  enum QuitAction { case stopKernel, wait, cancel, terminate }

  mutating func requestQuit(hasTray: Bool) -> QuitAction {
    switch self {
    case .reserved: return .cancel
    case .quitting: return .wait
    case .ready: return .terminate
    case .idle:
      self = hasTray ? .quitting : .ready
      return hasTray ? .stopKernel : .terminate
    }
  }

  // 仅对已经返回 terminateLater 的请求回复一次，不能用 quitReady 越过更新预留。
  mutating func quitReady() -> Bool {
    guard self == .quitting else { return false }
    self = .ready
    return true
  }
}

@main
@MainActor
class AppDelegate: FlutterAppDelegate {
  private var statusItem: NSStatusItem?
  private let settingsItem = NSMenuItem(title: "Settings", action: #selector(AppDelegate.trayConfig), keyEquivalent: "")
  private let updateItem = NSMenuItem(title: "", action: #selector(AppDelegate.trayCheckUpdate), keyEquivalent: "")
  private let quitItem = NSMenuItem(title: "Quit", action: #selector(AppDelegate.trayQuit), keyEquivalent: "")
  private var trayChannel: FlutterMethodChannel?
  private var updateChannel: FlutterMethodChannel?
  private var lifecycle = RunnerLifecycle.idle
  #if AVORA_SPARKLE
  private var updateSession: SparkleSession?
  private var repairRequired = false
  #endif
  /// Upper bound for the Dart quit flow (its own kernel stop timeout is 5 s).
  private static let quitFallbackSeconds: TimeInterval = 8

  func registerUpdateChannel(with controller: FlutterViewController) {
    updateChannel = FlutterMethodChannel(
      name: "avora/update", binaryMessenger: controller.engine.binaryMessenger)
    updateChannel?.setMethodCallHandler { [weak self] call, result in
      self?.handleUpdate(call, result: result)
    }
  }

  override func applicationDidFinishLaunching(_ notification: Notification) {
    if let controller = mainFlutterWindow?.contentViewController as? FlutterViewController {
      trayChannel = FlutterMethodChannel(
        name: "avora/tray", binaryMessenger: controller.engine.binaryMessenger)
      trayChannel?.setMethodCallHandler { [weak self] call, result in
        switch call.method {
        case "setLabels":
          if let labels = call.arguments as? [String: String],
             let settings = labels["settings"], let quit = labels["quit"] {
            self?.settingsItem.title = settings
            self?.quitItem.title = quit
            if let update = labels["update"], !update.isEmpty {
              self?.updateItem.title = update
              self?.updateItem.isHidden = false
            }
          }
          result(nil)
        case "hideDock":
          NSApp.setActivationPolicy(.accessory)
          result(nil)
        case "showDock":
          NSApp.setActivationPolicy(.regular)
          result(nil)
        case "quitReady":
          self?.allowTerminate()
          result(nil)
        default:
          result(FlutterMethodNotImplemented)
        }
      }
    }
    setupStatusItem()
    super.applicationDidFinishLaunching(notification)
  }

  private var adHocSupported: Bool {
    RunnerLifecycle.supportsAdHoc(
      info: Bundle.main.infoDictionary, bundle: Bundle.main.bundleURL,
      home: FileManager.default.homeDirectoryForCurrentUser)
  }

  private var canReserve: Bool {
    guard lifecycle == .idle else { return false }
    #if AVORA_SPARKLE
    return !repairRequired && updateSession == nil
    #else
    return adHocSupported
    #endif
  }

  private func handleUpdate(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    switch call.method {
    case "launchTransaction":
      result(RunnerLifecycle.launchTransaction(info: Bundle.main.infoDictionary, arguments: CommandLine.arguments))
    case "rejectLaunch":
      guard lifecycle == .idle, let token = call.arguments as? String,
            token == RunnerLifecycle.launchTransaction(info: Bundle.main.infoDictionary, arguments: CommandLine.arguments) else {
        result(false)
        return
      }
      result(true)
      // 失败的新进程按普通退出流程停核。只有确认进程结束，独立助手才可恢复备份。
      DispatchQueue.main.async { NSApp.terminate(nil) }
    case "supported":
      #if AVORA_SPARKLE
      guard canReserve else { result(false); return }
      // 校验磁盘上的整包签名，普通检查不可阻塞 Flutter 的平台线程。
      DispatchQueue.global(qos: .utility).async {
        let valid = SparkleSession.supported()
        DispatchQueue.main.async { [weak self] in result(valid && self?.canReserve == true) }
      }
      #else
      result(canReserve)
      #endif
    case "reserve":
      result(canReserve && lifecycle.reserve(call.arguments))
    case "release":
      #if AVORA_SPARKLE
      guard updateSession == nil else { result(false); return }
      #endif
      result(lifecycle.release(call.arguments))
    case "exitAdHoc":
      guard lifecycle.exitAdHoc(call.arguments, supported: adHocSupported) else {
        result(false)
        return
      }
      result(true)
      // 先把应答交给 Flutter，再由 AppKit 退出；Dart 不再另走 quitReady / destroy。
      DispatchQueue.main.async { NSApp.terminate(nil) }
    case "cancel":
      #if AVORA_SPARKLE
      result(updateSession?.cancel() ?? false)
      #else
      result(false)
      #endif
    case "install":
      #if AVORA_SPARKLE
      installSparkle(call.arguments, result: result)
      #else
      result(FlutterError(code: "unavailable", message: nil, details: nil))
      #endif
    default:
      result(FlutterMethodNotImplemented)
    }
  }

  #if AVORA_SPARKLE
  private func installSparkle(_ arguments: Any?, result: @escaping FlutterResult) {
    guard let args = arguments as? [String: Any], let token = args["transaction"] as? String,
          lifecycle == .reserved(token), !repairRequired, updateSession == nil else {
      result(FlutterError(code: repairRequired ? "repair" : "busy", message: nil, details: nil))
      return
    }
    guard SparkleSession.supported(), let host = Bundle.main.infoDictionary,
          let target = UpdateTarget(args, host: host) else {
      result(FlutterError(code: "unavailable", message: nil, details: nil))
      return
    }
    let session = SparkleSession(target: target, report: { [weak self] stage, bytes, total in
      self?.updateChannel?.invokeMethod("progress", arguments: ["stage": stage, "bytes": bytes, "total": total])
    }, completion: { [weak self] code in
      self?.repairRequired = code == "repair"
      self?.updateSession = nil
      result(FlutterError(code: code, message: nil, details: nil))
    })
    updateSession = session
    session.start()
  }
  #endif

  // 不另建英文兜底文案，收到 Dart 当前语言的菜单标签后再显示。
  private func setupStatusItem() {
    statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    if let button = statusItem?.button {
      button.image = Self.trayImage()
      button.toolTip = "Avora"
    }
    let menu = NSMenu()
    settingsItem.target = self
    updateItem.target = self
    updateItem.isHidden = updateItem.title.isEmpty
    quitItem.target = self
    menu.addItem(settingsItem)
    menu.addItem(updateItem)
    menu.addItem(.separator())
    menu.addItem(quitItem)
    statusItem?.menu = menu
  }

  // 与应用图标使用同一连接标识；模板图由系统适配菜单栏深浅色。
  private static func trayImage() -> NSImage {
    let image = NSImage(named: NSImage.Name("TrayIcon"))
      ?? NSImage(systemSymbolName: "link", accessibilityDescription: "Avora")
      ?? NSImage()
    image.size = NSSize(width: 18, height: 18)
    image.isTemplate = true
    return image
  }

  @objc private func trayConfig() {
    guard lifecycle.canShowWindow else { return }
    trayChannel?.invokeMethod("config", arguments: nil)
  }

  @objc private func trayCheckUpdate() {
    guard lifecycle == .idle else { return }
    trayChannel?.invokeMethod("checkUpdate", arguments: nil)
  }

  @objc private func trayQuit() {
    guard lifecycle == .idle else { return }
    // 同 Cmd-Q：先锁定普通退出，再通知 Dart，避免托盘退出与 reserve 交错。
    NSApp.terminate(nil)
  }

  // Cmd-Q, the app menu, the Dock and logout all end here (audit3 P2-11):
  // they must run the same timeout-protected graceful kernel shutdown as
  // the tray's 退出, not kill the process with the kernel still running.
  override func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
    // Sparkle 已经在确认停核之后才启动；仅它准备重启时才放行，不能套用普通退出超时。
    #if AVORA_SPARKLE
    if let session = updateSession { return session.relaunching ? .terminateNow : .terminateCancel }
    #endif
    switch lifecycle.requestQuit(hasTray: trayChannel != nil) {
    case .cancel: return .terminateCancel
    case .terminate: return .terminateNow
    case .wait: return .terminateLater
    case .stopKernel:
      trayChannel?.invokeMethod("quit", arguments: nil)
      DispatchQueue.main.asyncAfter(deadline: .now() + Self.quitFallbackSeconds) { [weak self] in
        self?.allowTerminate()  // the Dart side hung: quit anyway
      }
      return .terminateLater
    }
  }

  private func allowTerminate() {
    if lifecycle.quitReady() {
      NSApp.reply(toApplicationShouldTerminate: true)
    }
  }

  // 托盘常驻：关闭最后一个窗口不退出进程。
  override func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
    return false
  }

  // 点击 Dock 图标或再次打开应用时，如果当前无可见窗口则拉起配置界面。
  override func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
    guard lifecycle.canShowWindow else { return false }
    if !flag { trayConfig() }
    return true
  }

  override func applicationSupportsSecureRestorableState(_ app: NSApplication) -> Bool {
    return true
  }
}
