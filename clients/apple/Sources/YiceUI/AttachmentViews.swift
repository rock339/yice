import SwiftUI
import Foundation
import PhotosUI
import YiceDomain

/// v1 图片附件选择器：从系统相册选一张图，写入附件沙盒并挂到条目上。
/// 元数据随 `/api/v1/sync/*` 同步，文件经 `/api/v1/attachments` 上传/下载（服务端开发中）；当前仅本地沙盒。
public struct PhotoAttachmentPicker: View {
    public let entryID: String
    @ObservedObject public var model: AppModel
    @State private var selectedItem: PhotosPickerItem?
    @State private var isSaving = false
    @State private var errorText: String?

    public init(entryID: String, model: AppModel) {
        self.entryID = entryID
        self.model = model
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: DS.Space.s2) {
            PhotosPicker(selection: $selectedItem, matching: .images, photoLibrary: .shared()) {
                HStack(spacing: DS.Space.s2) {
                    Image(systemName: "photo.badge.plus")
                        .font(.system(size: 14, weight: .medium))
                    Text(isSaving ? "正在保存…" : "添加图片")
                        .font(DS.Font.bodyMedium)
                }
                .foregroundStyle(DS.ColorToken.accent)
                .padding(.horizontal, DS.Space.s3)
                .frame(minHeight: DS.Hit.min)
                .background(DS.ColorToken.accentSoft)
                .clipShape(RoundedRectangle(cornerRadius: DS.Radius.r2, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(isSaving)
            if let errorText {
                Text(errorText)
                    .font(DS.Font.caption)
                    .foregroundStyle(DS.ColorToken.danger)
            }
        }
        .onChange(of: selectedItem) { _, newItem in
            guard let newItem else { return }
            isSaving = true
            errorText = nil
            Task { @MainActor in
                do {
                    guard let data = try await newItem.loadTransferable(type: Data.self) else {
                        errorText = "无法读取所选图片"
                        isSaving = false
                        return
                    }
                    let mediaType = PhotoAttachmentPicker.detectMediaType(data)
                    let ext = mediaType == "image/png" ? "png" : (mediaType == "image/webp" ? "webp" : "jpg")
                    let filename = "photo-\(UUID().uuidString.prefix(8)).\(ext)"
                    _ = await model.attachImage(data: data, filename: filename, mediaType: mediaType, to: entryID)
                } catch {
                    errorText = error.localizedDescription
                }
                isSaving = false
                selectedItem = nil
            }
        }
    }

    static func detectMediaType(_ data: Data) -> String {
        let bytes = [UInt8](data.prefix(12))
        if bytes.count >= 3, bytes[0] == 0xFF, bytes[1] == 0xD8, bytes[2] == 0xFF {
            return "image/jpeg"
        }
        if bytes.count >= 8, bytes[0] == 0x89, bytes[1] == 0x50, bytes[2] == 0x4E, bytes[3] == 0x47 {
            return "image/png"
        }
        if bytes.count >= 12, bytes[0] == 0x52, bytes[1] == 0x49, bytes[2] == 0x46, bytes[3] == 0x46,
           bytes[8] == 0x57, bytes[9] == 0x45, bytes[10] == 0x42, bytes[11] == 0x50 {
            return "image/webp"
        }
        return "image/jpeg"
    }
}
