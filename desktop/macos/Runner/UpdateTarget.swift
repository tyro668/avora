import Foundation

/// Dart 只传递本次经目录验证、再次确认且已停核的目标。更新源不是用户偏好；
/// 不直接采用传来的 URL，也不允许从 Info.plist 或 defaults 切换到另一条通道。
struct UpdateTarget {
  static let bundleID = "dev.avora.desktop"
  let version: String
  let build: String
  let length: UInt64
  let signature: String
  let archive: String
  let feed: String

  private static func stable(_ value: String) -> [UInt16]? {
    guard value.utf8.count <= 17 else { return nil }
    let components = value.split(separator: ".", omittingEmptySubsequences: false)
    let numbers = components.compactMap { UInt16($0) }
    guard numbers.count == 3, value == numbers.map({ String($0) }).joined(separator: ".") else { return nil }
    return numbers
  }

  static func canonicalBase64(_ text: String, bytes: Int) -> Bool {
    guard text.utf8.count == 4 * ((bytes + 2) / 3), let data = Data(base64Encoded: text),
          data.count == bytes, data.contains(where: { $0 != 0 }) else { return false }
    return data.base64EncodedString() == text
  }

  init?(_ args: [String: Any], host: [String: Any]) {
    guard host["CFBundleIdentifier"] as? String == Self.bundleID,
          let current = host["CFBundleShortVersionString"] as? String, let local = Self.stable(current),
          let currentBuild = host["CFBundleVersion"] as? String, let installed = UInt64(currentBuild),
          String(installed) == currentBuild, installed > 0,
          let version = args["version"] as? String, let target = Self.stable(version),
          local.lexicographicallyPrecedes(target),
          let build = args["build"] as? String, let next = UInt64(build), String(next) == build, next > installed,
          let lengthNumber = args["length"] as? NSNumber,
          ["i", "q", "l", "s"].contains(String(cString: lengthNumber.objCType)),
          let bytes = lengthNumber as? Int64, bytes > 0, bytes <= 2_147_483_648,
          let signature = args["edSignature"] as? String, Self.canonicalBase64(signature, bytes: 64) else { return nil }
    guard let tag = args["tag"] as? String, tag == version || tag == "v" + version,
          let digest = args["sha256"] as? String, digest.utf8.count == 64,
          digest.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }) else { return nil }
    let release = "https://github.com/tyro668/avora/releases/download/\(tag)"
    let archive = "\(release)/Avora-\(version)-macos-universal.zip"
    let feed = "https://raw.githubusercontent.com/tyro668/avora/update-metadata/sparkle/\(digest)/appcast.xml"
    guard args["url"] as? String == archive, args["feedURL"] as? String == feed else { return nil }
    self.version = version
    self.build = build
    length = UInt64(bytes)
    self.signature = signature
    self.archive = archive
    self.feed = feed
  }

  // 直接核对 Sparkle 实际解析的 enclosure，不能拿另一次请求或另一个 XML 节点代替。
  func matches(_ properties: [AnyHashable: Any]) -> Bool {
    guard properties["sparkle:deltas"] == nil, properties["sparkle:informationalUpdate"] == nil,
          properties["sparkle:channel"] == nil,
          properties["sparkle:version"] as? String == build,
          properties["sparkle:shortVersionString"] as? String == version,
          let file = properties["enclosure"] as? [String: String],
          // Sparkle 会优先采用旧式 enclosure 版本属性，而非 item 子元素；拒绝二义性。
          file["sparkle:version"] == nil, file["sparkle:shortVersionString"] == nil,
          file["url"] == archive, file["length"] == String(length),
          file["sparkle:edSignature"] == signature, file["sparkle:deltaFrom"] == nil,
          (file["sparkle:installationType"] ?? "application") == "application",
          file["type"] == "application/octet-stream" || file["type"] == "application/zip" else { return false }
    return true
  }
}
