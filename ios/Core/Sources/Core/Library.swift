import Foundation

/// 보관한 곳 하나의 기록장을 맞춘다.
final class Library: Sendable {
    let store: Store
    let book: Book
    var id: String { store.id }
    static let tooMany = 200 // 기록이 이만큼 쌓이면 하나로 합친다

    init(_ store: Store, _ book: Book) { self.store = store; self.book = book }

    private struct Mark: Codable { var id: String }

    /// 보관함에 적힌 번호. 아직 없으면 nil.
    private func number() async throws -> String? {
        do { return try JSONDecoder().decode(Mark.self, from: try await store.read(Names.mark)).id } catch Trouble.missing { return nil }
    }

    /// 보관함이 지난번 그대로인지 본다. PC 의 드라이브를 바꿨으면, 옛 드라이브에 있던 것을 보관했다고 믿지 않도록 처음부터 다시 살핀다. 바뀌었으면 참.
    func swapped() async throws -> Bool {
        var now = try await number()
        if now == nil {
            let new = Names.random(8)
            do { try await store.write(Names.mark, try JSONEncoder().encode(Mark(id: new)), type: "application/json", fresh: true); now = new } catch Trouble.present { now = try await number() }
        }
        guard let now else { throw Trouble.odd(0, "store") }
        let key = id + "|store", old = book.note(key)
        if old == now { return false }
        if old != nil { try book.forget(id) }
        book.note(key, now)
        return old != nil
    }

    /// 아직 읽지 않은 기록을 읽는다. 새 것이 있었으면 참.
    @discardableResult
    func refresh() async throws -> Bool {
        let base = try await store.all(Names.base).map(\.key), logs = try await store.all(Names.log).map(\.key)
        let have = Set((base + logs).filter { $0.hasSuffix(".json") }), seen = book.seen(id)
        let new = have.subtracting(seen).sorted()
        var changed = false
        var i = 0
        while i < new.count { // 여섯 개씩 받아 차례로 적는다
            let some = Array(new[i..<min(i + 6, new.count)])
            i += some.count
            let got = try await withThrowingTaskGroup(of: (String, Data?).self) { g in
                for k in some { g.addTask { do { return (k, try await self.store.read(k)) } catch Trouble.missing { return (k, nil) } } }
                var out: [(String, Data?)] = []
                for try await x in g { out.append(x) }
                return out
            }
            var read: [String] = []
            for (k, d) in got {
                guard let d, let s = try? JSONDecoder().decode(Sheet.self, from: d) else { continue }
                if s.v > 1 { book.note(id + "|newer", "1") }
                try book.apply(id, s.known)
                read.append(k)
                changed = changed || !s.ops.isEmpty
            }
            try book.saw(id, read)
        }
        let gone = seen.subtracting(have)
        if !gone.isEmpty { try book.unsee(id, Array(gone)) }
        if !store.isPC, logs.count > Library.tooMany { try? await gather() } // PC 는 스스로 합친다
        return changed
    }

    /// 기록을 덧붙인다.
    func write(_ ops: [Op]) async throws {
        guard !ops.isEmpty else { return }
        let name = Names.sheet(Names.log, String(store.device.prefix(8)), ".json")
        try await store.write(name, try JSONEncoder().encode(Sheet(device: String(store.device.prefix(8)), ops: ops)), type: "application/json")
        try book.apply(id, ops)
        try book.saw(id, [name])
    }

    /// 쌓인 기록을 하나로 합치고, 합친 것에 들어간 기록만 지운다.
    func gather() async throws {
        guard book.note(id + "|newer") == nil else { return } // 더 새로운 앱이 적은 것을 모르고 버리지 않는다
        let old = book.seen(id)
        let ops = try book.everything(id)
        guard !ops.isEmpty, !old.isEmpty else { return }
        let name = Names.sheet(Names.base, String(store.device.prefix(8)), ".json")
        try await store.write(name, try JSONEncoder().encode(Sheet(device: String(store.device.prefix(8)), ops: ops)), type: "application/json")
        try book.saw(id, [name])
        try await store.remove(Array(old))
        try book.unsee(id, Array(old))
    }

    // MARK: 고치기

    func favorite(_ ids: [String], _ on: Bool) async throws {
        let now = Date().ms
        try await write(ids.map { var o = Op("fav", $0, at: now); o.on = on; return o })
    }

    func trash(_ ids: [String], _ on: Bool) async throws {
        let now = Date().ms
        try await write(ids.map { var o = Op("trash", $0, at: now); o.on = on; return o })
    }

    /// 아주 지운다. 파일을 먼저 지우고, 지워진 것만 기록에 적는다.
    func erase(_ ids: [String]) async throws {
        for some in stride(from: 0, to: ids.count, by: 50).map({ Array(ids[$0..<min($0 + 50, ids.count)]) }) {
            let files = some.flatMap { book.files(id, $0).map(\.k) }
            guard files.allSatisfy({ $0.hasPrefix(Names.photos) }) else { throw Trouble.odd(0, "key") }
            try await store.remove(files)
            try await write(some.map { Op("gone", $0, at: max(Date().ms, (book.op(id, $0)?.at ?? 0) + 1)) })
        }
    }

    static let month: Int64 = 30 * 86_400_000

    /// 휴지통에서 30일이 지난 것을 치운다.
    @discardableResult
    func sweep(now: Date = Date()) async throws -> Int {
        let late = book.trashed(id).filter { now.ms - $0.trashed > Library.month }.map(\.id)
        if !late.isEmpty { try await erase(late) }
        return late.count
    }

    func album(named name: String) async throws -> String {
        let a = "a" + Names.random(6)
        var o = Op("album", a, at: Date().ms)
        o.name = name
        try await write([o])
        return a
    }

    func rename(album: String, _ name: String) async throws { var o = Op("album", album, at: Date().ms); o.name = name; try await write([o]) }
    func erase(album: String) async throws { try await write([Op("album-gone", album, at: Date().ms)]) }

    func put(_ ids: [String], in album: String, _ on: Bool) async throws {
        let now = Date().ms
        try await write(ids.map { var o = Op("in", $0, at: now); o.album = album; o.on = on; return o })
    }
}
