import Foundation

/// 图片附件的元数据。文件本体由 `YiceStore.AttachmentStore` 落在应用沙盒的附件目录。
/// 服务端上传/下载契约尚未在 v0.4 中落地，`remoteID` 仅预留。
public struct Attachment: Identifiable, Codable, Hashable, Sendable {
    public var id: String
    public var filename: String
    public var mediaType: String
    public var byteSize: Int
    /// 相对于附件目录的文件名，避免存绝对路径导致沙盒迁移失效。
    public var localFilename: String
    public var createdAt: Date
    /// 预留：聚合服务端附件 ID（尚未落地的接口，见 YiceSync 边界说明）。
    public var remoteID: String?

    public init(
        id: String = UUID().uuidString.lowercased(),
        filename: String,
        mediaType: String,
        byteSize: Int,
        localFilename: String,
        createdAt: Date = Date(),
        remoteID: String? = nil
    ) {
        self.id = id
        self.filename = filename
        self.mediaType = mediaType
        self.byteSize = byteSize
        self.localFilename = localFilename
        self.createdAt = createdAt
        self.remoteID = remoteID
    }

    public var isImage: Bool {
        mediaType.lowercased().hasPrefix("image/")
    }
}
