import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// 아이폰에 있는 사진 한 장.
struct Asset: Codable, Equatable, Sendable {
    var id: String            // 사진 앱의 번호
    var mod: Int64            // 고친 때
    var taken: Int64          // 찍은 때
    var zone: Int             // 찍은 곳의 시차(초)
    var kind: Int             // 0 사진, 1 동영상, 2 라이브 포토
    var w: Int
    var h: Int
    var secs: Double
    var fav: Bool
    var name: String          // 아이폰 안의 파일 이름. IMG_0001.HEIC
    var burst: String?        // 연사로 찍은 것이면 그 묶음
}

/// 사진을 이루는 파일 하나. 크기를 모르면 0.
struct Resource: Equatable, Sendable {
    var role: String
    var name: String
    var size: Int64
}

/// 사진을 꺼내 주는 것. 아이폰에서는 사진 앱의 보관함이다.
protocol Source: Sendable {
    func resources(_ a: Asset) async throws -> [Resource]
    func read(_ a: Asset, _ role: String, into take: @escaping @Sendable (Data) throws -> Void) async throws
    func tile(_ a: Asset) async -> Data
    func zone(_ a: Asset) async -> Int // 찍은 곳의 시차(초). 이름을 지을 때만 묻는다
}

/// 파일 하나를 보낸 결과.
struct Landed: Sendable {
    var ticket: String
    var status: Int           // 0 이면 연결이 끊겼다. -1 이면 차례를 기다리다 그대로 돌아온 것이다
    var headers: [String: String] = [:] // 이름은 소문자
    var body = Data()
}

/// 파일을 실어 나르는 것. 앱이 잠든 사이에도 나르는 것과 바로 나르는 것이 있다.
protocol Carrier: AnyObject, Sendable {
    func start(_ r: URLRequest, _ file: URL, _ ticket: String)
    func flying() async -> Set<String>
}

/// 보내는 중인 사진 한 장.
struct Parcel: Codable, Sendable {
    struct Piece: Codable, Sendable { var size: Int64; var sum: String; var md5 = ""; var file: String; var tag: String? } // tag 는 다 보낸 뒤 저장소가 준 표
    struct Load: Codable, Sendable {
        var key: String
        var role: String
        var over = false      // 있던 것을 새것으로 바꾼다
        var size: Int64 = 0
        var sum = ""
        var whole = false     // 끝까지 꺼냈다
        var upload: String?   // 나누어 올리는 중이면 그 번호
        var pieces: [Piece] = []
        var done = false
    }
    var mark = Names.random(4) // 같은 사진을 다시 꾸리면 달라진다
    var place: String
    var asset: Asset
    var id: String            // 사진의 번호
    var turn = 1
    var had: [FileNote] = []  // 이미 보관되어 있던 파일
    var loads: [Load]
    var sent: Bool { loads.allSatisfy(\.done) }
}

/// 꺼내 둔 파일이 아이폰의 자리를 너무 차지하지 않게 한다.
final class Budget: @unchecked Sendable {
    private let c = NSCondition()
    private var used: Int64 = 0
    private var limit: Int64
    init(_ limit: Int64) { self.limit = limit }

    func set(_ limit: Int64) { c.lock(); self.limit = limit; c.broadcast(); c.unlock() }
    var free: Int64 { c.lock(); defer { c.unlock() }; return limit - used }

    /// 자리가 날 때까지 기다린다. stop 이 참이 되면 그만둔다.
    func take(_ n: Int64, stop: () -> Bool) throws {
        c.lock(); defer { c.unlock() }
        while used > 0, used + n > limit {
            if stop() { throw CancellationError() }
            _ = c.wait(until: Date().addingTimeInterval(0.5))
        }
        if stop() { throw CancellationError() }
        used += n
    }

    func give(_ n: Int64) { c.lock(); used = max(0, used - n); c.broadcast(); c.unlock() }
}

