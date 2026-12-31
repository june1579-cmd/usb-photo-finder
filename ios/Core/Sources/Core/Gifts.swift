import Foundation

/// PC 에서 이 아이폰으로 보낸 파일 하나.
struct Gift: Codable, Identifiable, Equatable, Sendable {
    var i: String            // 받아 갈 때 부르는 번호
    var n: String            // 이름
    var s: Int64             // 크기
    var t: Int64             // 고친 때(밀리초)
    var k: String            // photo, video, file
    var g: String?           // 같은 말이면 라이브 포토의 짝일 수 있다
    var id: String { i }
    var key: String { Names.inbox + i }

    /// 함께 넣을 것끼리 묶는다. 라이브 포토의 사진과 움직이는 부분은 한 벌이다.
    static func sets(_ all: [Gift]) -> [[Gift]] {
        var out: [[Gift]] = [], at: [String: Int] = [:]
        for x in all {
            guard let g = x.g, !g.isEmpty else { out.append([x]); continue }
            if let i = at[g], out[i].count == 1, out[i][0].k != x.k { out[i].append(x); out[i].sort { $0.k < $1.k } } else { at[g] = out.count; out.append([x]) }
        }
        return out
    }
}

extension Store {
    func news() async throws -> PCNews { try await ask("news", tries: 1, seconds: 8) }
    func gifts() async throws -> [Gift] { try await ask("inbox") }

    /// 넣은 것과 넣지 못한 것을 PC 에 알린다. 까닭: full, denied, bad
    func thank(done: [String], failed: [String: String] = [:]) async throws {
        struct Told: Encodable { var done: [String]; var failed: [String: String] }
        try await call("POST", path: "/x/inbox", body: try JSONEncoder().encode(Told(done: done, failed: failed)))
    }
}

// MARK: 드라이브의 모든 파일

/// 드라이브에 있는 파일 하나. 앱은 보고 가져가기만 한다.
struct DriveFile: Codable, Hashable, Identifiable, Sendable {
    var p: String            // 드라이브 안의 자리. 자료/영상.mp4
    var n: Int64
    var t: Int64             // 고친 때(초). 옮긴 사진은 찍은 때다
    var k: String            // photo, video, doc, audio, etc
    var id: String { p }
    var key: String { Names.drive + p }
    var name: String { String(p.split(separator: "/").last ?? "") }
    var folder: String { p.split(separator: "/").dropLast().joined(separator: "/") }
    var at: Date { Date(timeIntervalSince1970: Double(t)) }
    var ext: String { String(Names.split(name).ext.dropFirst()).uppercased() }
    var shows: Bool { k == "photo" || k == "video" }
    var note: FileNote { FileNote(k: key, n: n, h: String(t), r: k == "video" ? "video" : "photo") }
}

struct DriveFolder: Codable, Hashable, Identifiable, Sendable {
    var p: String
    var c: Int               // 안에 든 파일의 수
    var n: Int64
    var t: Int64
    var id: String { p }
    var name: String { String(p.split(separator: "/").last ?? "") }
}

struct DrivePage: Codable, Sendable {
    var v: Int64             // 목록이 바뀌면 달라진다
    var busy: Bool           // 드라이브를 살피는 중
    var seen: Int
    var total: Int
    var bytes: Int64
    var counts: [String: Int]
    var folders: [DriveFolder]
    var items: [DriveFile]
    var gone: Bool
}

/// 무엇을 어떤 순서로 볼지.
struct DriveAsk: Equatable, Hashable, Sendable {
    var kind = ""            // 빈 글이면 모두
    var area = ""            // moved: 휴대폰에서 옮긴 것, rest: 그 밖
    var dir = ""
    var tree = false         // 폴더별로
    var find = ""
    var sort = "date"        // date, name, size, kind
    var up = false

    func query(from: Int, most: Int) -> [String: String] {
        var q = ["sort": sort, "from": String(from), "most": String(most)]
        if !kind.isEmpty { q["kind"] = kind }
        if !area.isEmpty { q["where"] = area }
        if tree { q["tree"] = "1"; q["dir"] = dir }
        if !find.isEmpty { q["find"] = find }
        if up { q["up"] = "1" }
        return q
    }
}

extension Store {
    func drive(_ a: DriveAsk, from: Int, most: Int) async throws -> DrivePage { try await ask("drive", query: a.query(from: from, most: most), seconds: 30) }
}

// MARK: 사진의 분류와 정렬

enum ShotOrder: String, CaseIterable, Sendable { case new, old, big, small, name }
enum ShotKind: String, CaseIterable, Sendable { case all, photo, video, live, fav }

extension Array where Element == Shot {
    /// 고른 종류만, 고른 순서로. 받는 목록은 새것부터 줄 서 있다.
    func arranged(_ kind: ShotKind, _ order: ShotOrder) -> [Shot] {
        var out = self
        switch kind {
        case .all: break
        case .photo: out = filter { $0.kind != 1 }
        case .video: out = filter { $0.kind == 1 }
        case .live: out = filter { $0.kind == 2 }
        case .fav: out = filter(\.fav)
        }
        switch order {
        case .new: return out
        case .old: return out.reversed()
        case .big: return out.enumerated().sorted { ($1.element.size, $0.offset) < ($0.element.size, $1.offset) }.map(\.element)
        case .small: return out.enumerated().sorted { ($0.element.size, $0.offset) < ($1.element.size, $1.offset) }.map(\.element)
        case .name: return out.map { (Names.rank($0.name), $0) }.enumerated().sorted { ($0.element.0, $0.offset) < ($1.element.0, $1.offset) }.map(\.element.1)
        }
    }
}
