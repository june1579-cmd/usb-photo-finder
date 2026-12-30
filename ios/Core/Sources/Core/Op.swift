import Foundation

// 기록장: 사진의 목록, 즐겨찾기, 앨범, 휴지통은 작은 파일로 하나씩 덧붙여 적는다. 고치지 않고 덧붙이기만 하므로 여러 기기가 함께 써도 서로 지우지 않는다.
// 같은 것에 대한 기록이 여럿이면 가장 나중 것이 맞다. PC 의 무브박스도 같은 모양을 읽고 쓴다. 규격은 docs/store.md 에 있다.

/// 사진 한 장을 이루는 파일 하나.
struct FileNote: Codable, Hashable, Sendable {
    var k: String            // 이름(key)
    var n: Int64             // 크기
    var h: String?           // SHA-256
    var r: String            // photo, video, live, edited, editedvideo, raw
}

/// 작은 사진이 든 자리. 여러 장을 한 파일에 이어 적는다.
struct TileNote: Codable, Hashable, Sendable {
    var k: String
    var a: Int64
    var n: Int64
}

/// 기록 한 줄.
struct Op: Codable, Equatable, Sendable {
    var o: String            // photo, fav, trash, gone, album, album-gone, in
    var id = ""
    var album = ""
    var on = false
    var at: Int64
    var name = ""
    var taken: Int64 = 0
    var tz = 0
    var kind = 0             // 0 사진, 1 동영상, 2 라이브 포토
    var w = 0
    var h = 0
    var secs = 0.0
    var files: [FileNote] = []
    var thumb: TileNote?
    var by = ""

    init(_ o: String, _ id: String = "", at: Int64) { self.o = o; self.id = id; self.at = at }

    enum CodingKeys: String, CodingKey { case o, id, album, on, at, name, taken, tz, kind, w, h, secs, files, thumb, by }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        o = try c.decode(String.self, forKey: .o)
        at = try c.decode(Int64.self, forKey: .at)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        album = try c.decodeIfPresent(String.self, forKey: .album) ?? ""
        on = try c.decodeIfPresent(Bool.self, forKey: .on) ?? false
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        taken = try c.decodeIfPresent(Int64.self, forKey: .taken) ?? 0
        tz = try c.decodeIfPresent(Int.self, forKey: .tz) ?? 0
        kind = try c.decodeIfPresent(Int.self, forKey: .kind) ?? 0
        w = try c.decodeIfPresent(Int.self, forKey: .w) ?? 0
        h = try c.decodeIfPresent(Int.self, forKey: .h) ?? 0
        secs = try c.decodeIfPresent(Double.self, forKey: .secs) ?? 0
        files = try c.decodeIfPresent([FileNote].self, forKey: .files) ?? []
        thumb = try c.decodeIfPresent(TileNote.self, forKey: .thumb)
        by = try c.decodeIfPresent(String.self, forKey: .by) ?? ""
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(o, forKey: .o)
        try c.encode(at, forKey: .at)
        if !id.isEmpty { try c.encode(id, forKey: .id) }
        if !album.isEmpty { try c.encode(album, forKey: .album) }
        if on { try c.encode(on, forKey: .on) }
        if !name.isEmpty { try c.encode(name, forKey: .name) }
        if taken != 0 { try c.encode(taken, forKey: .taken) }
        if tz != 0 { try c.encode(tz, forKey: .tz) }
        if kind != 0 { try c.encode(kind, forKey: .kind) }
        if w != 0 { try c.encode(w, forKey: .w) }
        if h != 0 { try c.encode(h, forKey: .h) }
        if secs != 0 { try c.encode(secs, forKey: .secs) }
        if !files.isEmpty { try c.encode(files, forKey: .files) }
        if let thumb { try c.encode(thumb, forKey: .thumb) }
        if !by.isEmpty { try c.encode(by, forKey: .by) }
    }

    func file(_ roles: String...) -> FileNote? {
        for r in roles { if let f = files.first(where: { $0.r == r }) { return f } }
        return nil
    }
}

/// 기록 파일 하나. ops 가운데 이 판이 모르는 것은 건너뛴다.
struct Sheet: Codable, Sendable {
    struct Maybe: Codable, Sendable {
        var op: Op?
        init(_ op: Op) { self.op = op }
        init(from decoder: Decoder) throws { op = try? Op(from: decoder) }
        func encode(to encoder: Encoder) throws { try op?.encode(to: encoder) }
    }
    var v = 1
    var device: String
    var ops: [Maybe]

    init(device: String, ops: [Op]) { self.device = device; self.ops = ops.map(Maybe.init) }
    var known: [Op] { ops.compactMap(\.op) }
}

extension Date { var ms: Int64 { Int64((timeIntervalSince1970 * 1000).rounded()) } }
