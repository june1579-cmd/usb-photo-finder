import Foundation

/// 화면에 보이는 사진 한 장.
struct Shot: Identifiable, Hashable, Sendable {
    var id: String
    var at: Int64
    var name: String
    var taken: Int64
    var tz: Int
    var kind: Int
    var w: Int
    var h: Int
    var secs: Double
    var tile: TileNote?
    var fav: Bool
    var trashed: Int64        // 휴지통에 넣은 때. 0 이면 휴지통에 없다
    var size: Int64

    /// 찍은 곳의 벽시계로 본 날. 1970년 1월 1일부터 센 날수
    var day: Int { Int((Double(taken + Int64(tz) * 1000) / 86_400_000).rounded(.down)) }
}

struct Album: Identifiable, Hashable, Sendable {
    var id: String
    var name: String
    var count: Int
    var cover: TileNote?
}

/// 보관한 곳마다의 기록장을 합쳐 둔 것과, 이 아이폰에서 무엇을 보관했는지의 기록.
final class Book: @unchecked Sendable {
    let base: Base

    init(_ base: Base) throws {
        self.base = base
        for s in [
            "CREATE TABLE IF NOT EXISTS photo(place TEXT, id TEXT, at INTEGER, name TEXT, taken INTEGER, tz INTEGER, kind INTEGER, w INTEGER, h INTEGER, secs REAL, files TEXT, size INTEGER, tk TEXT, ta INTEGER, tn INTEGER, who TEXT, PRIMARY KEY(place, id)) WITHOUT ROWID",
            "CREATE INDEX IF NOT EXISTS photo_taken ON photo(place, taken)",
            "CREATE TABLE IF NOT EXISTS mark(place TEXT, what TEXT, album TEXT, id TEXT, onoff INTEGER, at INTEGER, name TEXT, PRIMARY KEY(place, what, album, id)) WITHOUT ROWID",
            "CREATE TABLE IF NOT EXISTS seen(place TEXT, name TEXT, PRIMARY KEY(place, name)) WITHOUT ROWID",
            "CREATE TABLE IF NOT EXISTS kept(place TEXT, asset TEXT, mod INTEGER, photo TEXT, files TEXT, PRIMARY KEY(place, asset)) WITHOUT ROWID",
            "CREATE INDEX IF NOT EXISTS kept_photo ON kept(place, photo)",
            "CREATE TABLE IF NOT EXISTS parcel(place TEXT, asset TEXT, data BLOB, tile BLOB, ready INTEGER, PRIMARY KEY(place, asset)) WITHOUT ROWID",
            "CREATE TABLE IF NOT EXISTS note(k TEXT PRIMARY KEY, v TEXT) WITHOUT ROWID",
        ] { try base.run(s) }
    }

    // MARK: 기록장

    /// 기록을 더한다. 더 나중에 적은 것이 이긴다.
    func apply(_ place: String, _ ops: [Op]) throws {
        let e = JSONEncoder()
        try base.together {
            for o in ops {
                if o.o == "photo" {
                    let files = String(decoding: try e.encode(o.files), as: UTF8.self)
                    try base.run("""
                        INSERT INTO photo VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(place, id) DO UPDATE SET at=excluded.at, name=excluded.name, taken=excluded.taken, tz=excluded.tz, kind=excluded.kind,
                        w=excluded.w, h=excluded.h, secs=excluded.secs, files=excluded.files, size=excluded.size, tk=excluded.tk, ta=excluded.ta, tn=excluded.tn, who=excluded.who WHERE excluded.at >= photo.at
                        """, [place, o.id, o.at, o.name, o.taken, o.tz, o.kind, o.w, o.h, o.secs, files, o.files.reduce(Int64(0)) { $0 + $1.n }, o.thumb?.k, o.thumb?.a, o.thumb?.n, o.by])
                } else {
                    try base.run("INSERT INTO mark VALUES(?,?,?,?,?,?,?) ON CONFLICT(place, what, album, id) DO UPDATE SET onoff=excluded.onoff, at=excluded.at, name=excluded.name WHERE excluded.at >= mark.at",
                                 [place, o.o, o.album, o.id, o.on, o.at, o.name])
                }
            }
        }
    }

