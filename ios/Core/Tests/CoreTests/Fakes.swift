import Foundation
import XCTest
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
@testable import Core

/// 화면도 아이폰도 없이 시험할 때 쓰는, 가장 단순한 실어 나르기.
final class PlainWire: Wire, @unchecked Sendable {
    let session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.httpMaximumConnectionsPerHost = 8
        return URLSession(configuration: c)
    }()
    func send(_ request: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) {
        try await withCheckedThrowingContinuation { c in
            var r = request
            r.httpBody = body
            session.dataTask(with: r) { d, h, e in
                if let e { c.resume(throwing: e) } else { c.resume(returning: (d ?? Data(), h as! HTTPURLResponse)) }
            }.resume()
        }
    }
    func save(_ request: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse {
        let (d, h) = try await send(request, body: nil)
        try d.write(to: file)
        moved?(Int64(d.count))
        return h
    }
    func load(_ request: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) {
        try await withCheckedThrowingContinuation { c in
            session.uploadTask(with: request, fromFile: file) { d, h, e in if let e { c.resume(throwing: e) } else { c.resume(returning: (d ?? Data(), h as! HTTPURLResponse)) } }.resume()
        }
    }
}

final class PlainCarrier: Carrier, @unchecked Sendable {
    let session = PlainWire().session
    let lock = NSLock()
    var live: Set<String> = []
    var count = 0
    var cut: ((String, Int) -> Bool)? // 참이면 끊긴 것처럼 한다
    var back: ((String) -> Bool)?     // 참이면 보내지 않고 돌려준다
    var late: ((String) -> Double)?   // 몇 초 늦게 보낼지
    weak var keeper: Keeper?
    func start(_ r: URLRequest, _ file: URL, _ ticket: String) {
        lock.lock(); live.insert(ticket); count += 1; let n = count; lock.unlock()
        if cut?(ticket, n) == true {
            lock.lock(); live.remove(ticket); lock.unlock()
            Task { await keeper?.landed(Landed(ticket: ticket, status: 0)) }
            return
        }
        if back?(ticket) == true {
            lock.lock(); live.remove(ticket); lock.unlock()
            Task { await keeper?.landed(Landed(ticket: ticket, status: -1)) }
            return
        }
        if let s = late?(ticket), s > 0 { Task { try? await Task.sleep(nanoseconds: UInt64(s * 1e9)); self.go(r, file, ticket) } } else { go(r, file, ticket) }
    }
    private func go(_ r: URLRequest, _ file: URL, _ ticket: String) {
        session.uploadTask(with: r, fromFile: file) { d, h, e in
            self.lock.lock(); self.live.remove(ticket); self.lock.unlock()
            let h = h as? HTTPURLResponse
            var heads: [String: String] = [:]
            for (k, v) in h?.allHeaderFields ?? [:] { heads["\(k)".lowercased()] = "\(v)" }
            let l = Landed(ticket: ticket, status: e == nil ? h?.statusCode ?? 0 : 0, headers: heads, body: d ?? Data())
            Task { await self.keeper?.landed(l) }
        }.resume()
    }
    func flying() async -> Set<String> { lock.withLock { live } }
}

