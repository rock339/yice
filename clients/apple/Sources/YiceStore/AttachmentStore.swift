import Foundation
import YiceDomain

public enum AttachmentStoreError: Error, LocalizedError, Equatable {
    case emptyData
    case notImage(String)
    case attachmentNotFound(String)
    case writeFailed(String)

    public var errorDescription: String? {
        switch self {
        case .emptyData: return "图片内容为空"
        case .notImage(let type): return "不支持的附件类型：\(type)"
        case .attachmentNotFound(let id): return "附件不存在：\(id)"
        case .writeFailed(let reason): return "附件保存失败：\(reason)"
        }
    }
}

/// 图片附件的本地仓储：文件与元数据索引分离，元数据写 `index.json`。
/// 远端同步（上传/下载 URL、压缩策略）在服务端契约落地后接入，当前只做本地闭环。
public actor AttachmentStore {
    private let directoryURL: URL
    private let indexURL: URL
    private var index: [String: Attachment] = [:]
    private var loaded = false
    private let maxBytes: Int

    public init(directoryURL: URL? = nil, maxBytes: Int = 20 * 1024 * 1024) {
        let base = directoryURL ?? AttachmentStore.defaultDirectoryURL()
        self.directoryURL = base
        self.indexURL = base.appendingPathComponent("index.json")
        self.maxBytes = maxBytes
    }

    public static func defaultDirectoryURL() -> URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory())
        return base.appendingPathComponent("Yice", isDirectory: true).appendingPathComponent("attachments", isDirectory: true)
    }

    /// 保存一张图片。同一内容不做去重（用户可能在多个条目引用同一选择结果）。
    @discardableResult
    public func save(data: Data, filename: String, mediaType: String) throws -> Attachment {
        loadIfNeeded()
        guard !data.isEmpty else { throw AttachmentStoreError.emptyData }
        let normalizedType = mediaType.lowercased()
        guard normalizedType.hasPrefix("image/"), data.count <= maxBytes else {
            throw AttachmentStoreError.notImage(mediaType)
        }
        let ext = AttachmentStore.fileExtension(for: normalizedType, filename: filename)
        let id = UUID().uuidString.lowercased()
        let localFilename = ext.isEmpty ? id : "\(id).\(ext)"
        let fileURL = directoryURL.appendingPathComponent(localFilename)
        do {
            try FileManager.default.createDirectory(at: directoryURL, withIntermediateDirectories: true)
            try data.write(to: fileURL, options: .atomic)
            Self.applyDataProtection(to: fileURL)
            Self.applyDataProtection(to: directoryURL)
        } catch {
            throw AttachmentStoreError.writeFailed(error.localizedDescription)
        }
        let attachment = Attachment(
            id: id,
            filename: filename,
            mediaType: normalizedType,
            byteSize: data.count,
            localFilename: localFilename
        )
        index[id] = attachment
        persistIndex()
        return attachment
    }

    public func all() -> [Attachment] {
        loadIfNeeded()
        return index.values.sorted { $0.createdAt > $1.createdAt }
    }

    public func attachment(id: String) -> Attachment? {
        loadIfNeeded()
        return index[id]
    }

    public func fileURL(for attachment: Attachment) -> URL {
        directoryURL.appendingPathComponent(attachment.localFilename)
    }

    public func data(for attachmentID: String) throws -> Data {
        loadIfNeeded()
        guard let attachment = index[attachmentID] else {
            throw AttachmentStoreError.attachmentNotFound(attachmentID)
        }
        let url = fileURL(for: attachment)
        guard FileManager.default.fileExists(atPath: url.path) else {
            throw AttachmentStoreError.attachmentNotFound(attachmentID)
        }
        return try Data(contentsOf: url)
    }

    public func delete(id: String) throws {
        loadIfNeeded()
        guard let attachment = index.removeValue(forKey: id) else {
            throw AttachmentStoreError.attachmentNotFound(id)
        }
        try? FileManager.default.removeItem(at: fileURL(for: attachment))
        persistIndex()
    }

    // MARK: - 私有

    private func loadIfNeeded() {
        guard !loaded else { return }
        loaded = true
        guard FileManager.default.fileExists(atPath: indexURL.path),
              let data = try? Data(contentsOf: indexURL),
              let list = try? JSONDecoder().decode([Attachment].self, from: data) else {
            return
        }
        index = Dictionary(uniqueKeysWithValues: list.map { ($0.id, $0) })
    }

    private func persistIndex() {
        do {
            try FileManager.default.createDirectory(at: directoryURL, withIntermediateDirectories: true)
            let data = try JSONEncoder().encode(Array(index.values))
            try data.write(to: indexURL, options: .atomic)
            Self.applyDataProtection(to: indexURL)
            Self.applyDataProtection(to: directoryURL)
        } catch {
            // 索引写失败不阻断 UI，下一次保存会重试。
        }
    }

    private static func applyDataProtection(to url: URL) {
        #if canImport(Darwin)
        try? FileManager.default.setAttributes(
            [.protectionKey: FileProtectionType.complete],
            ofItemAtPath: url.path
        )
        #endif
    }

    private static func fileExtension(for mediaType: String, filename: String) -> String {
        let fromName = (filename as NSString).pathExtension.lowercased()
        if !fromName.isEmpty { return fromName }
        switch mediaType {
        case "image/jpeg", "image/jpg": return "jpg"
        case "image/png": return "png"
        case "image/heic", "image/heif": return "heic"
        case "image/gif": return "gif"
        case "image/webp": return "webp"
        default: return "img"
        }
    }
}