    func seen(_ place: String) -> Set<String> { Set((try? base.rows("SELECT name FROM seen WHERE place=?", [place]) { $0.text(0) }) ?? []) }

    func saw(_ place: String, _ names: [String]) throws {
        try base.together { for n in names { try base.run("INSERT OR IGNORE INTO seen VALUES(?,?)", [place, n]) } }
    }

    func unsee(_ place: String, _ names: [String]) throws {
        try base.together { for n in names { try base.run("DELETE FROM seen WHERE place=? AND name=?", [place, n]) } }
    }

    private static let from = """
        FROM photo p LEFT JOIN mark g ON g.place=p.place AND g.what='gone' AND g.album='' AND g.id=p.id LEFT JOIN mark f ON f.place=p.place AND f.what='fav' AND f.album='' AND f.id=p.id
        LEFT JOIN mark t ON t.place=p.place AND t.what='trash' AND t.album='' AND t.id=p.id
        """
    private static let live = "p.place=? AND (g.at IS NULL OR g.at < p.at)"
    private static let columns = "p.id, p.at, p.name, p.taken, p.tz, p.kind, p.w, p.h, p.secs, p.tk, p.ta, p.tn, IFNULL(f.onoff,0), CASE WHEN IFNULL(t.onoff,0)=1 THEN t.at ELSE 0 END, p.size"

    private func shot(_ r: Base.Row) -> Shot {
        Shot(id: r.text(0), at: r.int(1), name: r.text(2), taken: r.int(3), tz: Int(r.int(4)), kind: Int(r.int(5)), w: Int(r.int(6)), h: Int(r.int(7)), secs: r.num(8),
             tile: r.null(9) || r.int(11) == 0 ? nil : TileNote(k: r.text(9), a: r.int(10), n: r.int(11)), fav: r.int(12) != 0, trashed: r.int(13), size: r.int(14))
    }

    /// 있는 사진 전부. 요즘 것부터.
    func shots(_ place: String) -> [Shot] {
        (try? base.rows("SELECT \(Book.columns) \(Book.from) WHERE \(Book.live) AND IFNULL(t.onoff,0)=0 ORDER BY p.taken DESC, p.id DESC", [place], shot)) ?? []
    }

    /// 휴지통에 있는 사진. 요즘 넣은 것부터.
    func trashed(_ place: String) -> [Shot] {
        (try? base.rows("SELECT \(Book.columns) \(Book.from) WHERE \(Book.live) AND t.onoff=1 ORDER BY t.at DESC, p.taken DESC", [place], shot)) ?? []
    }

    func shot(_ place: String, _ id: String) -> Shot? {
        ((try? base.rows("SELECT \(Book.columns) \(Book.from) WHERE \(Book.live) AND p.id=?", [place, id], shot)) ?? []).first
    }

    func files(_ place: String, _ id: String) -> [FileNote] {
        let text = ((try? base.rows("SELECT files FROM photo WHERE place=? AND id=?", [place, id]) { $0.text(0) }) ?? []).first ?? "[]"
        return (try? JSONDecoder().decode([FileNote].self, from: Data(text.utf8))) ?? []
    }

    /// 사진의 기록 한 줄을 되살린다.
    func op(_ place: String, _ id: String) -> Op? {
        ((try? base.rows("SELECT at, name, taken, tz, kind, w, h, secs, files, tk, ta, tn, who FROM photo WHERE place=? AND id=?", [place, id]) { r in
            var o = Op("photo", id, at: r.int(0))
            o.name = r.text(1); o.taken = r.int(2); o.tz = Int(r.int(3)); o.kind = Int(r.int(4)); o.w = Int(r.int(5)); o.h = Int(r.int(6)); o.secs = r.num(7)
            o.files = (try? JSONDecoder().decode([FileNote].self, from: Data(r.text(8).utf8))) ?? []
            if !r.null(9), r.int(11) > 0 { o.thumb = TileNote(k: r.text(9), a: r.int(10), n: r.int(11)) }
            o.by = r.text(12)
            return o
        }) ?? []).first
    }

