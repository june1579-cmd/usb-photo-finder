import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

/// 보관할 곳이 들어주지 않은 까닭.
enum Trouble: Error, Equatable, Sendable {
    case away                // 부를 수 없다: PC 가 꺼졌거나 다른 네트워크이거나 인터넷이 끊겼다
    case local               // 아이폰의 설정에서 '로컬 네트워크'가 꺼져 있다
    case unplugged           // PC 는 켜져 있는데 드라이브가 빠졌다
    case busy                // PC 가 케이블로 옮기는 중이라 기다려야 한다
    case denied              // 열쇠가 맞지 않는다
    case full                // 자리가 없다
    case missing             // 그런 파일이 없다
    case present             // 같은 이름이 이미 있다
    case open                // 웹하드가 누구에게나 열려 있다
    case odd(Int, String)    // 그 밖의 대답

    var again: Bool { // 잠시 뒤에 다시 해 볼 만한지
        switch self {
        case .away, .local, .unplugged, .busy: return true
        case .odd(let code, _): return code >= 500 || code == 429
        default: return false
        }
    }

    /// 바로 다시 불러도 소용없는 것. PC 쪽이 달라질 때까지 기다린다.
    var waits: Bool { self == .unplugged || self == .busy }
}

/// 요청을 실어 나르는 것. 아이폰에서는 PC 의 인증서를 지문으로 확인하는 것을 쓴다.
protocol Wire: Sendable {
    func send(_ request: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse)
    func save(_ request: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse
    func load(_ request: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse)
}

/// 파일이나 폴더 하나.
struct Item: Identifiable, Hashable, Sendable {
    var key: String
    var size: Int64 = 0
    var at = Date(timeIntervalSince1970: 0)
    var id: String { key }
    var isFolder: Bool { key.hasSuffix("/") }
    var name: String { String(key.split(separator: "/").last ?? "") }
}

/// PC 가 알려 주는 것들.
struct PCInfo: Codable, Equatable, Sendable {
    struct Backup: Codable, Equatable, Sendable {
        var state = "none"       // none, waiting, running, done, failed
        var problem: String?
        var done: Double?
        var files: Int?
        var bytes: Int64?
        var last: Int64?
        var size: Int64?
        var encrypted: Bool?
    }
    /// 이 PC 가 아이폰 앱의 사용 허가를 언제까지로 해 두었는지. 허가만 새로 넣으면 앱은 스스로 알 수 없다.
    struct Signed: Codable, Equatable, Sendable {
        var app: String          // 앱의 번호. 제 번호와 같을 때만 믿는다
        var until: Double
        var auto: Bool?          // PC 가 때가 되면 알아서 연장한다
    }
    var name: String
    var version: String?
    var id: String
    var total: Int64
    var free: Int64
    var outside: String?
    var at: [String]?
    var indexed: Int?
    var waiting: Int?
    var backup: Backup?
    var moving: Bool?        // PC 가 케이블로 이 폴더에 옮기는 중
    var signed: Signed?
}

/// 앱이 열려 있는 동안 몇 초마다 PC 에 묻는 짧은 소식.
struct PCNews: Codable, Equatable, Sendable {
    var inbox: Int           // 이 아이폰으로 보낼 것
    var moving: Bool
    var indexed: Int
    var waiting: Int
    var away: Bool
    var signed: PCInfo.Signed?
}

/// 어느 길로 부를지 고른다. PC 는 케이블, 같은 Wi-Fi 의 자리 여럿, 밖에서 여는 주소 하나가 있다. 케이블이 꽂혀 있으면 케이블을, 아니면 가까운 길을 먼저 쓴다.
actor Route {
    enum Way: Sendable { case cable, near, far }

    private(set) var place: Place
    private let wire: Wire
    private var found: URL?
    private let cable: (@Sendable () -> URL?)?          // 케이블로 이어져 있으면 그리로 나가는 문. 케이블이 빠지면 nil
    private var door: URL?                              // 지금 쓰는 케이블의 문
    private var wrong: (door: URL, until: Date)?        // 케이블 너머가 이 PC 가 아니었다. 한동안 두드리지 않는다
    private var knocking: Task<Bool, Never>?
    private var finding: Task<URL, Error>?
    private var shut = false     // iOS 가 같은 Wi-Fi 로 나가지 못하게 막았다
    private var scanned = Date.distantPast // 이웃 자리를 마지막으로 훑은 때
    private let neighbors: (@Sendable (Int) async -> [String])? // 같은 Wi-Fi 에 있을 법한 자리들
    private let changed: (@Sendable (Place) -> Void)?

    init(_ place: Place, wire: Wire, neighbors: (@Sendable (Int) async -> [String])? = nil, cable: (@Sendable () -> URL?)? = nil, changed: (@Sendable (Place) -> Void)? = nil) {
        self.place = place; self.wire = wire; self.neighbors = neighbors; self.cable = cable; self.changed = changed
    }

    static func url(_ at: String) -> URL? { URL(string: at.contains("://") ? at : "https://" + at) }

    func base() async throws -> URL {
        if let d = await wired() { return d }
        if let found { return found }
        if !place.isPC {
            guard let u = place.at.first.flatMap(Route.url) else { throw Trouble.away }
            found = u
            return u
        }
        if let finding { return try await finding.value }
        let t = Task { try await search() }
        finding = t
        defer { finding = nil }
        let u = try await t.value
        if let door, found == door { return door } // 찾는 사이에 케이블이 꽂혔다
        found = u
        return u
    }

    /// 케이블이 꽂혀 있고 그 너머가 이 PC 이면 그 문을 돌려준다. 케이블이 빠졌으면 다른 길을 찾게 한다.
    private func wired() async -> URL? {
        guard place.isPC, let cable else { return nil }
        guard let d = cable() else {
            if let door, found == door { found = nil }
            door = nil
            return nil
        }
        if let door, door == d, found == d { return d }
        if let wrong, wrong.door == d, wrong.until > Date() { return nil }
        let k = knocking ?? Task { await self.hello(d.absoluteString, 3) != nil }
        knocking = k
        let mine = await k.value
        knocking = nil
        guard cable() == d else { return nil }
        if !mine { wrong = (d, Date().addingTimeInterval(45)); return nil }
        door = d; found = d
        return d
    }

    /// 지금 부르는 길. 아직 찾지 못했으면 nil.
    var way: Way? {
        guard place.isPC, let found else { return nil }
        return found == door ? .cable : found.absoluteString == place.outside ? .far : .near
    }
    var near: Bool { way == .cable || way == .near } // 케이블이나 같은 Wi-Fi 로 부르고 있는지

    func lost() { if place.isPC { found = nil } }

    /// 붙어 있던 자리가 아직 대답하는지 짧게 본다. 꺼진 PC 를 오래 기다리지 않게 한다.
    func still() async -> Bool {
        if let door, found == door, cable?() != door { found = nil; self.door = nil; return false } // 케이블이 빠졌다
        guard place.isPC, let f = found else { return true }
        if await hello(f.absoluteString, 4) != nil { return true }
        if found == f { found = nil }
        return false
    }

    /// PC 가 알려 준 새 자리를 적어 둔다.
    func learn(at: [String], outside: String) {
        var p = place
        if !at.isEmpty { p.at = at }
        p.outside = outside
        if p != place { place = p; changed?(p) }
    }

    private func hello(_ at: String, _ seconds: Double) async -> URL? {
        guard let base = Route.url(at), let u = URL(string: base.absoluteString + "/hello") else { return nil }
        var r = URLRequest(url: u)
        r.timeoutInterval = seconds
        r.cachePolicy = .reloadIgnoringLocalCacheData
        do {
            let (d, h) = try await wire.send(r, body: nil)
            return h.statusCode == 200 && String(decoding: d, as: UTF8.self) == place.id ? base : nil
        } catch Trouble.local { shut = true } catch {}
        return nil
    }

    private func search() async throws -> URL {
        let at = place.at, outside = place.outside
        shut = false
        let first = await withTaskGroup(of: URL?.self) { g -> URL? in
            for a in at { g.addTask { await self.hello(a, 4) } }
            if !outside.isEmpty {
                g.addTask {
                    try? await Task.sleep(nanoseconds: at.isEmpty ? 0 : 1_200_000_000) // 가까운 길이 있으면 그쪽을 기다린다
                    return Task.isCancelled ? nil : await self.hello(outside, 12)
                }
            }
            for await u in g where u != nil { g.cancelAll(); return u }
            return nil
        }
        if let first { return first }
        if shut { throw Trouble.local }
        if let neighbors, Date().timeIntervalSince(scanned) > 60, let port = at.first.flatMap(Route.url)?.port { // 공유기가 PC 의 번호를 바꿨을 수 있다
            scanned = Date()
            let list = await neighbors(port)
            var i = 0
            while i < list.count {
                let group = Array(list[i..<min(i + 64, list.count)])
                i += 64
                let hit = await withTaskGroup(of: (String, URL)?.self) { g -> (String, URL)? in
                    for a in group { g.addTask { await self.hello(a, 1.5).map { (a, $0) } } }
                    for await u in g where u != nil { g.cancelAll(); return u }
                    return nil
                }
                if let hit {
                    learn(at: [hit.0] + at.filter { $0 != hit.0 }.prefix(3), outside: outside)
                    return hit.1
                }
            }
        }
        throw Trouble.away
    }
}

/// 보관할 곳과 이야기한다. PC 와도 웹하드와도 S3 방식 하나로 말한다.
final class Store: @unchecked Sendable {
    let id: String
    let route: Route
    let wire: Wire
    let device: String           // 앱이 스스로 정한 번호
    let model: String            // 아이폰의 모델
    private let signer: Signer
    private let place: Place
    private let cellular: @Sendable () -> Bool // 셀룰러 데이터를 써도 되는지
    private let lock = NSLock()
    private var skew: TimeInterval = 0 // 서버 시계와의 차이

