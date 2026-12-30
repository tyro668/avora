import Foundation
import XCTest
#if DEBUG
@testable import Avora
#endif

final class RunnerTests: XCTestCase {
  private let host: [String: Any] = [
    "CFBundleIdentifier": "dev.avora.desktop", "CFBundleShortVersionString": "2.9.9", "CFBundleVersion": "123"
  ]
  // 仅测试参数与 enclosure 精确绑定；不生成签名密钥，不替代 Sparkle 的签名验证。
  private let signature = Data(0..<64).base64EncodedString()
  private let release = "https://github.com/tyro668/avora/releases/download/v2.10.0"
  private let digest = String(repeating: "b", count: 64)
  private var args: [String: Any] {
    ["version": "2.10.0", "build": "124", "length": NSNumber(value: 123456), "edSignature": signature,
     "url": release + "/Avora-2.10.0-macos-universal.zip",
     "tag": "v2.10.0", "sha256": digest,
     "feedURL": "https://raw.githubusercontent.com/tyro668/avora/update-metadata/sparkle/" + digest + "/appcast.xml"]
  }

  func testExactTarget() throws {
    let target = try XCTUnwrap(UpdateTarget(args, host: host))
    XCTAssertEqual(target.version, "2.10.0")
    XCTAssertEqual(target.build, "124")
    XCTAssertEqual(target.length, 123456)
    XCTAssertEqual(target.signature, signature)
    for field in args.keys {
      var incomplete = args
      incomplete[field] = nil
      XCTAssertNil(UpdateTarget(incomplete, host: host), field)
    }
  }

  func testOnlyStableStrictlyNewerVersionAndBuild() {
    for version in ["2.10.0", "2.11.0", "02.1.1", "2.1.1-rc", "2.0.65536", "2.0", "", "1.+1.0"] {
      var previous = host
      previous["CFBundleShortVersionString"] = version
      XCTAssertNil(UpdateTarget(args, host: previous), version)
    }
    for build in ["123", "122", "-1", "+124", "0124", "18446744073709551616", "124\n"] {
      var invalid = args
      invalid["build"] = build
      XCTAssertNil(UpdateTarget(invalid, host: host), build)
    }
    var otherApp = host
    otherApp["CFBundleIdentifier"] = "example.test"
    XCTAssertNil(UpdateTarget(args, host: otherApp))
  }

  func testRejectsUntrustedSourcesAndInvalidMetadata() {
    let variants: [String: [Any]] = [
      "tag": ["v2.10.0-rc", "v2.10.0/other", "2.10.0"],
      "sha256": [String(repeating: "e", count: 64), "../", ""],
      "feedURL": ["file:///appcast.xml", "https://example.org/appcast.xml", release + "/appcast.xml?new"],
      "url": [release + "/Avora-2.10.0-macos-universal.dmg", "https://github.com@evil.example/file.zip"],
      "length": [0, -1, true, 123.5, NSNumber(value: true), NSNumber(value: 123.0), "123456", Int64.max],
      "edSignature": ["", signature + "\n", Data(repeating: 0, count: 64).base64EncodedString()]
    ]
    for (field, values) in variants {
      for value in values {
        var invalid = args
        invalid[field] = value
        XCTAssertNil(UpdateTarget(invalid, host: host), field)
      }
    }
  }

  func testBindsActualSparkleEnclosure() throws {
    let target = try XCTUnwrap(UpdateTarget(args, host: host))
    let enclosure = ["url": target.archive, "type": "application/octet-stream",
                     "length": "123456", "sparkle:edSignature": signature]
    var item: [AnyHashable: Any] = ["sparkle:version": target.build,
                                    "sparkle:shortVersionString": target.version, "enclosure": enclosure]
    XCTAssertTrue(target.matches(item))
    for (key, value) in ["url": target.archive + "#", "type": "text/html", "length": "0123456",
                         "sparkle:edSignature": signature + " ", "sparkle:deltaFrom": "123",
                         "sparkle:version": target.build, "sparkle:shortVersionString": target.version,
                         "sparkle:installationType": "package"] {
      var wrong = enclosure
      wrong[key] = value
      item["enclosure"] = wrong
      XCTAssertFalse(target.matches(item), key)
    }
    item["enclosure"] = enclosure
    for key in ["sparkle:deltas", "sparkle:informationalUpdate", "sparkle:channel",
                "sparkle:version", "sparkle:shortVersionString"] {
      var wrong = item
      wrong[key] = ""
      XCTAssertFalse(target.matches(wrong), key)
    }
    XCTAssertFalse(target.matches([:]))
  }
}