    /// 지금까지의 기록 전부. 하나로 합칠 때 쓴다. 이미 지운 사진은 지웠다는 표시만 남긴다.
    func everything(_ place: String) throws -> [Op] {
        var out: [Op] = []
        for id in try base.rows("SELECT p.id FROM photo p LEFT JOIN mark g ON g.place=p.place AND g.what='gone' AND g.album='' AND g.id=p.id WHERE \(Book.live)", [place], { $0.text(0) }) {
            if let o = op(place, id) { out.append(o) }
        }
        out += try base.rows("SELECT what, album, id, onoff, at, name FROM mark WHERE place=?", [place]) { r in
            var o = Op(r.text(0), r.text(2), at: r.int(4))
            o.album = r.text(1); o.on = r.int(3) != 0; o.name = r.text(5)
            return o
        }
        return out
    }

    func albums(_ place: String) -> [Album] {
        let list = (try? base.rows("""
            SELECT a.id, a.name FROM mark a LEFT JOIN mark g ON g.place=a.place AND g.what='album-gone' AND g.album='' AND g.id=a.id WHERE a.place=? AND a.what='album' AND a.album='' AND (g.at IS NULL OR g.at < a.at) ORDER BY a.name COLLATE NOCASE
            """, [place]) { ($0.text(0), $0.text(1)) }) ?? []
        return list.map { id, name in
            let inside = shots(place, album: id)
            return Album(id: id, name: name, count: inside.count, cover: inside.first(where: { $0.tile != nil })?.tile)
        }
    }

    func shots(_ place: String, album: String) -> [Shot] {
        (try? base.rows("SELECT \(Book.columns) \(Book.from) JOIN mark i ON i.place=p.place AND i.what='in' AND i.album=? AND i.id=p.id AND i.onoff=1 WHERE \(Book.live) AND IFNULL(t.onoff,0)=0 ORDER BY p.taken DESC, p.id DESC", [album, place], shot)) ?? []
    }

    /// 케이블로 이미 옮겨 둔 같은 사진을 찾는다: 이름과 크기가 같고 찍은 때가 하루 안쪽인 것.
    func twin(_ place: String, name: String, size: Int64, taken: Int64) -> String? {
        let day: Int64 = 26 * 3600 * 1000, stem = Names.clean(Names.split(name).stem)
        let found = (try? base.rows("SELECT p.id, p.files FROM photo p LEFT JOIN mark g ON g.place=p.place AND g.what='gone' AND g.album='' AND g.id=p.id WHERE \(Book.live) AND p.taken BETWEEN ? AND ?", [place, taken - day, taken + day]) { ($0.text(0), $0.text(1)) }) ?? []
        for (id, files) in found where id.contains(stem) {
            guard let list = try? JSONDecoder().decode([FileNote].self, from: Data(files.utf8)) else { continue }
            if list.contains(where: { $0.n == size && !$0.r.hasPrefix("edited") && $0.r != "live" && Names.plain(String($0.k.split(separator: "/").last ?? "")).lowercased() == name.lowercased() }) { return id }
        }
        return nil
    }

    // MARK: 이 아이폰에서 보관한 것

    struct Kept: Sendable, Equatable { var mod: Int64; var photo: String; var files: [FileNote] }

    func kept(_ place: String) -> [String: (mod: Int64, photo: String)] {
        Dictionary(((try? base.rows("SELECT asset, mod, photo FROM kept WHERE place=?", [place]) { ($0.text(0), (mod: $0.int(1), photo: $0.text(2))) }) ?? []), uniquingKeysWith: { a, _ in a })
    }