    init(_ place: Place, wire: Wire, device: String, model: String, neighbors: (@Sendable (Int) async -> [String])? = nil, cable: (@Sendable () -> URL?)? = nil, changed: (@Sendable (Place) -> Void)? = nil) {
        id = place.id
        self.place = place; self.wire = wire; self.device = device; self.model = model
        cellular = { true }
        signer = Signer(id: place.key, secret: place.secret, region: place.region)
        route = Route(place, wire: wire, neighbors: neighbors, cable: cable, changed: changed)
    }

    private init(_ s: Store, _ cellular: @escaping @Sendable () -> Bool) {
        id = s.id; route = s.route; wire = s.wire; device = s.device; model = s.model; signer = s.signer; place = s.place; skew = s.skew
        self.cellular = cellular
    }

    /// 저절로 하는 일에 쓰는 같은 곳. 셀룰러 데이터를 써도 되는지 그때그때 물어, 안 되면 Wi-Fi 나 케이블로만 부른다.
    func automatic(_ cellular: @escaping @Sendable () -> Bool) -> Store { Store(self, cellular) }

    var isPC: Bool { place.isPC }

    private var now: Date { lock.lock(); defer { lock.unlock() }; return Date().addingTimeInterval(skew) }

    private func path(_ key: String) -> String { "/" + place.bucket + (key.isEmpty && place.folder.isEmpty ? "" : "/" + place.folder + key) }

