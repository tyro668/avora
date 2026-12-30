import Foundation

#if AVORA_SPARKLE
import Security
import Sparkle

/// 一次显式授权对应一个 updater。平时（包括应用启动、预约、检查更新）不创建 Sparkle。
@MainActor
final class SparkleSession: NSObject, SPUUpdaterDelegate, SPUUserDriver {
  private enum Phase { case starting, checking, downloading, extracting, installing }
  private var phase = Phase.starting
  private let target: UpdateTarget
  private let report: (String, Int64, Int64) -> Void
  private var completion: ((String) -> Void)?
  private var driver: SPUUpdater?
  private var selected: SUAppcastItem?
  private var cancelAction: (() -> Void)?
  private var stopped: String?
  private var received: UInt64 = 0
  private var lastPercent = -1
  private(set) var relaunching = false

  init(target: UpdateTarget, report: @escaping (String, Int64, Int64) -> Void,
       completion: @escaping (String) -> Void) {
    self.target = target
    self.report = report
    self.completion = completion
  }

  nonisolated static func supported() -> Bool {
    let bundle = Bundle.main
    let path = bundle.bundleURL.resolvingSymlinksInPath()
    let files = FileManager.default
    let homeApplications = files.homeDirectoryForCurrentUser.appendingPathComponent("Applications")
    guard bundle.bundleIdentifier == UpdateTarget.bundleID,
          let info = bundle.infoDictionary,
          let key = info["SUPublicEDKey"] as? String, UpdateTarget.canonicalBase64(key, bytes: 32),
          let team = info["AvoraSparkleTeamID"] as? String,
          team.range(of: #"\A[A-Z0-9]{10}\z"#, options: .regularExpression) != nil,
          info["SURequireSignedFeed"] as? Bool == true,
          info["SURequireFeedBundleIdentifier"] as? Bool == true,
          info["SUVerifyUpdateBeforeExtraction"] as? Bool == true,
          info["SUSignedFeedFailureExpirationInterval"] as? Int == 0,
          info["SUAllowsKeyRotationBeforeExtraction"] as? Bool == false,
          info["SUAllowsPackageUpdates"] as? Bool == false,
          info["SUAllowsAutomaticUpdates"] as? Bool == false,
          info["SUEnableAutomaticChecks"] as? Bool == false,
          info["SUEnableSystemProfiling"] as? Bool == false,
          path.path == bundle.bundleURL.path,
          path.deletingLastPathComponent().path == "/Applications" ||
            path.deletingLastPathComponent().path == homeApplications.path,
          (try? path.resourceValues(forKeys: [.volumeIsReadOnlyKey]).volumeIsReadOnly) == false,
          files.isWritableFile(atPath: path.path),
          files.isWritableFile(atPath: path.deletingLastPathComponent().path) else { return false }
    let requirement = "anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists " +
      "and certificate leaf[field.1.2.840.113635.100.6.1.13] exists " +
      "and identifier \"\(UpdateTarget.bundleID)\" and certificate leaf[subject.OU] = \"\(team)\""
    var code: SecStaticCode?
    var policy: SecRequirement?
    guard SecStaticCodeCreateWithPath(path as CFURL, [], &code) == errSecSuccess, let code = code,
          SecRequirementCreateWithString(requirement as CFString, [], &policy) == errSecSuccess,
          let policy = policy else { return false }
    return SecStaticCodeCheckValidity(code, [], policy) == errSecSuccess
  }

  func start() {
    let updater = SPUUpdater(hostBundle: .main, applicationBundle: .main, userDriver: self, delegate: self)
    driver = updater
    updater.automaticallyChecksForUpdates = false
    updater.automaticallyDownloadsUpdates = false
    updater.sendsSystemProfile = false
    _ = updater.clearFeedURLFromUserDefaults()
    do { try updater.start() } catch { finish("unavailable"); return }
    guard updater.feedURL?.absoluteString == target.feed, updater.canCheckForUpdates,
          !updater.automaticallyChecksForUpdates, !updater.automaticallyDownloadsUpdates,
          !updater.sendsSystemProfile else {
      finish("unavailable")
      return
    }
    updater.checkForUpdates()
  }

  // 不在这里提前恢复旧内核。取消请求与下载完成可能并发，必须等整个周期结束。
  @discardableResult
  func cancel(_ reason: String = "cancelled") -> Bool {
    guard let action = cancelAction, stopped == nil else { return false }
    stopped = reason
    cancelAction = nil
    action()
    return true
  }

  private func armCancellation(_ action: @escaping () -> Void, seconds: Int) {
    cancelAction = action
    let stage = phase
    DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(seconds)) { [weak self] in
      guard let self = self, self.phase == stage else { return }
      self.cancel("timeout")
    }
  }

  private func finish(_ status: String) {
    cancelAction = nil
    driver = nil
    let callback = completion
    completion = nil
    callback?(status)
  }

  func feedURLString(for updater: SPUUpdater) -> String? { target.feed }
  func updaterShouldPromptForPermissionToCheck(forUpdates updater: SPUUpdater) -> Bool { false }
  func updater(_ updater: SPUUpdater, shouldDownloadReleaseNotesForUpdate item: SUAppcastItem) -> Bool { false }
  func updater(_ updater: SPUUpdater, mayPerform check: SPUUpdateCheck) throws {
    guard check == .updates, phase == .starting, driver === updater, stopped == nil else { throw Reject.invalid }
  }

