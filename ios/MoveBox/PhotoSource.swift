import Photos
import UIKit

/// 사진 앱의 보관함에서 사진을 꺼낸다.
final class PhotoSource: NSObject, Source, PHPhotoLibraryChangeObserver, @unchecked Sendable {
    var changed: (@Sendable () -> Void)?
    private var watching = false

    static var allowed: PHAuthorizationStatus { PHPhotoLibrary.authorizationStatus(for: .readWrite) }

    func watch() {
        guard !watching, PhotoSource.allowed == .authorized || PhotoSource.allowed == .limited else { return }
        watching = true
        Aside.lists.add { PHPhotoLibrary.shared().register(self) }
    }

    func photoLibraryDidChange(_ changeInstance: PHChange) { changed?() }

    private static func name(_ a: PHAsset) -> String { (a.value(forKey: "filename") as? String) ?? PHAssetResource.assetResources(for: a).first?.originalFilename ?? "IMG.HEIC" }

    static func make(_ a: PHAsset) -> Asset? {
        guard a.mediaType == .image || a.mediaType == .video else { return nil }
        let taken = a.creationDate ?? a.modificationDate ?? Date(timeIntervalSince1970: 0)
        return Asset(id: a.localIdentifier, mod: (a.modificationDate ?? taken).ms, taken: taken.ms, zone: 0, kind: a.mediaType == .video ? 1 : a.mediaSubtypes.contains(.photoLive) ? 2 : 0,
                     w: a.pixelWidth, h: a.pixelHeight, secs: a.duration, fav: a.isFavorite, name: name(a), burst: a.burstIdentifier)
    }