    // MARK: 말하기

    /// 요청 하나를 보내고 대답을 받는다. 끊기면 다시 부르고, 시계가 다르면 맞춘다.
    @discardableResult
    func call(_ method: String, path: String, query: [String: String] = [:], headers: [String: String] = [:], body: Data? = nil, tries: Int = 3, seconds: Double = 60) async throws -> (Data, HTTPURLResponse) {
        var wait: UInt64 = 400_000_000
        var fixed = false
        var turn = 0
        while true {
            turn += 1
            do {
                let base: URL, began = Date()
                do { base = try await route.base() } catch { if Date().timeIntervalSince(began) > 3 { turn = tries }; throw error } // 한참 찾아도 없으면 다시 찾아도 없다
                var r = signer.request(method, base, path, query: query, headers: headers, payload: Signer.sha256(body ?? Data()), now: now)
                r.timeoutInterval = seconds
                r.cachePolicy = .reloadIgnoringLocalCacheData
                named(&r)
                let (data, h) = try await reach { try await self.wire.send(r, body: body) }
                if (200..<300).contains(h.statusCode) { return (data, h) }
                if skewed(data, h), !fixed { fixed = true; continue }
                throw Store.trouble(h.statusCode, data, pc: isPC)
            } catch let t as Trouble where t.again && !t.waits && turn < tries {
                try await Task.sleep(nanoseconds: wait)
                wait *= 3
            }
        }
    }

