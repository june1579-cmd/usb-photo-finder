import AVFoundation
import UIKit
import UniformTypeIdentifiers

/// 작은 사진. 여러 장이 이어진 묶음을 통째로 받아 두고 한 장씩 꺼낸다.
actor Tiles {
    static let shared = Tiles()
    private nonisolated(unsafe) let memory: NSCache<NSString, UIImage> = { let c = NSCache<NSString, UIImage>(); c.totalCostLimit = 280 << 20; return c }()
    private nonisolated(unsafe) let blank = NSCache<NSString, NSNull>() // 작은 사진을 만들 수 없는 파일
    private let dir = URL.cachesDirectory.appending(path: "tiles")
    private var asking: [String: Task<URL, Error>] = [:]

    private static func cost(_ i: UIImage) -> Int { Int(i.size.width * i.scale * i.size.height * i.scale) * 4 }

    // MARK: 드라이브의 파일. 작은 사진은 PC 가 만들어 준다

    private nonisolated func name(_ s: String, _ f: DriveFile) -> NSString { "\(s)|\(f.p)|\(f.n)|\(f.t)" as NSString }
    nonisolated func cached(_ s: String, _ f: DriveFile) -> UIImage? { memory.object(forKey: name(s, f)) }
    nonisolated func plain(_ s: String, _ f: DriveFile) -> Bool { blank.object(forKey: name(s, f)) != nil }

    nonisolated func image(_ store: Store, _ f: DriveFile) async -> UIImage? {
        let key = name(store.id, f)
        if let i = memory.object(forKey: key) { return i }
        let u = dir.appending(path: "d" + Signer.sha256(Data((key as String).utf8)).prefix(32) + ".jpg")
        var d = try? Data(contentsOf: u)
        if d == nil {
            do { d = try await store.call("GET", path: "/x/thumb", query: ["key": f.key], tries: 2).0 } catch Trouble.missing { blank.setObject(NSNull(), forKey: key); return nil } catch { return nil }
            try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            try? d?.write(to: u, options: .atomic)
        }
        guard let d, let i = UIImage(data: d) else { return nil }
        let ready = await i.byPreparingForDisplay() ?? i
        memory.setObject(ready, forKey: key, cost: Tiles.cost(ready))
        return ready
    }

    // MARK: 한 줄에 한두 장으로 크게 볼 때

    /// 원본을 받아 칸에 맞는 크기로 줄인다. 가까운 길로 이어져 있을 때만 부른다.
    nonisolated func sharp(_ store: Store, _ f: FileNote, _ side: CGFloat) async -> UIImage? {
        let key = "\(store.id)|\(f.k)|\(f.n)|\(Int(side))" as NSString
        if let i = memory.object(forKey: key) { return i }
        guard f.n < 60 << 20, let u = try? await Originals.shared.get(store, f), !Task.isCancelled, let i = await Originals.picture(u, side) else { return nil }
        memory.setObject(i, forKey: key, cost: Tiles.cost(i))
        return i
    }

    private nonisolated func name(_ s: String, _ n: TileNote) -> NSString { "\(s)|\(n.k)|\(n.a)" as NSString }
    nonisolated func cached(_ s: String, _ n: TileNote) -> UIImage? { memory.object(forKey: name(s, n)) }

    private func sheet(_ store: Store, _ k: String) async throws -> URL {
        let u = dir.appending(path: Signer.sha256(Data((store.id + "|" + k).utf8)).prefix(32) + ".bin")
        if FileManager.default.fileExists(atPath: u.path) { return u }
        if let t = asking[u.path] { return try await t.value }
        let t = Task { try await store.fetch(k, to: u); return u }
        asking[u.path] = t
        defer { asking[u.path] = nil }
        return try await t.value
    }

    func image(_ store: Store, _ n: TileNote) async -> UIImage? {
        if let i = cached(store.id, n) { return i }
        guard let u = try? await sheet(store, n.k), !Task.isCancelled else { return nil }
        let d = await Task.detached(priority: .userInitiated) { () -> Data? in
            guard let f = try? FileHandle(forReadingFrom: u) else { return nil }
            defer { try? f.close() }
            guard (try? f.seek(toOffset: UInt64(n.a))) != nil else { return nil }
            return try? f.read(upToCount: Int(n.n))
        }.value
        guard let d, let i = UIImage(data: d) else { return nil }
        let ready = await i.byPreparingForDisplay() ?? i
        memory.setObject(ready, forKey: name(store.id, n), cost: Tiles.cost(ready))
        return ready
    }
}