    /// 아이폰에 있는 사진과 동영상 전부. 요즘 것부터.
    func assets(hidden: Bool) -> [Asset] {
        let o = PHFetchOptions()
        o.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: false)]
        o.includeHiddenAssets = hidden
        o.includeAllBurstAssets = true
        let all = PHAsset.fetchAssets(with: o)
        var out: [Asset] = []
        out.reserveCapacity(all.count)
        all.enumerateObjects { a, _, _ in autoreleasepool { if let x = PhotoSource.make(a) { out.append(x) } } }
        return out
    }

    struct Group: Sendable { var id: String; var name: String; var assets: [String] }

    /// 사용자가 만든 앨범들
    func albums() -> [Group] {
        var out: [Group] = []
        PHAssetCollection.fetchAssetCollections(with: .album, subtype: .albumRegular, options: nil).enumerateObjects { c, _, _ in
            guard let name = c.localizedTitle, !name.isEmpty else { return }
            var ids: [String] = []
            PHAsset.fetchAssets(in: c, options: nil).enumerateObjects { a, _, _ in ids.append(a.localIdentifier) }
            out.append(Group(id: c.localIdentifier, name: name, assets: ids))
        }
        return out
    }

    private static func find(_ id: String) -> PHAsset? {
        let o = PHFetchOptions()
        o.includeHiddenAssets = true
        o.includeAllBurstAssets = true
        return PHAsset.fetchAssets(withLocalIdentifiers: [id], options: o).firstObject
    }

    private static func role(_ t: PHAssetResourceType) -> String? {
        switch t {
        case .photo: return "photo"
        case .video: return "video"
        case .pairedVideo: return "live"
        case .fullSizePhoto: return "edited"
        case .fullSizeVideo, .fullSizePairedVideo: return "editedvideo"
        case .alternatePhoto: return "raw"
        default: return nil
        }
    }

    private static func parts(_ a: PHAsset) -> [(String, PHAssetResource)] {
        var out: [(String, PHAssetResource)] = []
        for r in PHAssetResource.assetResources(for: a) { if let k = role(r.type), !out.contains(where: { $0.0 == k }) { out.append((k, r)) } }
        return out
    }

    func resources(_ a: Asset) async throws -> [Resource] {
        try await Aside.photos.ask {
            guard let p = PhotoSource.find(a.id) else { throw CocoaError(.fileNoSuchFile) }
            return PhotoSource.parts(p).map { Resource(role: $0.0, name: $0.1.originalFilename, size: ($0.1.value(forKey: "fileSize") as? NSNumber)?.int64Value ?? 0) }
        }
    }

    /// 한 번만 대답하게 한다.
    private final class Once: @unchecked Sendable {
        private let lock = NSLock()
        private var c: CheckedContinuation<Void, Error>?
        var id: PHAssetResourceDataRequestID = 0
        init(_ c: CheckedContinuation<Void, Error>) { self.c = c }
        var over: Bool { lock.lock(); defer { lock.unlock() }; return c == nil }
        func end(_ e: Error?) {
            lock.lock(); let c = c; self.c = nil; lock.unlock()
            if let e { c?.resume(throwing: e) } else { c?.resume() }
        }
    }

    func read(_ a: Asset, _ role: String, into take: @escaping @Sendable (Data) throws -> Void) async throws {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            let once = Once(c)
            Aside.photos.add {
                guard let p = PhotoSource.find(a.id), let r = PhotoSource.parts(p).first(where: { $0.0 == role })?.1 else { return once.end(CocoaError(.fileNoSuchFile)) }
                let o = PHAssetResourceRequestOptions()
                o.isNetworkAccessAllowed = true // iCloud 에만 있는 원본도 받아서 보관한다
                once.id = PHAssetResourceManager.default().requestData(for: r, options: o, dataReceivedHandler: { d in
                    if once.over { return }
                    do { try take(d) } catch { once.end(error); PHAssetResourceManager.default().cancelDataRequest(once.id) }
                }, completionHandler: { once.end($0) })
            }
        }
    }

    /// 목록에 보일 작은 사진. 짧은 쪽이 300픽셀쯤인 JPEG.
    func tile(_ a: Asset) async -> Data {
        let i = await withCheckedContinuation { (c: CheckedContinuation<UIImage?, Never>) in
            Aside.photos.add {
                guard let p = PhotoSource.find(a.id) else { return c.resume(returning: nil) }
                PhotoSource.look(p, 300) { c.resume(returning: $0) }
            }
        }
        return i?.jpegData(compressionQuality: 0.72) ?? Data()
    }

    private static func look(_ p: PHAsset, _ short: CGFloat, _ then: @escaping (UIImage?) -> Void) {
        let o = PHImageRequestOptions()
        o.deliveryMode = .highQualityFormat
        o.resizeMode = .exact
        o.isNetworkAccessAllowed = true
        let w = CGFloat(max(1, p.pixelWidth)), h = CGFloat(max(1, p.pixelHeight)), k = min(1, max(short / min(w, h), 40 / min(w, h)))
        let size = CGSize(width: min((w * k).rounded(.up), 1200), height: min((h * k).rounded(.up), 1200))
        final class Flag: @unchecked Sendable { var done = false }
        let f = Flag()
        PHImageManager.default().requestImage(for: p, targetSize: size, contentMode: .aspectFit, options: o) { i, _ in
            if f.done { return }
            f.done = true
            then(i.map(flat))
        }
    }

    /// 화면 배율이 끼어들지 않은 보통 그림으로 만든다.
    private static func flat(_ i: UIImage) -> UIImage {
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1; f.opaque = true
        let size = CGSize(width: i.size.width * i.scale, height: i.size.height * i.scale)
        return UIGraphicsImageRenderer(size: size, format: f).image { _ in i.draw(in: CGRect(origin: .zero, size: size)) }
    }

    /// 찍은 곳의 시차. 사진 앱이 적어 둔 것이 있으면 그것을, 없으면 아이폰의 시간대를 쓴다.
    func zone(_ a: Asset) async -> Int {
        if let z = await Aside.photos.get({ PhotoSource.find(a.id).flatMap(PhotoSource.written) }) { return z }
        return TimeZone.current.secondsFromGMT(for: Date(timeIntervalSince1970: Double(a.taken) / 1000))
    }

    static func written(_ p: PHAsset) -> Int? {
        let get = NSSelectorFromString("originalMetadataProperties"), zone = NSSelectorFromString("timeZoneOffset")
        guard p.responds(to: get), let m = p.value(forKey: "originalMetadataProperties") as? NSObject, m.responds(to: zone), let n = m.value(forKey: "timeZoneOffset") as? NSNumber, abs(n.intValue) <= 14 * 3600 else { return nil }
        return n.intValue
    }

    // MARK: 아이폰에 넣고 지우기

    /// 보관한 사진을 사진 앱에 넣는다. 라이브 포토는 움직이는 부분까지 함께 넣는다.
    static func insert(_ files: [(role: String, file: URL)], name: String, taken: Int64, fav: Bool) async throws -> PHAsset? {
        final class Box: @unchecked Sendable { var id = "" }
        let box = Box(), pick = { (r: String) in files.first { $0.role == r }?.file }
        try await PHPhotoLibrary.shared().performChanges {
            let r = PHAssetCreationRequest.forAsset()
            let o = PHAssetResourceCreationOptions()
            o.originalFilename = name
            if let f = pick("photo") ?? pick("raw") {
                r.addResource(with: .photo, fileURL: f, options: o)
                if let v = pick("live") { r.addResource(with: .pairedVideo, fileURL: v, options: nil) }
            } else if let f = pick("edited") {
                r.addResource(with: .photo, fileURL: f, options: o)
            } else if let f = pick("video") ?? pick("editedvideo") {
                r.addResource(with: .video, fileURL: f, options: o)
            }
            r.creationDate = Date(timeIntervalSince1970: Double(taken) / 1000)
            r.isFavorite = fav
            box.id = r.placeholderForCreatedAsset?.localIdentifier ?? ""
        }
        return await Aside.photos.get { find(box.id) }
    }

    /// 아이폰에서 지운다. iOS 가 한 번 더 묻고, 지운 것은 아이폰의 '최근 삭제된 항목'에 30일 동안 있다.
    static func remove(_ ids: [String]) async throws {
        let found = await Aside.lists.get {
            let o = PHFetchOptions()
            o.includeHiddenAssets = true
            o.includeAllBurstAssets = true
            return PHAsset.fetchAssets(withLocalIdentifiers: ids, options: o)
        }
        try await PHPhotoLibrary.shared().performChanges { PHAssetChangeRequest.deleteAssets(found) }
    }
}