    /// 연결이 되지 않은 것을 한 가지 말로 바꾼다.
    private func reach<T>(_ f: () async throws -> T) async throws -> T {
        do { return try await f() } catch let t as Trouble { throw t } catch {
            if Task.isCancelled || error is CancellationError || (error as? URLError)?.code == .cancelled { throw CancellationError() }
            await route.lost()
            throw (error as? Trouble) ?? Trouble.away
        }
    }

    private func named(_ r: inout URLRequest) {
        r.allowsCellularAccess = cellular()
        guard isPC else { return }
        r.setValue(device, forHTTPHeaderField: "X-Movebox-Device")
        r.setValue(Signer.escape(model, slash: true), forHTTPHeaderField: "X-Movebox-Name")
    }

    private func skewed(_ data: Data, _ h: HTTPURLResponse) -> Bool {
        guard h.statusCode == 403, String(decoding: data.prefix(2000), as: UTF8.self).contains("RequestTimeTooSkewed"), let d = h.value(forHTTPHeaderField: "Date"), let at = Store.date(d) else { return false }
        lock.lock(); skew = at.timeIntervalSinceNow; lock.unlock()
        return true
    }

    static func date(_ s: String) -> Date? {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX"); f.timeZone = TimeZone(secondsFromGMT: 0)
        f.dateFormat = "EEE, dd MMM yyyy HH:mm:ss zzz"
        return f.date(from: s)
    }

    static func trouble(_ status: Int, _ body: Data, pc: Bool) -> Trouble {
        let x = XML.read(body), code = x?["Code"] ?? "", text = x?["Message"] ?? ""
        switch (status, code) {
        case (_, "QuotaExceeded"), (507, _), (413, _): return .full
        case (412, _), (409, "ConditionalRequestConflict"): return .present
        case (404, _): return .missing
        case (401, _), (403, _): return code.contains("Quota") || text.lowercased().contains("storage limit") ? .full : .denied
        case (503, "SlowDown") where pc: return .busy
        case (503, _) where pc: return .unplugged
        default: return .odd(status, code.isEmpty ? text : code)
        }
    }

    // MARK: 파일