#if DEBUG
extension RunnerTests {
  private var transaction: String { String(repeating: "a1", count: 16) }
  private var other: String { String(repeating: "b2", count: 16) }

  func testLaunchTransactionRequiresAdHocBuildAndReturnsTheActualToken() {
    let arguments = ["Avora", "-psn_0_42", "--avora-update-transaction=" + other, "--unrelated"]
    var info = host
    for value: Any? in [nil, false, "true", NSNumber(value: 1)] {
      info["AvoraAdHocUpdates"] = value
      XCTAssertNil(RunnerLifecycle.launchTransaction(info: info, arguments: arguments))
    }
    info["AvoraAdHocUpdates"] = true
    #if AVORA_SPARKLE
    XCTAssertNil(RunnerLifecycle.launchTransaction(info: info, arguments: arguments))
    #else
    XCTAssertEqual(RunnerLifecycle.launchTransaction(info: info, arguments: arguments), other)
    #endif
  }

  func testLaunchTransactionRejectsMissingMalformedOrAmbiguousFlags() {
    var info = host
    info["AvoraAdHocUpdates"] = true
    let flag = "--avora-update-transaction"
    let prefix = flag + "="
    let valid = prefix + transaction
    for arguments in [[], [valid], ["Avora"], ["Avora", flag, transaction], ["Avora", "x" + valid],
                      ["Avora", valid, valid], ["Avora", valid, prefix + other], ["Avora", flag, valid],
                      ["Avora", valid, prefix], ["Avora", prefix + "bad", valid]] {
      XCTAssertNil(RunnerLifecycle.launchTransaction(info: info, arguments: arguments))
    }
    for value in ["", transaction.uppercased(), String(transaction.dropLast()), transaction + "0",
                  transaction + "\n", " " + transaction, String(repeating: "g", count: 32)] {
      XCTAssertNil(RunnerLifecycle.launchTransaction(info: info, arguments: ["Avora", prefix + value]))
    }
  }

  func testAdHocRequiresExplicitBooleanAndCanonicalAvoraInstall() {
    let home = URL(fileURLWithPath: "/Users/avora-test", isDirectory: true)
    let system = "/Applications/Avora.app"
    let personal = "/Users/avora-test/Applications/Avora.app"
    func supported(_ path: String, flag: Any? = true, id: String = "dev.avora.desktop") -> Bool {
      var info: [String: Any] = ["CFBundleIdentifier": id]
      info["AvoraAdHocUpdates"] = flag
      return RunnerLifecycle.supportsAdHoc(info: info, bundle: URL(fileURLWithPath: path), home: home)
    }
    #if AVORA_SPARKLE
    XCTAssertFalse(supported(system))
    XCTAssertFalse(supported(personal))
    #else
    XCTAssertTrue(supported(system))
    XCTAssertTrue(supported(personal))
    #endif
    XCTAssertFalse(supported(system, flag: nil))
    XCTAssertFalse(supported(system, flag: false))
    XCTAssertFalse(supported(system, flag: "true"))
    XCTAssertFalse(supported(system, flag: NSNumber(value: 1)))
    XCTAssertFalse(supported(system, id: "example.test"))
    for path in ["/Volumes/Avora/Avora.app", "/Applications/Renamed.app", "/Applications/Test/Avora.app",
                 "/Users/other/Applications/Avora.app", "/Users/avora-test/Downloads/Avora.app",
                 "/private/var/folders/test/AppTranslocation/id/d/Avora.app"] {
      XCTAssertFalse(supported(path), path)
    }
  }