/// 꺼낸 사진을 보낼 만한 크기의 파일로 자르며 검사값을 센다.
final class Cutter: @unchecked Sendable {
    struct Cut: Sendable { var piece: Parcel.Piece; var last: Bool; var whole = ""; var total: Int64 = 0 }

    private let dir: URL, most: Int64, budget: Budget, emit: (Cut) -> Void
    private var out: FileHandle?, name = "", size: Int64 = 0, held: Int64 = 0
    private var part = SHA256(), md5 = Insecure.MD5(), all = SHA256(), total: Int64 = 0
    private let lock = NSLock()
    private var halted = false

    init(dir: URL, most: Int64, budget: Budget, emit: @escaping (Cut) -> Void) { self.dir = dir; self.most = most; self.budget = budget; self.emit = emit }

    var stopped: Bool { lock.lock(); defer { lock.unlock() }; return halted }
    func stop() { lock.lock(); halted = true; lock.unlock() }

    private func open(_ hint: Int64) throws {
        try budget.take(hint, stop: { self.stopped })
        held = hint
        name = Names.random(12)
        let u = dir.appendingPathComponent(name)
        guard FileManager.default.createFile(atPath: u.path, contents: nil) else { held = 0; budget.give(hint); throw CocoaError(.fileWriteUnknown) }
        out = try FileHandle(forWritingTo: u)
        size = 0
        part = SHA256(); md5 = Insecure.MD5()
    }

    var hint: Int64 = 0 // 파일의 크기를 미리 알면 그만큼만 자리를 잡는다

    func take(_ data: Data) throws {
        var data = data[...]
        while !data.isEmpty {
            if stopped { throw CancellationError() }
            if out != nil, size == most { try close(last: false) } // 더 있는 것을 알았으니 앞 조각을 내보낸다
            if out == nil { try open(hint > 0 ? min(most, max(1, hint - total)) : most) }
            let some = data.prefix(Int(min(Int64(data.count), most - size)))
            try out!.write(contentsOf: some)
            part.update(data: some); md5.update(data: some); all.update(data: some)
            size += Int64(some.count); total += Int64(some.count)
            data = data.dropFirst(some.count)
        }
    }

    private func close(last: Bool) throws {
        try out?.close()
        out = nil
        if held != size { // 실제로 쓴 만큼만 잡아 둔다
            if held > size { budget.give(held - size) }
            held = size
        }
        var cut = Cut(piece: .init(size: size, sum: Signer.hex(part.finalize()), md5: Data(md5.finalize()).base64EncodedString(), file: name, tag: nil), last: last)
        if last { cut.whole = Signer.hex(all.finalize()); cut.total = total }
        held = 0
        emit(cut)
    }

    func end() throws {
        if out == nil { try open(0) } // 빈 파일
        try close(last: true)
    }

    /// 자르다 만 파일을 치운다.
    func scrap() {
        guard out != nil else { return }
        try? out?.close(); out = nil
        try? FileManager.default.removeItem(at: dir.appendingPathComponent(name))
        budget.give(held); held = 0
    }
}