    func list(_ prefix: String, folders: Bool = false, after: String = "", token: String = "", most: Int = 1000) async throws -> (items: [Item], next: String?) {
        var q = ["list-type": "2", "prefix": place.folder + prefix, "max-keys": String(most)]
        if folders { q["delimiter"] = "/" }
        if !after.isEmpty { q["start-after"] = place.folder + after }
        if !token.isEmpty { q["continuation-token"] = token }
        let (data, _) = try await call("GET", path: "/" + place.bucket, query: q)
        guard let x = XML.read(data), x.name == "ListBucketResult" else { throw Trouble.odd(200, "ListBucketResult") }
        let cut = place.folder.count
        var out = x.all("CommonPrefixes").compactMap { $0["Prefix"] }.map { Item(key: String($0.dropFirst(cut))) }
        for c in x.all("Contents") {
            guard let k = c["Key"] else { continue }
            out.append(Item(key: String(k.dropFirst(cut)), size: Int64(c["Size"] ?? "") ?? 0, at: Store.moment(c["LastModified"] ?? "")))
        }
        let next = x["IsTruncated"] == "true" ? x["NextContinuationToken"] : nil
        return (out, next?.isEmpty == true ? nil : next)
    }

    func all(_ prefix: String, folders: Bool = false) async throws -> [Item] {
        var out: [Item] = [], token = ""
        repeat {
            let (some, next) = try await list(prefix, folders: folders, token: token)
            out += some
            token = next ?? ""
        } while !token.isEmpty
        return out
    }

    /// 2026-12-29T11:30:00.000Z 모양을 읽는다.
    static func moment(_ s: String) -> Date {
        let n = s.split(whereSeparator: { !$0.isNumber }).prefix(7).compactMap { Int($0) }
        guard n.count >= 6 else { return Date(timeIntervalSince1970: 0) }
        var c = DateComponents()
        (c.year, c.month, c.day, c.hour, c.minute, c.second) = (n[0], n[1], n[2], n[3], n[4], n[5])
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(secondsFromGMT: 0)!
        return cal.date(from: c) ?? Date(timeIntervalSince1970: 0)
    }

    /// 파일의 크기. 없으면 nil.
    func size(_ key: String) async throws -> Int64? {
        var turn = 0
        while true {
            turn += 1
            do {
                var r = try await link("HEAD", key)
                r.timeoutInterval = 60
                r.cachePolicy = .reloadIgnoringLocalCacheData
                let (d, h) = try await reach { try await self.wire.send(r, body: nil) }
                if (200..<300).contains(h.statusCode) { return Int64(h.value(forHTTPHeaderField: "Content-Length") ?? "") ?? h.expectedContentLength }
                if h.statusCode == 404 { return nil }
                if h.statusCode == 403, turn == 1 { _ = try await list("", most: 1); continue } // HEAD 의 답에는 까닭이 없다. 시계가 달랐던 것이면 여기서 맞춰진다
                throw Store.trouble(h.statusCode, d, pc: isPC)
            } catch let t as Trouble where t.again && !t.waits && turn < 3 { try await Task.sleep(nanoseconds: 400_000_000 * UInt64(turn)) }
        }
    }

    /// 서명을 주소에 붙인 요청. 웹하드는 다른 서버로 넘기기도 하므로 머리글에 적지 않는다. 앱이 잠든 사이의 올리기도 이것을 쓴다.
    func link(_ method: String, _ key: String, query: [String: String] = [:], headers: [String: String] = [:], expires: Int = 3600) async throws -> URLRequest {
        let base = try await route.base()
        var r = URLRequest(url: signer.presign(method, base, path(key), query: query, expires: expires, now: now.addingTimeInterval(-60)))
        r.httpMethod = method
        if method != "PUT" { r.setValue("identity", forHTTPHeaderField: "Accept-Encoding") } // 줄여서 보내면 크기와 자리가 어긋난다
        for (k, v) in headers { r.setValue(v, forHTTPHeaderField: k) }
        named(&r)
        return r
    }