    func kept(_ place: String, _ asset: String) -> Kept? {
        ((try? base.rows("SELECT mod, photo, files FROM kept WHERE place=? AND asset=?", [place, asset]) { r in
            Kept(mod: r.int(0), photo: r.text(1), files: (try? JSONDecoder().decode([FileNote].self, from: Data(r.text(2).utf8))) ?? [])
        }) ?? []).first
    }

    func keep(_ place: String, _ asset: String, _ k: Kept) throws {
        try base.run("INSERT OR REPLACE INTO kept VALUES(?,?,?,?,?)", [place, asset, k.mod, k.photo, String(decoding: try JSONEncoder().encode(k.files), as: UTF8.self)])
    }

    func unkeep(_ place: String, _ asset: String) throws { try base.run("DELETE FROM kept WHERE place=? AND asset=?", [place, asset]) }

    // MARK: 보내는 중인 것

    func parcels(_ place: String, ready: Bool? = nil) -> [Parcel] {
        let sql = "SELECT data FROM parcel WHERE place=?" + (ready == nil ? "" : " AND ready=\(ready! ? 1 : 0)")
        return ((try? base.rows(sql, [place]) { $0.data(0) }) ?? []).compactMap { try? JSONDecoder().decode(Parcel.self, from: $0) }
    }

    func parcel(_ place: String, _ asset: String) -> Parcel? {
        ((try? base.rows("SELECT data FROM parcel WHERE place=? AND asset=?", [place, asset]) { $0.data(0) }) ?? []).first.flatMap { try? JSONDecoder().decode(Parcel.self, from: $0) }
    }

    func put(_ p: Parcel, tile: Data? = nil) throws {
        let data = try JSONEncoder().encode(p)
        if let tile {
            try base.run("INSERT OR REPLACE INTO parcel VALUES(?,?,?,?,?)", [p.place, p.asset.id, data, tile, p.sent])
        } else {
            try base.run("UPDATE parcel SET data=?, ready=? WHERE place=? AND asset=?", [data, p.sent, p.place, p.asset.id])
        }
    }

    func tile(_ place: String, _ asset: String) -> Data { ((try? base.rows("SELECT tile FROM parcel WHERE place=? AND asset=?", [place, asset]) { $0.data(0) }) ?? []).first ?? Data() }
    func unpack(_ place: String, _ asset: String) throws { try base.run("DELETE FROM parcel WHERE place=? AND asset=?", [place, asset]) }

    // MARK: 작은 기록

    func note(_ k: String) -> String? { ((try? base.rows("SELECT v FROM note WHERE k=?", [k]) { $0.text(0) }) ?? []).first }
    /// head 로 시작하는 것들. 돌려주는 이름에서는 head 를 뺀다.
    func notes(_ head: String) -> [String: String] {
        let n = head.count, all = (try? base.rows("SELECT k, v FROM note WHERE k>=? AND k<?", [head, head + "\u{10FFFF}"]) { (String($0.text(0).dropFirst(n)), $0.text(1)) }) ?? []
        return Dictionary(all, uniquingKeysWith: { a, _ in a })
    }
    func note(_ k: String, _ v: String?) {
        if let v { try? base.run("INSERT OR REPLACE INTO note VALUES(?,?)", [k, v]) } else { try? base.run("DELETE FROM note WHERE k=?", [k]) }
    }

    /// 보관할 곳 하나에 대한 것을 모두 잊는다. 보관한 파일은 그대로 있다.
    func forget(_ place: String) throws {
        try base.together {
            for t in ["photo", "mark", "seen", "kept", "parcel"] { try base.run("DELETE FROM \(t) WHERE place=?", [place]) }
            try base.run("DELETE FROM note WHERE k LIKE ?", [place + "|%"])
        }
    }
}