/// 사진 앱 대신 쓰는 것. 파일의 내용은 메모리에 있다.
final class FakeSource: Source, @unchecked Sendable {
    var files: [String: [(role: String, name: String, data: Data)]] = [:]
    var tells = true // 크기를 미리 알려 주는지
    var broken: Set<String> = []
    func resources(_ a: Asset) async throws -> [Resource] { (files[a.id] ?? []).map { Resource(role: $0.role, name: $0.name, size: tells ? Int64($0.data.count) : 0) } }
    func read(_ a: Asset, _ role: String, into take: @escaping @Sendable (Data) throws -> Void) async throws {
        if broken.contains(a.id) { throw CocoaError(.fileReadCorruptFile) }
        let d = files[a.id]!.first { $0.role == role }!.data
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
            Thread.detachNewThread { // 사진 앱처럼 자기 줄에서 조금씩 준다
                do {
                    var i = 0
                    while i < d.count { let n = min(256 << 10, d.count - i); try take(d.subdata(in: i..<i + n)); i += n }
                    c.resume()
                } catch { c.resume(throwing: error) }
            }
        }
    }
    func tile(_ a: Asset) async -> Data { Data("tile:\(a.id)".utf8) }
    func zone(_ a: Asset) async -> Int { a.zone }

    static func noise(_ n: Int, _ seed: UInt64) -> Data {
        var x = seed &* 0x9E3779B97F4A7C15 | 1
        var d = Data(count: n)
        d.withUnsafeMutableBytes { p in for i in 0..<n { x ^= x << 13; x ^= x >> 7; x ^= x << 17; p[i] = UInt8(truncatingIfNeeded: x) } }
        return d
    }

    /// 사진 n 장. 셋째마다 라이브 포토, 다섯째마다 편집한 사진.
    func fill(_ n: Int, from first: Int = 1, size: Int = 90_000) -> [Asset] {
        (first..<first + n).map { i in
            let id = "ASSET-\(i)/L0/001", name = "IMG_\(String(10000 + i).dropFirst())", live = i % 3 == 0
            var f = [(role: "photo", name: name + ".HEIC", data: FakeSource.noise(size + i, UInt64(i)))]
            if live { f.append((role: "live", name: name + ".MOV", data: FakeSource.noise(size * 2, UInt64(i + 5000)))) }
            if i % 5 == 0 { f.append((role: "edited", name: "FullSizeRender.heic", data: FakeSource.noise(size / 2, UInt64(i + 9000)))) }
            files[id] = f
            return Asset(id: id, mod: 1, taken: 1_798_543_800_000 - Int64(i) * 86_400_000, zone: 9 * 3600, kind: live ? 2 : 0, w: 4032, h: 3024, secs: 0, fav: i % 7 == 0, name: name + ".HEIC")
        }
    }
}

extension NSLock {
    func withLock<T>(_ f: () -> T) -> T { lock(); defer { unlock() }; return f() }
}

struct Rig {
    var library: Library, keeper: Keeper, carrier: PlainCarrier, source: FakeSource, box: URL
    init(_ place: Place, source: FakeSource, base: Base? = nil, device: String = "device01", most: Int64 = 1 << 20, budget: Int64 = 8 << 20, box: URL? = nil) throws {
        let store = Store(place, wire: PlainWire(), device: device, model: "iPhone14,2")
        library = Library(store, try Book(base ?? Base(":memory:")))
        self.source = source
        carrier = PlainCarrier()
        self.box = box ?? FileManager.default.temporaryDirectory.appendingPathComponent("box-" + Names.random(6))
        keeper = Keeper(library, source: source, carrier: carrier, budget: Budget(budget), box: self.box, korean: true, owner: "아이폰", most: most)
        carrier.keeper = keeper
    }
}

enum Servers {
    private actor Held {
        var mine: Place?, spent: Set<String> = []
        func used(_ key: String) -> Bool { spent.contains(key) }
        func use(_ key: String) { spent.insert(key) }
        func get() async throws -> Place {
            if let mine { return mine }
            let p = try await Servers.qr().joined(wire: PlainWire(), device: "시험", model: "iPhone14,2", patience: 3)
            mine = p
            return p
        }
    }
    private static let held = Held()

    /// QR 은 한 번만 쓸 수 있다. 처음 한 번 연결해 받은 열쇠를 모든 시험이 함께 쓴다.
    static func pc() async throws -> Place { try await held.get() }

    /// 아직 쓰지 않은 QR. 쓰고 나면 서버가 새것을 파일에 적어 둔다.
    static func qr() async throws -> Place {
        for _ in 0..<60 {
            guard let f = ProcessInfo.processInfo.environment["MB_LINK"], let t = try? String(contentsOfFile: f, encoding: .utf8), var p = Place.read(link: t) else { throw XCTSkip("PC 서버가 없음") }
            if await !held.used(p.key) {
                await held.use(p.key)
                p.at = [ProcessInfo.processInfo.environment["MB_PLAIN"] ?? "http://127.0.0.1:9001"]
                return p
            }
            try await Task.sleep(nanoseconds: 50_000_000)
        }
        throw URLError(.timedOut)
    }
    static func s3() throws -> Place {
        guard let a = ProcessInfo.processInfo.environment["MB_S3"] else { throw XCTSkip("다른 S3 서버가 없음") }
        return Place.s3(name: "다른 저장소", address: a, bucket: "movebox", region: "us-east-1", folder: "t" + Names.random(4), key: "TESTKEY", secret: "TESTSECRET")!
    }
}