    func read(_ key: String, _ range: Range<Int64>? = nil) async throws -> Data {
        var turn = 0
        while true {
            turn += 1
            do {
                var h: [String: String] = [:]
                if let range { h["Range"] = "bytes=\(range.lowerBound)-\(range.upperBound - 1)" }
                var r = try await link("GET", key, headers: h)
                r.timeoutInterval = 60
                r.cachePolicy = .reloadIgnoringLocalCacheData
                let (data, res) = try await reach { try await self.wire.send(r, body: nil) }
                if skewed(data, res), turn < 3 { continue }
                guard (200..<300).contains(res.statusCode) else { throw Store.trouble(res.statusCode, data, pc: isPC) }
                if let range, res.statusCode == 200, data.count > range.upperBound - range.lowerBound { // 범위를 무시한 서버
                    return data.subdata(in: Int(range.lowerBound)..<min(Int(range.upperBound), data.count))
                }
                return data
            } catch let t as Trouble where t.again && !t.waits && turn < 3 {
                try await Task.sleep(nanoseconds: 500_000_000 * UInt64(turn))
            }
        }
    }

    /// 파일 하나를 아이폰에 내려받는다.
    func fetch(_ key: String, to file: URL, moved: (@Sendable (Int64) -> Void)? = nil) async throws {
        var turn = 0
        while true {
            turn += 1
            do {
                var r = try await link("GET", key)
                r.timeoutInterval = 60
                r.cachePolicy = .reloadIgnoringLocalCacheData
                let res = try await reach { try await self.wire.save(r, to: file, moved: moved) }
                guard (200..<300).contains(res.statusCode) else {
                    let data = (try? Data(contentsOf: file)) ?? Data()
                    try? FileManager.default.removeItem(at: file)
                    if skewed(data, res), turn < 3 { continue }
                    throw Store.trouble(res.statusCode, data, pc: isPC)
                }
                return
            } catch let t as Trouble where t.again && !t.waits && turn < 3 {
                try await Task.sleep(nanoseconds: 700_000_000 * UInt64(turn))
            }
        }
    }

    func write(_ key: String, _ data: Data, type: String = "application/octet-stream", fresh: Bool = false) async throws {
        var h = ["Content-Type": type]
        if fresh { h["If-None-Match"] = "*" }
        try await call("PUT", path: path(key), headers: h, body: data)
    }