  private enum Reject: Error { case invalid }
  private func matches(_ item: SUAppcastItem) -> Bool {
    item.signingValidationStatus == .succeeded && item.isMacOsUpdate &&
      !item.isInformationOnlyUpdate && !item.isDeltaUpdate && item.deltaUpdates == nil &&
      item.installationType == "application" && item.channel == nil && item.hardwareRequirements.isEmpty &&
      item.displayVersionString == target.version && item.versionString == target.build &&
      item.fileURL?.absoluteString == target.archive && item.contentLength == target.length &&
      target.matches(item.propertiesDictionary)
  }

  // 此回调收到 Sparkle 尚未按平台、系统要求等筛选的整份 feed。
  func updater(_ updater: SPUUpdater, didFinishLoading appcast: SUAppcast) {
    cancelAction = nil
    guard driver === updater, phase == .checking, stopped == nil, selected == nil,
          appcast.signingValidationStatus == .succeeded, appcast.items.count == 1,
          let item = appcast.items.first, matches(item) else { stopped = "mismatch"; return }
    selected = item
  }

  func updater(_ updater: SPUUpdater, shouldProceedWithUpdate item: SUAppcastItem,
               updateCheck: SPUUpdateCheck) throws {
    guard driver === updater, updateCheck == .updates, phase == .checking, stopped == nil,
          item === selected, matches(item) else { throw Reject.invalid }
  }

  func updater(_ updater: SPUUpdater, didDownloadUpdate item: SUAppcastItem) {
    cancelAction = nil
    if item !== selected || !matches(item) || received != target.length { stopped = "mismatch" }
    // 2.11 的下载完成回调返回后立即调用 extractUpdate；此后不能再保证没有待安装状态。
    phase = .extracting
  }

  func updaterWillRelaunchApplication(_ updater: SPUUpdater) {
    guard phase == .installing, stopped == nil, driver === updater else { return }
    relaunching = true
    report("relaunching", Int64(received), Int64(target.length))
  }

  func updater(_ updater: SPUUpdater, didFinishUpdateCycleFor check: SPUUpdateCheck, error: Error?) {
    guard driver === updater, check == .updates else { return }
    if relaunching && error == nil { return }  // 由 Sparkle 退出重启，不回调 Dart 重开旧核。
    // 只有明确进入了新 feed 检查且还没有交给安装器，才可能安全地恢复旧核。
    let safe = !updater.sessionInProgress && (phase == .checking || phase == .downloading)
    finish(safe ? (stopped ?? "failed") : "repair")
  }

  // MARK: - SPUUserDriver. Flutter 提供唯一 UI，不显示或加载远程说明。
  func show(_ request: SPUUpdatePermissionRequest, reply: @escaping @Sendable (SUUpdatePermissionResponse) -> Void) {
    reply(SUUpdatePermissionResponse(automaticUpdateChecks: false, sendSystemProfile: false))
  }
  func showUserInitiatedUpdateCheck(cancellation: @escaping () -> Void) {
    phase = .checking
    armCancellation(cancellation, seconds: 60)
    report("checking", 0, Int64(target.length))
  }
  func showUpdateFound(with item: SUAppcastItem, state: SPUUserUpdateState,
                       reply: @escaping @Sendable (SPUUserUpdateChoice) -> Void) {
    guard phase == .checking, state.userInitiated, state.stage == .notDownloaded,
          item === selected, matches(item), stopped == nil else {
      // 旧缓存/已准备的安装可能绕过 shouldProceed。Skip 才会撤销，Dismiss 会保留安装。
      stopped = "mismatch"
      reply(.skip)
      return
    }
    phase = .downloading
    reply(.install)
  }
  func showDownloadInitiated(cancellation: @escaping () -> Void) {
    armCancellation(cancellation, seconds: 600)
    report("downloading", 0, Int64(target.length))
  }
  func showDownloadDidReceiveExpectedContentLength(_ length: UInt64) {
    if length != 0 && length != target.length { cancel("mismatch") }
  }
  func showDownloadDidReceiveData(ofLength length: UInt64) {
    guard phase == .downloading, stopped == nil else { return }
    guard length <= target.length - received else { cancel("mismatch"); return }
    received += length
    let percent = Int(100 * received / target.length)
    if percent != lastPercent {
      lastPercent = percent
      report("downloading", Int64(received), Int64(target.length))
    }
  }
  func showDownloadDidStartExtractingUpdate() {
    phase = .extracting
    cancelAction = nil
    report("extracting", Int64(received), Int64(target.length))
  }
  func showExtractionReceivedProgress(_ progress: Double) {}
  func showReady(toInstallAndRelaunch reply: @escaping @Sendable (SPUUserUpdateChoice) -> Void) {
    guard phase == .extracting, stopped == nil, let item = selected, matches(item),
          received == target.length, Self.supported() else { reply(.skip); return }
    phase = .installing
    report("installing", Int64(received), Int64(target.length))
    reply(.install)
  }
  func showInstallingUpdate(withApplicationTerminated terminated: Bool,
                            retryTerminatingApplication: @escaping () -> Void) {}
  func showUpdateNotFoundWithError(_ error: Error, acknowledgement: @escaping @Sendable () -> Void) { acknowledgement() }
  func showUpdaterError(_ error: Error, acknowledgement: @escaping @Sendable () -> Void) { acknowledgement() }
  func showUpdateInstalledAndRelaunched(_ relaunched: Bool, acknowledgement: @escaping @Sendable () -> Void) { acknowledgement() }
  func showUpdateReleaseNotes(with downloadData: SPUDownloadData) {}
  func showUpdateReleaseNotesFailedToDownloadWithError(_ error: Error) {}
  func dismissUpdateInstallation() { cancelAction = nil }
}
#endif
