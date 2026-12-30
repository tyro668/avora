import Foundation
import XCTest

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
