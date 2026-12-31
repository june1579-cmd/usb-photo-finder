import AVFoundation
import ImageIO
import Photos
import UIKit

/// PC 에서 온 파일을 아이폰에 넣는다. 사진과 동영상은 사진 앱에, 사진 앱이 받지 않는 것과 그 밖의 파일은 '파일' 앱의 무브박스 폴더에.
enum Put {
    struct Piece: Sendable { var name: String; var video: Bool; var at: Int64; var file: URL } // at 은 파일에 찍은 때가 적혀 있지 않을 때 쓴다

    /// '파일' 앱에서 보이는 폴더
    static var folder: URL { URL.documentsDirectory.appending(path: t("PC에서 받은 파일", "From my PC")) }

    /// 사진 앱에 넣는다. 사진과 움직이는 부분이 짝이면 라이브 포토로, 짝이 아니면 따로 넣는다. 사진 앱이 받지 않으면 오류를 던진다. each 는 하나를 넣을 때마다 부른다.
    @discardableResult static func photo(_ list: [Piece], each: @MainActor (PHAsset) -> Void = { _ in }) async throws -> [PHAsset] {
        if list.count == 2, let p = list.first(where: { !$0.video }), let v = list.first(where: \.video) {
            if let a = try? await add(p, with: v) { await each(a); return [a] }
        }
        var out: [PHAsset] = []
        for x in list { let a = try await add(x); await each(a); out.append(a) }
        return out
    }

    private static func add(_ x: Piece, with move: Piece? = nil) async throws -> PHAsset {
        final class Box: @unchecked Sendable { var id = "" }
        let box = Box(), when = await taken(x.file, video: x.video) ?? x.at
        try await PHPhotoLibrary.shared().performChanges {
            let r = PHAssetCreationRequest.forAsset(), o = PHAssetResourceCreationOptions()
            o.originalFilename = Names.plain(x.name)
            o.shouldMoveFile = move == nil // 자리를 두 배로 쓰지 않게 한다. 짝이 맞지 않으면 다시 써야 하므로 라이브 포토는 베낀다
            r.addResource(with: x.video ? .video : .photo, fileURL: x.file, options: o)
            if let move { r.addResource(with: .pairedVideo, fileURL: move.file, options: nil) }
            r.creationDate = Date(timeIntervalSince1970: Double(when) / 1000)
            box.id = r.placeholderForCreatedAsset?.localIdentifier ?? ""
        }
        guard let a = await Aside.photos.get({ PHAsset.fetchAssets(withLocalIdentifiers: [box.id], options: nil).firstObject }) else { throw CocoaError(.fileWriteUnknown) }
        return a
    }

    /// 파일에 적힌 찍은 때(밀리초). 없으면 nil.
    static func taken(_ u: URL, video: Bool) async -> Int64? {
        if video {
            guard let i = try? await AVURLAsset(url: u).load(.creationDate), let d = try? await i.load(.dateValue) else { return nil }
            return sane(d)
        }
        guard let s = CGImageSourceCreateWithURL(u as CFURL, nil), let p = CGImageSourceCopyPropertiesAtIndex(s, 0, nil) as? [CFString: Any], let e = p[kCGImagePropertyExifDictionary] as? [CFString: Any],
              let text = e[kCGImagePropertyExifDateTimeOriginal] as? String else { return nil }
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        if let z = e[kCGImagePropertyExifOffsetTimeOriginal] as? String, z.count >= 6 { f.dateFormat = "yyyy:MM:dd HH:mm:ssxxx"; if let d = f.date(from: text + z.prefix(6)) { return sane(d) } }
        f.dateFormat = "yyyy:MM:dd HH:mm:ss"
        return f.date(from: text).flatMap(sane)
    }

    /// 시계를 맞추지 않은 카메라가 적은 엉뚱한 때는 믿지 않는다.
    private static func sane(_ d: Date) -> Int64? { d.timeIntervalSince1970 > 315_532_800 && d.timeIntervalSinceNow < 86400 ? d.ms : nil }

    /// '파일' 앱에서 보이는 폴더에 넣는다. 같은 이름이 있으면 번호를 붙인다.
    @discardableResult static func file(_ u: URL, _ name: String, at: Int64) throws -> URL {
        let m = FileManager.default
        try m.createDirectory(at: folder, withIntermediateDirectories: true)
        let have = Set(((try? m.contentsOfDirectory(atPath: folder.path)) ?? []).map { $0.lowercased() })
        let to = folder.appending(path: Names.free(name.replacingOccurrences(of: "/", with: "／"), among: have))
        try m.moveItem(at: u, to: to)
        try? m.setAttributes([.modificationDate: Date(timeIntervalSince1970: Double(at) / 1000)], ofItemAtPath: to.path)
        return to
    }

    /// 아이폰의 남은 자리
    static var free: Int64 { (try? URL.documentsDirectory.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]))?.volumeAvailableCapacityForImportantUsage ?? .max }
}