/// 보관할 곳 하나에 사진을 보낸다. 끊기거나 앱이 꺼져도, 보낸 것은 다시 보내지 않고 이어서 한다.
actor Keeper {
    struct Status: Equatable, Sendable {
        var total = 0         // 보관할 사진 전부
        var kept = 0          // 이미 보관한 것
        var left = 0          // 남은 것
        var bytes: Int64 = 0  // 이번에 보낸 양
        var running = false
        var trouble: Trouble?
        var skipped = 0       // 아이폰이 내주지 않아 건너뛴 것
        var looked = false    // 아이폰의 사진을 한 번은 살폈다
    }

    let library: Library
    let source: Source
    let carrier: Carrier
    let budget: Budget
    let box: URL
    let korean: Bool
    let owner: String
    let most: Int64
    private var place: String { library.id }
    private var store: Store { library.store }
    private var book: Book { library.book }

    private(set) var status = Status()
    private var running = false
    private var queue: [Asset] = []               // 뒤에서부터 꺼낸다
    private var packing: Set<String> = []
    private var parcels: [String: Parcel] = [:]
    private var tries: [String: Int] = [:]
    private var skipped: Set<String> = []
    private var extra: [Op] = []                  // 사진 없이 표시만 바뀐 것
    private var flushing = false
    private var turning = 0                       // 이름을 바꿔 다시 꾸리는 중인 것
    private var flushed = Date()
    private var member: [String: [String]] = [:]  // 사진 → 앨범
    private var waiters: [CheckedContinuation<Void, Never>] = []
    private var cutters: [String: Cutter] = [:]
    var lanes = 4                                 // 한꺼번에 꺼내는 수
    var notify: (@Sendable (Status) -> Void)?

    init(_ library: Library, source: Source, carrier: Carrier, budget: Budget, box: URL, korean: Bool, owner: String, most: Int64 = 64 << 20) {
        self.library = library; self.source = source; self.carrier = carrier; self.budget = budget; self.box = box; self.korean = korean; self.owner = owner; self.most = most
        try? FileManager.default.createDirectory(at: box, withIntermediateDirectories: true)
        for p in library.book.parcels(library.id) { parcels[p.asset.id] = p }
    }

    func set(notify: (@Sendable (Status) -> Void)?) { self.notify = notify }
    func set(lanes: Int) { self.lanes = lanes }

    /// 이 보관할 곳이 쓰는 꺼내 둔 파일의 이름들
    var files: Set<String> { Set(parcels.values.flatMap { $0.loads.flatMap { $0.pieces.filter { $0.tag == nil }.map(\.file) } }) }

    // MARK: 무엇을 보낼지

    /// 아이폰의 사진 목록을 받아 보낼 것을 고른다. albums 는 사진마다 든 앨범(저장소의 번호)이다.
    func look(_ assets: [Asset], albums: [String: [String]] = [:]) {
        let kept = book.kept(place)
        member = albums
        var done = 0
        queue = assets.reversed().filter { a in
            if kept[a.id]?.mod == a.mod { done += 1; return false }
            return !packing.contains(a.id) && !(parcels[a.id].map { $0.loads.allSatisfy(\.whole) } ?? false) && !skipped.contains(a.id)
        }
        status.total = assets.count
        status.kept = done
        status.skipped = skipped.count
        status.looked = true
        tell()
    }

    private func tell() {
        status.left = max(0, status.total - status.kept - status.skipped)
        status.running = running
        notify?(status)
    }

    /// 보내기를 시작한다. 끊겼던 것부터 다시 보낸다.
    func start() async {
        running = true
        status.trouble = nil
        tell()
        await resend()
        await pump()
    }

    func stop() {
        running = false
        for c in cutters.values { c.stop() }
        tell()
        wake()
    }

    /// 보관함이 바뀌었다. 하던 것을 모두 버리고 처음으로 돌아간다.
    func reset() {
        stop()
        for p in parcels.values { scrap(p) }
        queue = []; skipped = []; tries = [:]; extra = []; member = [:]
        status = Status()
        tell()
    }

    /// 다 보내거나 멈출 때까지 기다린다.
    func finish() async {
        if idle { return }
        await withCheckedContinuation { waiters.append($0) }
    }

    private var idle: Bool { !running || status.trouble != nil || (queue.isEmpty && packing.isEmpty && parcels.isEmpty && extra.isEmpty && !flushing && turning == 0) }
    private func wake() { if idle { let w = waiters; waiters = []; for c in w { c.resume() } } }

    private func halt(_ t: Trouble) {
        status.trouble = t
        tell()
        wake()
    }

    private func pump() async {
        guard running, status.trouble == nil else { return wake() }
        while packing.count < lanes, let i = queue.lastIndex(where: { !packing.contains($0.id) }) {
            let a = queue.remove(at: i)
            packing.insert(a.id)
            Task { await self.pack(a) }
        }
        let ready = parcels.values.filter(\.sent).count
        let quiet = queue.isEmpty && packing.isEmpty && ready == parcels.count
        if ready >= 60 || (quiet && (ready > 0 || !extra.isEmpty)) || (ready > 0 && Date().timeIntervalSince(flushed) > 20) { await flush() }
        wake()
    }

    // MARK: 꺼내기

    private func pack(_ a: Asset) async {
        defer { packing.remove(a.id); Task { await self.pump() } }
        do {
            if parcels[a.id]?.asset.mod != a.mod, let old = parcels[a.id] { scrap(old) }
            if parcels[a.id] == nil {
                guard let p = try await plan(a) else { status.kept += 1; tell(); return }
                let tile = await source.tile(a)
                parcels[a.id] = p
                try book.put(p, tile: tile)
            }
            let mark = parcels[a.id]?.mark
            for i in parcels[a.id]?.loads.indices ?? 0..<0 {
                guard running, status.trouble == nil, let p = parcels[a.id], p.mark == mark else { return }
                if !p.loads[i].done, !p.loads[i].whole { try await load(a, i) }
            }
        } catch is CancellationError {
        } catch let t as Trouble {
            if t.again { queue.append(a) }
            if case .odd(let code, _) = t, code < 500 { skip(a) } else { halt(t) }
        } catch {
            skip(a) // 아이폰이 이 사진을 내주지 않는다. 다음에 앱을 켤 때 다시 해 본다
        }
    }

    private func skip(_ a: Asset) {
        if let p = parcels[a.id] { scrap(p) }
        if skipped.insert(a.id).inserted { status.skipped = skipped.count }
        tell()
    }

    private func scrap(_ p: Parcel) {
        for l in p.loads {
            for c in l.pieces where c.tag == nil { drop(c) }
            if let u = l.upload, !l.done { let s = store; Task { await s.abandon(l.key, u) } }
        }
        parcels[p.asset.id] = nil
        try? book.unpack(place, p.asset.id)
    }

    private func drop(_ c: Parcel.Piece) {
        let u = box.appendingPathComponent(c.file)
        if (try? FileManager.default.removeItem(at: u)) != nil { budget.give(c.size) }
    }

    /// 무엇을 보내야 하는지 정한다. 이미 다 있으면 nil.
    private func plan(_ asset: Asset, turn: Int = 1) async throws -> Parcel? {
        var a = asset
        a.zone = await source.zone(a)
        let res = try await source.resources(a)
        guard let main = res.first(where: { $0.role == "photo" || $0.role == "video" }) ?? res.first else { throw CocoaError(.fileReadNoSuchFile) }
        var id = Names.shot(taken: a.taken, zone: a.zone, name: a.name, turn: turn), had: [FileNote] = []
        if turn == 1 {
            if let k = book.kept(place, a.id), book.shot(place, k.photo) != nil { // 보관한 뒤에 고친 사진
                id = k.photo; had = book.files(place, id)
            } else if main.size > 0, let t = book.twin(place, name: a.name, size: main.size, taken: a.taken) { // 케이블로 옮겨 둔 사진
                id = t; had = book.files(place, id)
            }
        }
        let missing = res.filter { r in !had.contains { $0.r == r.role && $0.n == r.size && r.size > 0 } }
        if missing.isEmpty, !had.isEmpty {
            let files = had.filter { f in res.contains { $0.role == f.r } }
            let sums = book.kept(place, a.id)?.files ?? []
            try book.keep(place, a.id, .init(mod: a.mod, photo: id, files: files.map { f in FileNote(k: f.k, n: f.n, h: f.h ?? sums.first { $0.k == f.k && $0.n == f.n }?.h, r: f.r) }))
            marks(a, id)
            return nil
        }
        var p = Parcel(place: place, asset: a, id: id, turn: turn, had: had, loads: [])
        for r in missing {
            let key = Names.file(id, r.role == "photo" || r.role == "video" ? a.name : r.name, role: r.role, korean: korean)
            var l = Parcel.Load(key: key, role: r.role)
            if let old = had.first(where: { $0.r == r.role }) { l.key = old.k; l.over = true }
            if !p.loads.contains(where: { $0.key == l.key }) { p.loads.append(l) }
        }
        return p
    }

    /// 즐겨찾기와 앨범처럼 파일이 아닌 것의 기록
    private func marks(_ a: Asset, _ id: String) {
        let now = Date().ms
        if (book.shot(place, id)?.fav ?? false) != a.fav { var o = Op("fav", id, at: now); o.on = a.fav; extra.append(o) }
        for m in member[a.id] ?? [] { var o = Op("in", id, at: now); o.album = m; o.on = true; extra.append(o) }
    }

    private func load(_ a: Asset, _ i: Int) async throws {
        guard let p = parcels[a.id] else { return }
        let l = p.loads[i], before = l.pieces
        for c in before where c.tag == nil { drop(c) }
        parcels[a.id]!.loads[i].pieces = []
        /// 기다리는 사이에 이 사진을 다시 꾸렸으면 그만둔다.
        func edit(_ f: (inout Parcel.Load) -> Void) throws {
            guard running, parcels[a.id]?.mark == p.mark else { throw CancellationError() }
            f(&parcels[a.id]!.loads[i])
        }
        let size = try await source.resources(a).first { $0.role == l.role }?.size ?? 0
        let (stream, c) = AsyncThrowingStream<Cutter.Cut, Error>.makeStream()
        let cutter = Cutter(dir: box, most: most, budget: budget) { c.yield($0) }
        cutter.hint = size
        let source = source
        let work = Task.detached {
            do {
                try await source.read(a, l.role) { try cutter.take($0) }
                try cutter.end()
                c.finish()
            } catch { cutter.scrap(); c.finish(throwing: error) }
        }
        let mine = "\(a.id)|\(i)"
        cutters[mine] = cutter
        defer { cutter.stop(); work.cancel(); cutters[mine] = nil }
        var n = 0
        for try await cut in stream {
            var piece = cut.piece
            do {
                try edit { _ in }
                if n == 0, !cut.last, l.upload == nil { // 나누어 보내야 할 만큼 크다
                    if !l.over, let there = try await store.size(l.key) {
                        guard size > 0, there == size, try await twin(l.key, size: size, first: piece) else { drop(piece); return try await rename(a.id, p.mark) }
                        drop(piece) // 지난번에 다 보내고 적지 못한 것
                        let sum = try await Keeper.sum(source, a, l.role)
                        try edit { $0.size = size; $0.sum = sum; $0.whole = true; $0.done = true }
                        return arrived(a.id)
                    }
                    let upload = try await store.begin(l.key, headers: headers(a, l, piece: true))
                    try edit { $0.upload = upload }
                }
                if n < before.count, let tag = before[n].tag, before[n].size == piece.size, before[n].sum == piece.sum { // 지난번에 보낸 조각
                    piece.tag = tag
                    drop(cut.piece)
                }
                try edit {
                    $0.pieces.append(piece)
                    if cut.last { $0.whole = true; $0.size = cut.total; $0.sum = cut.whole }
                }
            } catch { drop(cut.piece); throw error }
            try book.put(parcels[a.id]!)
            if piece.tag == nil { try await send(a.id, i, n) }
            n += 1
        }
        if parcels[a.id]?.mark == p.mark { await close(a.id, i) }
    }

    /// 아이폰의 원본을 처음부터 끝까지 읽어 검사값만 센다.
    static func sum(_ source: Source, _ a: Asset, _ role: String) async throws -> String {
        final class Box: @unchecked Sendable { var h = SHA256() }
        let b = Box()
        try await source.read(a, role) { b.h.update(data: $0) }
        return Signer.hex(b.h.finalize())
    }

    private func headers(_ a: Asset, _ l: Parcel.Load, piece: Bool = false) -> [String: String] {
        var h = ["Content-Type": Names.type(l.key)]
        if store.isPC {
            h["X-Movebox-Time"] = String(a.taken)
            if piece { h["X-Movebox-Piece"] = String(most) }
        }
        if !l.over, store.isPC || !piece { h["If-None-Match"] = "*" }
        return h
    }

    // MARK: 보내기

    /// 실어 나르는 파일마다 붙이는 꼬리표. 앱이 꺼졌다 켜져도 무엇이었는지 안다.
    private func ticket(_ asset: String, _ load: Int, _ piece: Int) -> String { "\(place)|\(parcels[asset]?.mark ?? "")|\(load)|\(piece)|\(asset)" }
    static func read(_ t: String) -> (place: String, mark: String, asset: String, load: Int, piece: Int)? {
        let p = t.split(separator: "|", maxSplits: 4, omittingEmptySubsequences: false).map(String.init)
        guard p.count == 5, let l = Int(p[2]), let n = Int(p[3]) else { return nil }
        return (p[0], p[1], p[4], l, n)
    }

    private func send(_ asset: String, _ i: Int, _ n: Int) async throws {
        guard let p = parcels[asset], i < p.loads.count, n < p.loads[i].pieces.count else { return }
        let l = p.loads[i], c = l.pieces[n]
        var h = l.upload == nil ? headers(p.asset, l) : [:]
        if store.isPC { h["X-Amz-Content-Sha256"] = c.sum } else { h["Content-MD5"] = c.md5 } // 받은 쪽이 검사값을 견준다
        var q: [String: String] = [:]
        if let u = l.upload { q = ["partNumber": String(n + 1), "uploadId": u] }
        let r = try await store.link("PUT", l.key, query: q, headers: h, expires: 2 * 86400)
        carrier.start(r, box.appendingPathComponent(c.file), ticket(asset, i, n))
    }

    /// 아직 가지 않은 조각을 다시 보낸다.
    private func resend() async {
        let flying = await carrier.flying()
        for (asset, p) in parcels {
            var broken = false
            for (i, l) in p.loads.enumerated() where !l.done && l.whole {
                for (n, c) in l.pieces.enumerated() where c.tag == nil && !flying.contains(ticket(asset, i, n)) {
                    if FileManager.default.fileExists(atPath: box.appendingPathComponent(c.file).path) {
                        do { try await send(asset, i, n) } catch let t as Trouble { return halt(t) } catch { return }
                    } else { broken = true }
                }
                if !broken, l.pieces.allSatisfy({ $0.tag != nil }) { await close(asset, i) }
                if broken { parcels[asset]?.loads[i].whole = false } // 꺼내 둔 것이 없어졌다. 다시 꺼낸다
            }
            if parcels[asset]?.loads.contains(where: { !$0.whole }) == true, !packing.contains(asset), !queue.contains(where: { $0.id == asset }) { queue.append(p.asset) }
        }
    }

    /// 파일 하나를 보낸 결과가 왔다.
    func landed(_ r: Landed) async {
        guard let t = Keeper.read(r.ticket), t.place == place, let p = parcels[t.asset], p.mark == t.mark, t.load < p.loads.count, t.piece < p.loads[t.load].pieces.count else { return }
        let l = p.loads[t.load], c = l.pieces[t.piece]
        if c.tag != nil || l.done { return }
        switch r.status {
        case 200..<300:
            if store.isPC, let sum = r.headers["x-amz-checksum-sha256"], let d = Data(base64Encoded: sum), Signer.hex(d) != c.sum { return await again(t.asset, t.load, t.piece, .away) }
            let back = status.trouble == .away
            if back { status.trouble = nil } // 다시 이어졌다
            drop(c)
            parcels[t.asset]!.loads[t.load].pieces[t.piece].tag = r.headers["etag"] ?? "-"
            status.bytes += c.size
            tries[r.ticket] = nil
            try? book.put(parcels[t.asset]!)
            await close(t.asset, t.load)
            if back, running { await resend() } // 끊긴 사이에 돌아온 것들도 다시 맡긴다
        case 412, 409:
            await met(t.asset, t.load, t.mark)
        case -1: // 보내 보지도 않았다. 지금의 길로 주소를 새로 적어 다시 맡긴다
            guard running, status.trouble == nil else { return } // 다시 이어지면 resend 가 맡긴다
            do { try await send(t.asset, t.load, t.piece) } catch let x as Trouble { halt(x) } catch {}
            return
        case 0:
            await store.route.lost()
            guard running else { return } // 멈춘 사이에 거둔 것. 다시 시작할 때 이어서 보낸다
            await again(t.asset, t.load, t.piece, .away)
        default:
            let e = Store.trouble(r.status, r.body, pc: store.isPC)
            if e == .missing, l.upload != nil { // 나누어 올리던 것이 기한이 지나 없어졌다
                parcels[t.asset]!.loads[t.load].upload = nil
                parcels[t.asset]!.loads[t.load].whole = false
                parcels[t.asset]!.loads[t.load].pieces = []
                for x in l.pieces where x.tag == nil { drop(x) }
                queue.append(p.asset)
            } else { await again(t.asset, t.load, t.piece, e) }
        }
        await pump()
    }

    private func again(_ asset: String, _ i: Int, _ n: Int, _ why: Trouble) async {
        let k = ticket(asset, i, n)
        tries[k, default: 0] += 1
        guard running, tries[k]! <= 3, why.again || why == .denied, !why.waits else { tries[k] = nil; return halt(why) }
        do { try await send(asset, i, n) } catch let t as Trouble { halt(t) } catch {}
    }

    /// 파일의 조각이 다 갔으면 마무리한다.
    private func close(_ asset: String, _ i: Int) async {
        guard let mark = parcels[asset]?.mark, let l = parcels[asset]?.loads[i], l.whole, !l.done, l.pieces.allSatisfy({ $0.tag != nil }) else { return }
        if let u = l.upload {
            do { try await store.finish(l.key, u, tags: l.pieces.map { $0.tag! }) } catch Trouble.present { return await met(asset, i, mark) } catch Trouble.missing {
                guard parcels[asset]?.mark == mark, parcels[asset]?.loads[i].done == false else { return }
                if (try? await store.size(l.key)) != l.size { // 마무리한 답만 잃어버린 것이 아니면 처음부터
                    parcels[asset]?.loads[i].upload = nil; parcels[asset]?.loads[i].whole = false; parcels[asset]?.loads[i].pieces = []
                    if let a = parcels[asset]?.asset { queue.append(a) }
                    return
                }
            } catch let t as Trouble { return halt(t) } catch { return }
        }
        guard parcels[asset]?.mark == mark, parcels[asset]?.loads[i].done == false else { return }
        parcels[asset]!.loads[i].done = true
        arrived(asset)
    }

    private func arrived(_ asset: String) {
        guard let p = parcels[asset] else { return }
        try? book.put(p)
    }

    /// 같은 이름의 파일이 이미 있다. 같은 사진이면 그대로 쓰고, 다른 사진이면 이름에 번호를 붙인다.
    private func met(_ asset: String, _ i: Int, _ mark: String) async {
        guard let p = parcels[asset], p.mark == mark else { return }
        let l = p.loads[i]
        do {
            var same = false
            if l.whole, try await store.size(l.key) == l.size {
                if store.isPC { same = try await store.sums([l.key])[l.key]?.h == l.sum } else if let c = l.pieces.first { same = c.tag != nil ? true : try await twin(l.key, size: l.size, first: c) }
            }
            guard parcels[asset]?.mark == mark, parcels[asset]?.loads[i].done == false else { return }
            if same {
                for c in l.pieces where c.tag == nil { drop(c) }
                parcels[asset]!.loads[i].done = true
                return arrived(asset)
            }
            try await rename(asset, mark)
        } catch let t as Trouble { halt(t) } catch {}
    }

    /// 이름이 같은 다른 사진이 있다. 이번에 올린 짝까지 새 이름으로 다시 올린다.
    private func rename(_ asset: String, _ mark: String) async throws {
        guard let p = parcels[asset], p.mark == mark else { return }
        guard p.turn < 50 else { return skip(p.asset) }
        turning += 1
        defer { turning -= 1 }
        let ours = p.loads.filter { $0.done && !$0.over }.map(\.key)
        scrap(p)
        if !ours.isEmpty { try await store.remove(ours) }
        guard let q = try await plan(p.asset, turn: p.turn + 1) else { return }
        try book.put(q, tile: await source.tile(p.asset))
        parcels[asset] = q
        queue.append(p.asset)
    }

    /// 저장소의 파일 앞부분이 꺼내 둔 것과 같은지 본다.
    private func twin(_ key: String, size: Int64, first c: Parcel.Piece) async throws -> Bool {
        let n = min(65536, c.size)
        guard n > 0 else { return size == 0 }
        guard let f = try? FileHandle(forReadingFrom: box.appendingPathComponent(c.file)) else { return false }
        defer { try? f.close() }
        return try await store.read(key, 0..<n) == (try f.read(upToCount: Int(n)))
    }

    // MARK: 기록하기

    /// 다 보낸 사진의 작은 사진과 기록을 올린다. 여기까지 되어야 보관한 것이다.
    func flush() async {
        guard !flushing else { return }
        flushing = true
        defer { flushing = false; wake() }
        while true {
            let some = parcels.values.filter(\.sent).sorted { $0.asset.taken > $1.asset.taken }.prefix(60)
            let more = extra
            if some.isEmpty && more.isEmpty { return }
            let sheet = Names.sheet(Names.tiles, String(store.device.prefix(8)), ".bin")
            var all = Data(), ops: [Op] = []
            let now = Date().ms
            for p in some {
                let a = p.asset
                var o = Op("photo", p.id, at: max(now, (book.op(place, p.id)?.at ?? 0) + 1, gone(p.id) + 1))
                o.name = a.name; o.taken = a.taken; o.tz = a.zone; o.kind = a.kind; o.w = a.w; o.h = a.h; o.secs = (a.secs * 10).rounded() / 10; o.by = owner
                o.files = (p.had.filter { f in !p.loads.contains { $0.key == f.k } } + p.loads.map { FileNote(k: $0.key, n: $0.size, h: $0.sum, r: $0.role) }).sorted { $0.k < $1.k }
                let t = book.tile(place, a.id)
                if !t.isEmpty { o.thumb = TileNote(k: sheet, a: Int64(all.count), n: Int64(t.count)); all.append(t) } else { o.thumb = book.op(place, p.id)?.thumb }
                ops.append(o)
                if a.fav || (book.shot(place, p.id)?.fav ?? false) { var f = Op("fav", p.id, at: now); f.on = a.fav; ops.append(f) }
                if let s = book.shot(place, p.id), s.trashed > 0 { ops.append(Op("trash", p.id, at: now)) } // 휴지통에 넣었던 사진을 다시 보관했다
                for m in member[a.id] ?? [] { var f = Op("in", p.id, at: now); f.album = m; f.on = true; ops.append(f) }
            }
            do {
                if !all.isEmpty { try await store.write(sheet, all) }
                try await library.write(ops + more)
                extra.removeFirst(min(more.count, extra.count))
                try book.base.together {
                    for p in some {
                        let files = p.had.filter { f in !p.loads.contains { $0.key == f.k } } + p.loads.map { FileNote(k: $0.key, n: $0.size, h: $0.sum, r: $0.role) }
                        try book.keep(place, p.asset.id, .init(mod: p.asset.mod, photo: p.id, files: files))
                        try book.unpack(place, p.asset.id)
                    }
                }
                for p in some { parcels[p.asset.id] = nil }
                status.kept += some.count
                flushed = Date()
                tell()
            } catch let t as Trouble { return halt(t) } catch { return }
        }
    }

    private func gone(_ id: String) -> Int64 { book.base.one("SELECT at FROM mark WHERE place=? AND what='gone' AND album='' AND id=?", [place, id]) }

    func add(_ ops: [Op]) { extra += ops }
}
