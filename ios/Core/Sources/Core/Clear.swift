import Foundation

/// 아이폰에서 지워도 되는 사진을 가린다. 보관한 파일을 다시 확인해, 원본과 같은 것만 내놓는다.
struct Clear: Sendable {
    let library: Library
    let source: Source

    struct Result: Sendable { var safe: [String] = []; var not: [String] = [] }

    /// 보관한 뒤로 고치지 않은 사진인지 먼저 본다. 파일은 아직 열지 않는다.
    static func candidates(_ assets: [Asset], _ book: Book, _ place: String) -> [Asset] {
        let kept = book.kept(place), alive = Set(book.shots(place).map(\.id))
        let ok = assets.filter { a in kept[a.id].map { $0.mod == a.mod && alive.contains($0.photo) } ?? false }
        let have = Set(ok.map(\.id)), torn = Set(assets.filter { !have.contains($0.id) }.compactMap(\.burst))
        return ok.filter { $0.burst.map { !torn.contains($0) } ?? true }
    }

    func check(_ assets: [Asset], step: (@Sendable (Int) -> Void)? = nil) async throws -> Result {
        var out = Result(), done = 0
        for some in stride(from: 0, to: assets.count, by: 20).map({ Array(assets[$0..<min($0 + 20, assets.count)]) }) {
            try Task.checkCancellation()
            var want: [(Asset, [FileNote])] = []
            for a in some {
                guard let k = library.book.kept(library.id, a.id), k.mod == a.mod, let res = try? await source.resources(a), !res.isEmpty else { out.not.append(a.id); continue }
                var files: [FileNote] = []
                for r in res { // 아이폰에 있는 파일마다 보관한 짝이 있어야 한다
                    guard var f = k.files.first(where: { $0.r == r.role }), r.size == 0 || r.size == f.n else { files = []; break }
                    if f.h == nil { f.h = try? await Keeper.sum(source, a, r.role) }
                    guard f.h != nil else { files = []; break }
                    files.append(f)
                }
                if files.isEmpty { out.not.append(a.id) } else { want.append((a, files)) }
            }
            let ok = try await right(want.flatMap(\.1))
            for (a, files) in want { if files.allSatisfy({ ok.contains($0.k) }) { out.safe.append(a.id) } else { out.not.append(a.id) } }
            done += some.count
            step?(done)
        }
        let bad = Set(out.not), torn = Set(assets.filter { bad.contains($0.id) }.compactMap(\.burst)) // 연사는 한 장을 지우면 모두 지워진다
        let held = Set(assets.filter { $0.burst.map(torn.contains) ?? false }.map(\.id))
        out.not += out.safe.filter(held.contains)
        out.safe.removeAll(where: held.contains)
        return out
    }

    /// PC 는 드라이브에서 다시 읽어 센 검사값으로, 웹하드는 크기로 확인한다(올릴 때 검사값을 함께 보내 받는 쪽이 견주게 했다).
    private func right(_ files: [FileNote]) async throws -> Set<String> {
        if files.isEmpty { return [] }
        let store = library.store
        if store.isPC {
            let sums = try await store.sums(files.map(\.k))
            return Set(files.filter { f in sums[f.k].map { $0.n == f.n && $0.h == f.h } ?? false }.map(\.k))
        }
        return try await withThrowingTaskGroup(of: String?.self) { g in
            var it = files.makeIterator(), out = Set<String>()
            let one: @Sendable (FileNote) async throws -> String? = { f in
                guard f.h != nil, try await store.size(f.k) == f.n else { return nil }
                return f.k
            }
            for _ in 0..<6 { if let f = it.next() { g.addTask { try await one(f) } } }
            while let k = try await g.next() { if let k { out.insert(k) }; if let f = it.next() { g.addTask { try await one(f) } } }
            return out
        }
    }
}