/// PC 에서 이 아이폰으로 보낸 것을 받는다. 앱이 열려 있는 동안 저절로 받는다.
@MainActor @Observable
final class Inbox {
    struct Now: Equatable { var all: Int; var done = 0; var size: Int64; var got: Int64 = 0 }
    struct End: Equatable { var photos = 0; var files = 0; var odd = 0; var failed: [String: Int] = [:] } // odd: 사진 앱이 받지 않아 파일로 넣은 것
    struct Held: Equatable { var spot: String; var count: Int; var size: Int64 }

    private(set) var now: Now?
    private(set) var end: End?
    private(set) var held: Held?      // 셀룰러뿐이라 기다리는 것
    @ObservationIgnored private var job: Task<Void, Never>?
    @ObservationIgnored private unowned let model: Model
    @ObservationIgnored private var dir: URL { model.home.appending(path: "inbox") }

    init(_ m: Model) { model = m }

    var busy: Bool { now != nil }
    func close() { end = nil }

    /// 이 PC 에 받을 것이 있다.
    func open(_ s: Spot) {
        guard job == nil else { return }
        job = Task { await run(s); job = nil }
    }
    /// 이 PC 에 받을 것이 없다.
    func none(_ s: Spot) { if held?.spot == s.id { held = nil } }

    private func run(_ s: Spot) async {
        guard var list = try? await s.store.gifts(), !list.isEmpty else { held = nil; return }
        guard model.ready(s) else { held = Held(spot: s.id, count: list.count, size: list.reduce(0) { $0 + $1.s }); return }
        held = nil; end = nil
        try? FileManager.default.removeItem(at: dir)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        if list.contains(where: { $0.k != "file" }), model.photos == .notDetermined { await model.askPhotos() }
        var e = End(), n = Now(all: list.count, size: list.reduce(0) { $0 + $1.s })
        now = n
        let awake = UIApplication.shared.isIdleTimerDisabled, rest = Rest()
        UIApplication.shared.isIdleTimerDisabled = true
        defer {
            now = nil
            if e != End() { end = e }
            UIApplication.shared.isIdleTimerDisabled = awake
            rest.end()
            try? FileManager.default.removeItem(at: dir)
        }
        while !list.isEmpty {
            for set in Gift.sets(list) {
                guard model.ready(s) else { return } // 받는 사이에 Wi-Fi 가 끊기고 셀룰러만 남았다. 다음에 이어서 받는다
                let ids = set.map(\.i), key = s.id + "|got|", before = n.got
                do {
                    var why: String?
                    if !ids.allSatisfy({ model.book.note(key + $0) != nil }) { // 넣은 뒤에 알리지 못하고 끊겼던 것은 다시 넣지 않는다
                        why = try await take(set, s, &e) { more in Task { @MainActor in if var x = self.now { x.got = before + more; self.now = x } } }
                        if why == nil { for i in ids { model.book.note(key + i, "1") } } else { e.failed[why!, default: 0] += ids.count }
                    }
                    try await s.store.thank(done: why == nil ? ids : [], failed: why.map { w in Dictionary(uniqueKeysWithValues: ids.map { ($0, w) }) } ?? [:])
                    for i in ids { model.book.note(key + i, nil) }
                } catch Trouble.missing { // PC 에서 그만 보내기를 눌렀거나 파일이 없어졌다
                } catch { return }        // 끊겼다. 다음에 이어서 받는다
                n.done += set.count; n.got += set.reduce(0) { $0 + $1.s }
                now = n
            }
            let more = (try? await s.store.gifts()) ?? [] // 받는 사이에 더 보냈을 수 있다
            let known = Set(list.map(\.i))
            list = more.filter { !known.contains($0.i) }
            n.all += list.count; n.size += list.reduce(0) { $0 + $1.s }
        }
    }

    /// 한 벌을 받아 넣는다. 넣지 못했으면 까닭을 돌려준다.
    private func take(_ set: [Gift], _ s: Spot, _ e: inout End, moved: @escaping @Sendable (Int64) -> Void) async throws -> String? {
        let photo = set[0].k != "file"
        if photo, model.photos != .authorized, model.photos != .limited { return "denied" }
        guard Put.free > set.reduce(0, { $0 + $1.s }) + (150 << 20) else { return "full" }
        var list: [Put.Piece] = [], base: Int64 = 0
        for g in set {
            let u = dir.appending(path: g.i + Names.split(g.n).ext), from = base
            try await s.quiet.fetch(g.key, to: u) { moved(from + $0) }
            base += g.s
            list.append(.init(name: g.n, video: g.k == "video", at: g.t, file: u))
        }
        defer { for x in list { try? FileManager.default.removeItem(at: x.file) } }
        if photo {
            do {
                try await Put.photo(list) { model.gave($0, s) }
                e.photos += 1
                return nil
            } catch { e.odd += 1 } // 사진 앱이 받지 않는 형식이다
        }
        do { for x in list where FileManager.default.fileExists(atPath: x.file.path) { try Put.file(x.file, x.name, at: x.at); e.files += 1 } } catch { return "bad" }
        return nil
    }
}
