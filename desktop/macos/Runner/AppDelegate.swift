import Cocoa
import FlutterMacOS

@main
@MainActor
class AppDelegate: FlutterAppDelegate {
  private var statusItem: NSStatusItem?
  private let settingsItem = NSMenuItem(title: "Settings", action: #selector(AppDelegate.trayConfig), keyEquivalent: "")
  private let updateItem = NSMenuItem(title: "", action: #selector(AppDelegate.trayCheckUpdate), keyEquivalent: "")
  private let quitItem = NSMenuItem(title: "Quit", action: #selector(AppDelegate.trayQuit), keyEquivalent: "")
  private var trayChannel: FlutterMethodChannel?
  private var updateChannel: FlutterMethodChannel?
  #if AVORA_SPARKLE
  private var updateSession: SparkleSession?
  private var repairRequired = false
  // Cmd-Q must not start the ordinary eight-second fallback while draining.
  private var reserved: String?
  private var updating: Bool { reserved != nil || updateSession != nil }
  #else
  private let updating = false
  #endif
  /// Dart finished the graceful kernel shutdown: terminating is allowed now.
  private var quitReady = false
  /// A Cmd-Q / Dock / system quit is waiting for that shutdown.
  private var terminatePending = false
  /// Upper bound for the Dart quit flow (its own kernel stop timeout is 5 s).
  private static let quitFallbackSeconds: TimeInterval = 8

  override func applicationDidFinishLaunching(_ notification: Notification) {
    if let controller = mainFlutterWindow?.contentViewController as? FlutterViewController {
      updateChannel = FlutterMethodChannel(
        name: "avora/update", binaryMessenger: controller.engine.binaryMessenger)
      updateChannel?.setMethodCallHandler { [weak self] call, result in
        self?.handleUpdate(call, result: result)
      }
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
          if self?.updating == false { self?.allowTerminate() }
          result(nil)
        default:
          result(FlutterMethodNotImplemented)
        }
      }
    }
    setupStatusItem()
    super.applicationDidFinishLaunching(notification)
  }

  private func handleUpdate(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    guard ["supported", "reserve", "release", "install", "cancel"].contains(call.method) else {
      result(FlutterMethodNotImplemented)
      return
    }
    #if AVORA_SPARKLE
    if call.method == "cancel" { result(updateSession?.cancel() ?? false); return }
    let available = !repairRequired && !updating && !terminatePending && !quitReady
    if call.method == "supported" {
      guard available else { result(false); return }
      // 校验磁盘上的整包签名，普通检查不可阻塞 Flutter 的平台线程。
      DispatchQueue.global(qos: .utility).async {
        let valid = SparkleSession.supported()
        DispatchQueue.main.async { result(valid) }
      }
      return
    }
    if call.method == "reserve" {
      guard available, let token = call.arguments as? String,
            token.range(of: #"\A[a-f0-9]{32}\z"#, options: .regularExpression) != nil else {
        result(false); return
      }
      reserved = token
      result(true); return
    }
    if call.method == "release" {
      guard let token = call.arguments as? String, token == reserved, updateSession == nil else {
        result(false); return
      }
      reserved = nil
      result(true); return
    }
    guard let args = call.arguments as? [String: Any], let token = args["transaction"] as? String,
          token == reserved, !repairRequired, updateSession == nil, !terminatePending, !quitReady else {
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
    #else
    if call.method == "install" {
      result(FlutterError(code: "unavailable", message: nil, details: nil))
    } else {
      result(false)
    }
    #endif
  }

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

  @objc private func trayConfig() { trayChannel?.invokeMethod("config", arguments: nil) }
  @objc private func trayCheckUpdate() {
    guard !updating, !terminatePending, !quitReady else { return }
    trayChannel?.invokeMethod("checkUpdate", arguments: nil)
  }
  @objc private func trayQuit() {
    guard !updating else { return }
    trayChannel?.invokeMethod("quit", arguments: nil)
  }

  // Cmd-Q, the app menu, the Dock and logout all end here (audit3 P2-11):
  // they must run the same timeout-protected graceful kernel shutdown as
  // the tray's 退出, not kill the process with the kernel still running.
  override func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
    // Sparkle 已经在确认停核之后才启动；仅它准备重启时才放行，不能套用普通退出超时。
    #if AVORA_SPARKLE
    if let session = updateSession { return session.relaunching ? .terminateNow : .terminateCancel }
    if reserved != nil { return .terminateCancel }
    #endif
    if quitReady || trayChannel == nil {
      return .terminateNow
    }
    if !terminatePending {
      terminatePending = true
      trayChannel?.invokeMethod("quit", arguments: nil)
      DispatchQueue.main.asyncAfter(deadline: .now() + Self.quitFallbackSeconds) { [weak self] in
        self?.allowTerminate()  // the Dart side hung: quit anyway
      }
    }
    return .terminateLater
  }

  private func allowTerminate() {
    quitReady = true
    if terminatePending {
      terminatePending = false
      NSApp.reply(toApplicationShouldTerminate: true)
    }
  }

  // 托盘常驻：关闭最后一个窗口不退出进程，退出只走托盘菜单。
  override func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
    return false
  }

  // 点击 Dock 图标或再次打开应用时，如果当前无可见窗口则拉起配置界面。
  override func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
    if !flag {
      trayChannel?.invokeMethod("config", arguments: nil)
    }
    return true
  }

  override func applicationSupportsSecureRestorableState(_ app: NSApplication) -> Bool {
    return true
  }
}