    /// 파일 하나를 올린다. 크면 나누어 올리고, 끊긴 조각만 다시 보낸다. 파일 보관함에서 쓴다.
    func send(_ file: URL, to key: String, piece: Int64 = 64 << 20, moved: (@Sendable (Int64) -> Void)? = nil) async throws {
        let size = Int64((try file.resourceValues(forKeys: [.fileSizeKey])).fileSize ?? 0)
        let time = (try? file.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate
        var h = ["Content-Type": Names.type(key)]
        if isPC, let time { h["X-Movebox-Time"] = String(time.ms) }
        func put(_ f: URL, _ query: [String: String], _ headers: [String: String], _ base: Int64) async throws -> String {
            var turn = 0
            while true {
                turn += 1
                do {
                    var r = try await link("PUT", key, query: query, headers: headers, expires: 86400)
                    r.timeoutInterval = 120
                    let (d, res) = try await reach { try await self.wire.load(r, from: f) { moved?(base + $0) } }
                    if skewed(d, res), turn < 3 { continue }
                    guard (200..<300).contains(res.statusCode) else { throw Store.trouble(res.statusCode, d, pc: isPC) }
                    return res.value(forHTTPHeaderField: "ETag") ?? "-"
                } catch let t as Trouble where t.again && !t.waits && turn < 4 { try await Task.sleep(nanoseconds: 1_000_000_000 * UInt64(turn)) }
            }
        }
        if size <= piece { _ = try await put(file, [:], h, 0); return }
        if isPC { h["X-Movebox-Piece"] = String(piece) }
        let id = try await begin(key, headers: h), from = try FileHandle(forReadingFrom: file)
        defer { try? from.close() }
        let temp = FileManager.default.temporaryDirectory.appendingPathComponent(Names.random(8))
        defer { try? FileManager.default.removeItem(at: temp) }
        do {
            var tags: [String] = [], at: Int64 = 0
            while at < size {
                try Task.checkCancellation()
                guard FileManager.default.createFile(atPath: temp.path, contents: nil) else { throw CocoaError(.fileWriteUnknown) }
                let out = try FileHandle(forWritingTo: temp)
                var n: Int64 = 0
                while n < piece, let d = try from.read(upToCount: Int(min(piece - n, 4 << 20))), !d.isEmpty { try out.write(contentsOf: d); n += Int64(d.count) }
                try out.close()
                if n == 0 { break }
                tags.append(try await put(temp, ["partNumber": String(tags.count + 1), "uploadId": id], [:], at))
                at += n
            }
            try await finish(key, id, tags: tags)
        } catch { await abandon(key, id); throw error }
    }

    func remove(_ keys: [String]) async throws {
        var left = keys[...]
        while !left.isEmpty {
            let some = left.prefix(500)
            left = left.dropFirst(some.count)
            if some.count == 1 || !isPC { // 웹하드마다 여럿 지우기가 조금씩 달라, 어디서나 되는 하나씩 지우기를 함께 보낸다
                try await withThrowingTaskGroup(of: Void.self) { g in
                    var it = some.makeIterator()
                    for _ in 0..<6 { if let k = it.next() { g.addTask { try await self.removeOne(k) } } }
                    while try await g.next() != nil { if let k = it.next() { g.addTask { try await self.removeOne(k) } } }
                }
                continue
            }
            let body = Data(("<Delete><Quiet>true</Quiet>" + some.map { "<Object><Key>\(XML.escape(place.folder + $0))</Key></Object>" }.joined() + "</Delete>").utf8)
            let (data, _) = try await call("POST", path: "/" + place.bucket, query: ["delete": ""], headers: ["Content-Type": "application/xml"], body: body)
            if let bad = XML.read(data)?.all("Error").first(where: { $0["Code"] != "NoSuchKey" }) { throw Trouble.odd(200, bad["Code"] ?? "") }
        }
    }

    private func removeOne(_ key: String) async throws {
        do { try await call("DELETE", path: path(key)) } catch Trouble.missing {}
    }

    /// 이름을 바꾸거나 옮긴다. PC 에서는 바로 되고, 웹하드에서는 저장소 안에서 베낀 뒤 지운다.
    func move(_ from: String, _ to: String, step: (@Sendable (Int, Int) -> Void)? = nil) async throws {
        if isPC {
            try await call("POST", path: "/x/move", body: try JSONEncoder().encode(["from": from, "to": to]))
            return
        }
        if !from.hasSuffix("/") {
            if try await size(to) != nil { throw Trouble.present }
            try await copy(from, to)
            try await remove([from])
            return
        }
        let inside = try await all(from)
        if try await !list(to, most: 1).items.isEmpty { throw Trouble.present }
        for (i, f) in inside.enumerated() {
            try await copy(f.key, to + f.key.dropFirst(from.count))
            step?(i + 1, inside.count)
        }
        try await remove(inside.map(\.key))
    }

    func copy(_ from: String, _ to: String) async throws {
        let source = Signer.escape(path(from), slash: false)
        try await call("PUT", path: path(to), headers: ["x-amz-copy-source": source], seconds: 600)
    }

    // MARK: 나누어 올리기

    func begin(_ key: String, headers: [String: String]) async throws -> String {
        let (d, _) = try await call("POST", path: path(key), query: ["uploads": ""], headers: headers)
        guard let id = XML.read(d)?["UploadId"], !id.isEmpty else { throw Trouble.odd(200, "UploadId") }
        return id
    }

    func finish(_ key: String, _ upload: String, tags: [String]) async throws {
        let body = "<CompleteMultipartUpload>" + tags.enumerated().map { "<Part><PartNumber>\($0.offset + 1)</PartNumber><ETag>\(XML.escape($0.element))</ETag></Part>" }.joined() + "</CompleteMultipartUpload>"
        let (d, _) = try await call("POST", path: path(key), query: ["uploadId": upload], headers: ["Content-Type": "application/xml"], body: Data(body.utf8), seconds: 600)
        if let x = XML.read(d), x.name == "Error" { throw Trouble.odd(200, x["Code"] ?? "") } // S3 는 200 으로 답하고 안에 오류를 적기도 한다
    }

    func abandon(_ key: String, _ upload: String) async { _ = try? await call("DELETE", path: path(key), query: ["uploadId": upload], tries: 1) }

    // MARK: PC 만 하는 일

    struct Own: Decodable, Sendable { var k: String; var s: String }

    /// QR 에 든 것으로 이 아이폰의 열쇠를 받아 온다. QR 은 이때 한 번만 쓰인다. 옛 판의 PC 는 이 말을 모르고, 그때는 QR 에 든 것이 열쇠다.
    func pair() async throws -> Own? { do { return try await ask("pair", Data("{}".utf8)) } catch Trouble.missing { return nil } }

    func ask<T: Decodable>(_ what: String, _ body: Data? = nil, query: [String: String] = [:], tries: Int = 3, seconds: Double = 60) async throws -> T {
        let (d, _) = try await call(body == nil ? "GET" : "POST", path: "/x/" + what, query: query, body: body, tries: tries, seconds: seconds)
        guard let v = try? JSONDecoder().decode(T.self, from: d) else { throw Trouble.odd(200, what) }
        return v
    }

    func info() async throws -> PCInfo {
        let i: PCInfo = try await ask("info")
        await route.learn(at: i.at ?? [], outside: i.outside ?? "")
        return i
    }

    struct Sum: Codable, Sendable { var k: String; var n: Int64; var h: String }

    /// PC 가 드라이브에서 파일을 다시 읽어 센 검사값이다.
    func sums(_ keys: [String]) async throws -> [String: Sum] {
        let list: [Sum] = try await ask("sum", try JSONEncoder().encode(["keys": keys]), seconds: 900)
        return Dictionary(list.map { ($0.k, $0) }, uniquingKeysWith: { a, _ in a })
    }

    /// 폴더를 통째로 지운다.
    func drop(_ prefix: String) async throws {
        if isPC { try await call("POST", path: "/x/drop", body: try JSONEncoder().encode(["prefix": prefix])) } else { try await remove(try await all(prefix).map(\.key)) }
    }

    /// 웹하드가 남에게 열려 있지 않은지 확인한다.
    func sealed() async throws {
        guard let u = place.openness else { return }
        var r = URLRequest(url: u)
        r.timeoutInterval = 20
        r.cachePolicy = .reloadIgnoringLocalCacheData
        let (_, h) = try await reach { try await self.wire.send(r, body: nil) }
        if h.statusCode == 200 { throw Trouble.open }
    }
}

extension Place {
    /// QR 로 읽은 PC 에 처음 연결한다. 이 아이폰의 열쇠를 받고, 그 열쇠로 들어가지는지까지 본 자리를 돌려준다.
    /// 처음에는 iOS 가 '로컬 네트워크'를 묻는 동안 연결이 막힌다. 허용을 누를 때까지 몇 번 더 불러 본다.
    func joined(wire: Wire, device: String, model: String, patience: TimeInterval = 25, cable: (@Sendable () -> URL?)? = nil) async throws -> Place {
        var p = self, own = false
        let end = Date().addingTimeInterval(patience)
        while true {
            do {
                if !own {
                    if let x = try await Store(p, wire: wire, device: device, model: model, cable: cable).pair() { p.key = x.k; p.secret = x.s }
                    own = true
                }
                _ = try await Store(p, wire: wire, device: device, model: model, cable: cable).info()
                return p
            } catch let x as Trouble where (x == .away || x == .local) && Date() < end { try await Task.sleep(nanoseconds: 1_000_000_000) }
        }
    }
}