/// 크게 볼 때 받은 원본. 자리를 많이 차지하면 오래 안 본 것부터 치운다.
actor Originals {
    static let shared = Originals()
    private let dir = URL.cachesDirectory.appending(path: "originals")
    private var asking: [String: Task<URL, Error>] = [:]
    private static let most: Int64 = 1500 << 20

    private func place(_ store: Store, _ f: FileNote) -> URL { dir.appending(path: Signer.sha256(Data("\(store.id)|\(f.k)|\(f.n)|\(f.h ?? "")".utf8)).prefix(32) + Names.split(f.k).ext) }

    func get(_ store: Store, _ f: FileNote, moved: (@Sendable (Int64) -> Void)? = nil) async throws -> URL {
        var u = place(store, f)
        if FileManager.default.fileExists(atPath: u.path) {
            var v = URLResourceValues(); v.contentAccessDate = Date()
            try? u.setResourceValues(v)
            return u
        }
        if let t = asking[u.path] { return try await t.value }
        trim(f.n)
        let to = u, t = Task { try await store.fetch(f.k, to: to, moved: moved); return to }
        asking[u.path] = t
        defer { asking[u.path] = nil }
        return try await t.value
    }

    private func trim(_ coming: Int64) {
        let keys: Set<URLResourceKey> = [.fileSizeKey, .contentAccessDateKey]
        var all = ((try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: Array(keys))) ?? []).compactMap { u -> (URL, Int64, Date)? in
            guard let v = try? u.resourceValues(forKeys: keys) else { return nil }
            return (u, Int64(v.fileSize ?? 0), v.contentAccessDate ?? .distantPast)
        }
        var sum = all.reduce(coming) { $0 + $1.1 }
        all.sort { $0.2 < $1.2 }
        for (u, n, _) in all where sum > Originals.most { try? FileManager.default.removeItem(at: u); sum -= n }
    }

    func clear() { try? FileManager.default.removeItem(at: dir) }

    /// 공유하거나 저장할 때 쓸, 원래 이름을 붙인 파일
    func named(_ store: Store, _ f: FileNote, _ name: String, in folder: URL, moved: (@Sendable (Int64) -> Void)? = nil) async throws -> URL {
        let from = try await get(store, f, moved: moved)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        var taken = Set<String>()
        for n in (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? [] { taken.insert(n.lowercased()) }
        let to = folder.appending(path: Names.free(name, among: taken))
        try FileManager.default.copyItem(at: from, to: to)
        return to
    }

    /// 원본을 푸는 줄. HEIC 는 푸는 쪽이 다른 일손을 부려 놓고 기다린다. 앱의 다른 일들과 같은 자리에서 여러 장을 한꺼번에 풀면
    /// 기다리는 쪽이 자리를 다 차지해, 일손도 앱의 다른 일도 모두 멈춘다. 그래서 따로 두 장씩만 푼다.
    private static let bench: OperationQueue = { let q = OperationQueue(); q.maxConcurrentOperationCount = 2; q.qualityOfService = .userInitiated; return q }()
    private final class Flag: @unchecked Sendable {
        private let lock = NSLock()
        private var on = false
        var up: Bool { lock.lock(); defer { lock.unlock() }; return on }
        func raise() { lock.lock(); on = true; lock.unlock() }
    }

    /// 큰 화면에 맞는 크기로 읽는다. 아주 큰 사진도 메모리를 넘치게 쓰지 않는다. 차례를 기다리는 사이에 볼 일이 없어졌으면 풀지 않는다.
    static func picture(_ u: URL, _ most: CGFloat = 4096) async -> UIImage? {
        let gone = Flag()
        return await withTaskCancellationHandler {
            await withCheckedContinuation { c in
                bench.addOperation {
                    guard !gone.up else { return c.resume(returning: nil) }
                    let o: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true, kCGImageSourceThumbnailMaxPixelSize: most, kCGImageSourceShouldCacheImmediately: true]
                    c.resume(returning: CGImageSourceCreateWithURL(u as CFURL, nil).flatMap { CGImageSourceCreateThumbnailAtIndex($0, 0, o as CFDictionary) }.map { UIImage(cgImage: $0) })
                }
            }
        } onCancel: { gone.raise() }
    }
}

/// 동영상을 다 받지 않고 보면서 받는다. PC 의 인증서는 앱만 알아보므로 앱이 대신 받아 건넨다.
final class Movie: NSObject, AVAssetResourceLoaderDelegate, @unchecked Sendable {
    private let store: Store, note: FileNote
    private let lane = DispatchQueue(label: "movebox.movie")
    private var jobs: [ObjectIdentifier: Task<Void, Never>] = [:]

    private init(_ s: Store, _ n: FileNote) { store = s; note = n }

    static func item(_ store: Store, _ f: FileNote) async throws -> AVPlayerItem {
        let near = await store.route.near
        if !near { return AVPlayerItem(url: try await store.link("GET", f.k, expires: 6 * 3600).url!) } // 웹하드와 밖에서는 주소로 바로 튼다
        let m = Movie(store, f), a = AVURLAsset(url: URL(string: "movebox-media://x/\(Names.random(6))\(Names.split(f.k).ext)")!)
        a.resourceLoader.setDelegate(m, queue: m.lane)
        objc_setAssociatedObject(a, "movebox", m, .OBJC_ASSOCIATION_RETAIN)
        return AVPlayerItem(asset: a)
    }

    func resourceLoader(_ loader: AVAssetResourceLoader, shouldWaitForLoadingOfRequestedResource r: AVAssetResourceLoadingRequest) -> Bool {
        if let i = r.contentInformationRequest {
            i.contentType = UTType(filenameExtension: String(Names.split(note.k).ext.dropFirst()))?.identifier ?? UTType.quickTimeMovie.identifier
            i.contentLength = note.n
            i.isByteRangeAccessSupported = true
        }
        guard let d = r.dataRequest else { r.finishLoading(); return true }
        let start = d.currentOffset, end = d.requestsAllDataToEndOfResource ? note.n : min(note.n, d.requestedOffset + Int64(d.requestedLength)), k = ObjectIdentifier(r)
        let ask = r, want = d
        jobs[k] = Task { [self] in
            var at = start
            do {
                while at < end {
                    try Task.checkCancellation()
                    let data = try await store.read(note.k, at..<min(end, at + (2 << 20)))
                    if data.isEmpty { break }
                    lane.sync { if !ask.isCancelled { want.respond(with: data) } }
                    at += Int64(data.count)
                }
                lane.sync { if !ask.isFinished, !ask.isCancelled { ask.finishLoading() }; jobs[k] = nil }
            } catch { lane.sync { if !ask.isFinished, !ask.isCancelled { ask.finishLoading(with: error) }; jobs[k] = nil } }
        }
        return true
    }

    func resourceLoader(_ loader: AVAssetResourceLoader, didCancel r: AVAssetResourceLoadingRequest) { jobs.removeValue(forKey: ObjectIdentifier(r))?.cancel() }
}