  func testAdHocRejectsSymlinkAndTranslocatedHome() throws {
    let files = FileManager.default
    let root = files.temporaryDirectory.resolvingSymlinksInPath().appendingPathComponent(UUID().uuidString)
    let real = root.appendingPathComponent("Actual.app")
    let alias = root.appendingPathComponent("Applications/Avora.app")
    try files.createDirectory(at: root, withIntermediateDirectories: false)
    defer { try? files.removeItem(at: root) }
    try files.createDirectory(at: real, withIntermediateDirectories: false)
    try files.createDirectory(at: alias.deletingLastPathComponent(), withIntermediateDirectories: false)
    try files.createSymbolicLink(at: alias, withDestinationURL: real)
    let info: [String: Any] = ["CFBundleIdentifier": "dev.avora.desktop", "AvoraAdHocUpdates": true]
    XCTAssertFalse(RunnerLifecycle.supportsAdHoc(info: info, bundle: alias, home: root))
    let home = root.appendingPathComponent("AppTranslocation/id/d")
    let bundle = home.appendingPathComponent("Applications/Avora.app")
    XCTAssertFalse(RunnerLifecycle.supportsAdHoc(info: info, bundle: bundle, home: home))
  }

  func testReservationRequiresExactOwnerAndCannotBeReplayedAfterRelease() {
    var life = RunnerLifecycle.idle
    for invalid: Any in [NSNull(), 42, ["transaction": transaction], "", other.uppercased(),
                         String(other.dropFirst()), other + "0", other + "\n", String(repeating: "g", count: 32)] {
      XCTAssertFalse(life.reserve(invalid))
    }
    XCTAssertFalse(life.exitAdHoc(transaction, supported: true))
    XCTAssertFalse(life.release(transaction))
    XCTAssertTrue(life.reserve(transaction))
    XCTAssertFalse(life.reserve(transaction))
    XCTAssertFalse(life.reserve(other))
    XCTAssertFalse(life.release(nil))
    XCTAssertFalse(life.exitAdHoc(["transaction": transaction], supported: true))
    XCTAssertFalse(life.release(other))
    XCTAssertFalse(life.exitAdHoc(other, supported: true))
    XCTAssertFalse(life.exitAdHoc(transaction, supported: false))
    XCTAssertTrue(life.release(transaction))
    XCTAssertFalse(life.quitReady())
    XCTAssertFalse(life.exitAdHoc(transaction, supported: true))
    XCTAssertTrue(life.reserve(other))
    XCTAssertFalse(life.release(transaction))
    XCTAssertTrue(life.release(other))
    XCTAssertEqual(life.requestQuit(hasTray: true), .stopKernel)
  }

  func testReservationBlocksNormalQuitUntilOneShotHandoff() {
    var life = RunnerLifecycle.idle
    XCTAssertTrue(life.reserve(transaction))
    XCTAssertEqual(life.requestQuit(hasTray: true), .cancel)
    XCTAssertEqual(life.requestQuit(hasTray: false), .cancel)
    XCTAssertFalse(life.quitReady())
    XCTAssertTrue(life.canShowWindow)
    XCTAssertTrue(life.exitAdHoc(transaction, supported: true))
    XCTAssertFalse(life.canShowWindow)
    XCTAssertFalse(life.release(transaction))
    XCTAssertFalse(life.reserve(other))
    XCTAssertFalse(life.exitAdHoc(transaction, supported: true))
    XCTAssertFalse(life.quitReady())
    XCTAssertEqual(life.requestQuit(hasTray: true), .terminate)
  }

  func testOrdinaryQuitWinsRaceAndStopsKernelOnlyOnce() {
    var life = RunnerLifecycle.idle
    XCTAssertEqual(life.requestQuit(hasTray: true), .stopKernel)
    XCTAssertFalse(life.canShowWindow)
    XCTAssertFalse(life.reserve(transaction))
    XCTAssertEqual(life.requestQuit(hasTray: true), .wait)
    XCTAssertFalse(life.exitAdHoc(transaction, supported: true))
    XCTAssertTrue(life.quitReady())
    XCTAssertFalse(life.quitReady())
    XCTAssertFalse(life.reserve(transaction))
    XCTAssertEqual(life.requestQuit(hasTray: true), .terminate)
    var noTray = RunnerLifecycle.idle
    XCTAssertEqual(noTray.requestQuit(hasTray: false), .terminate)
    XCTAssertFalse(noTray.reserve(transaction))
  }
}
#endif
