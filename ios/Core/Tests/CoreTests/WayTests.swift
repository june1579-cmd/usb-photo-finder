import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import XCTest
@testable import Core

/// 케이블과 Wi-Fi 사이를 오가고, PC 가 옮기는 동안 기다리고, PC 에서 보낸 것을 받는다.
final class WayTests: XCTestCase {
    /// 자리마다 어느 PC 가 대답하는지 정해 두는 가짜 네트워크.
    private actor World: Wire {
        var alive: [String: String] = [:]   // host:port → PC 의 번호
        var asked: [String: Int] = [:]
        var slow: Set<String> = []
        func set(_ at: String, _ id: String?) { alive[at] = id }
        func stall(_ at: String) { slow.insert(at) }
        func count(_ at: String) -> Int { asked[at] ?? 0 }
        func send(_ r: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) {
            let at = "\(r.url!.host!):\(r.url!.port ?? 443)"
            asked[at, default: 0] += 1
            if slow.contains(at) { try await Task.sleep(nanoseconds: UInt64(r.timeoutInterval * 1e9)); throw URLError(.timedOut) }
            guard let id = alive[at] else { throw URLError(.cannotConnectToHost) }
            return (Data(id.utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
        func save(_ r: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse { throw URLError(.timedOut) }
        func load(_ r: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) { throw URLError(.timedOut) }
    }
    private final class Plug: @unchecked Sendable { private let lock = NSLock(); private var u: URL?; var door: URL? { get { lock.withLock { u } } set { lock.withLock { u = newValue } } } }

    private func pc() -> Place { var p = Place(id: "abc", kind: .pc, name: "PC"); p.at = ["192.168.0.9:28460"]; p.outside = "https://pc.ts.net"; return p }

    func testCable() async throws {
        let w = World(), plug = Plug(), r = Route(pc(), wire: w, cable: { plug.door })
        await w.set("192.168.0.9:28460", "abc"); await w.set("127.0.0.1:5001", "abc"); await w.set("127.0.0.1:5002", "abc")
        var u = try await r.base(), way = await r.way; XCTAssertEqual(u.host, "192.168.0.9"); XCTAssertEqual(way, .near)

        plug.door = URL(string: "https://127.0.0.1:5001") // 꽂으면 바로 케이블로
        let all = try await withThrowingTaskGroup(of: URL.self) { g in for _ in 0..<12 { g.addTask { try await r.base() } }; var o: [URL] = []; for try await x in g { o.append(x) }; return o }
        XCTAssertTrue(all.allSatisfy { $0.port == 5001 }); way = await r.way; XCTAssertEqual(way, .cable)
        var near = await r.near; XCTAssertTrue(near)
        let knocks = await w.count("127.0.0.1:5001"); XCTAssertEqual(knocks, 1, "한꺼번에 불러도 한 번만 두드린다")

        plug.door = nil // 빼면 Wi-Fi 로
        let still = await r.still(); XCTAssertFalse(still)
        u = try await r.base(); XCTAssertEqual(u.host, "192.168.0.9"); way = await r.way; XCTAssertEqual(way, .near)

        plug.door = URL(string: "https://127.0.0.1:5002") // 다시 꽂으면 문의 번호가 달라진다
        u = try await r.base(); XCTAssertEqual(u.port, 5002)
        await r.lost(); u = try await r.base(); XCTAssertEqual(u.port, 5002) // 한 번 끊겨도 케이블을 먼저 본다

        // Wi-Fi 가 없어도 케이블이면 된다
        await w.set("192.168.0.9:28460", nil); await r.lost()
        u = try await r.base(); XCTAssertEqual(u.port, 5002); near = await r.near; XCTAssertTrue(near)
    }

    /// 케이블 너머가 다른 PC 이거나 대답이 없으면 Wi-Fi 를 쓰고, 쉼 없이 두드리지 않는다.
    func testOtherPC() async throws {
        for quiet in [false, true] {
            let w = World(), plug = Plug(), r = Route(pc(), wire: w, cable: { plug.door })
            await w.set("192.168.0.9:28460", "abc"); await w.set("127.0.0.1:5001", "남의 PC")
            if quiet { await w.stall("127.0.0.1:5001") }
            plug.door = URL(string: "https://127.0.0.1:5001")
            let began = Date()
            for _ in 0..<5 { let u = try await r.base(); XCTAssertEqual(u.host, "192.168.0.9") }
            XCTAssertLessThan(Date().timeIntervalSince(began), 5)
            let knocks = await w.count("127.0.0.1:5001"); XCTAssertEqual(knocks, 1)
            let way = await r.way; XCTAssertEqual(way, .near)
        }
    }

    /// 웹하드는 케이블과 상관이 없다.
    func testHub() async throws {
        var p = Place(id: "s3:x/y", kind: .s3, name: "NAS"); p.at = ["https://nas.example.com"]
        let r = Route(p, wire: World(), cable: { XCTFail("웹하드인데 케이블을 봄"); return nil }), u = try await r.base(), way = await r.way
        XCTAssertEqual(u.host, "nas.example.com"); XCTAssertNil(way)
    }

    private var ctl: URL? { ProcessInfo.processInfo.environment["MB_CTL"].map { URL(fileURLWithPath: $0) } }

    /// PC 가 케이블로 옮기는 동안에는 기다렸다가, 끝나면 남은 것만 보낸다.
    func testHold() async throws {
        let p = try await Servers.pc()
        guard let ctl else { throw XCTSkip("PC 에 일을 시킬 수 없음") }
        let hold = ctl.appendingPathComponent("hold"), src = FakeSource(), r = try Rig(p, source: src, device: "wait")
        defer { try? FileManager.default.removeItem(at: hold) }
        try await r.library.refresh()
        var list = src.fill(6, from: 7000)
        src.files["BIG"] = [(role: "video", name: "IMG_7999.MOV", data: FakeSource.noise(5 << 20, 77))]
        list.append(Asset(id: "BIG", mod: 1, taken: 1_798_500_000_000, zone: 9 * 3600, kind: 1, w: 1920, h: 1080, secs: 3, fav: false, name: "IMG_7999.MOV"))
        FileManager.default.createFile(atPath: hold.path, contents: nil)
        for _ in 0..<50 { if try await r.library.store.news().moving { break }; try await Task.sleep(nanoseconds: 100_000_000) }
        await r.keeper.look(list); await r.keeper.start(); await r.keeper.finish()
        var s = await r.keeper.status
        XCTAssertEqual(s.trouble, .busy); XCTAssertEqual(s.kept, 0)
        let i = try await r.library.store.info(); XCTAssertEqual(i.moving, true)
        try FileManager.default.removeItem(at: hold)
        for _ in 0..<50 { if try await !r.library.store.news().moving { break }; try await Task.sleep(nanoseconds: 100_000_000) }
        await r.keeper.start(); await r.keeper.finish()
        s = await r.keeper.status
        XCTAssertNil(s.trouble); XCTAssertEqual(s.kept, list.count); XCTAssertEqual(s.skipped, 0)
        let keys = try await r.library.store.all(Names.photos).map(\.key).filter { $0.contains("IMG_70") || $0.contains("IMG_7999") }
        XCTAssertEqual(keys.count, Set(list.flatMap { a in src.files[a.id]!.map { a.id + $0.role } }).count, "\(keys)")
        try await r.library.erase(list.compactMap { r.library.book.kept(r.library.id, $0.id)?.photo })
    }

    /// 차례를 기다리다 돌아온 것은 새 주소로 다시 맡긴다. 하나가 끊겨 멈췄다가 다른 것이 닿으면, 멈춘 것까지 저절로 이어진다.
    func testReturned() async throws {
        let p = try await Servers.pc(), src = FakeSource(), r = try Rig(p, source: src, device: "back")
        try await r.library.refresh()
        let list = src.fill(9, from: 7200)
        final class Seen: @unchecked Sendable { let lock = NSLock(); var once: Set<String> = [], bad = 0, first: String? }
        let seen = Seen()
        r.carrier.back = { t in seen.lock.withLock { seen.once.insert(t).inserted } } // 모두 한 번씩 돌아온다
        r.carrier.cut = { t, _ in seen.lock.withLock { // 하나는 네 번 끊긴다
            guard seen.once.contains(t) else { return false }
            if seen.first == nil { seen.first = t }
            guard seen.first == t, seen.bad < 4 else { return false }
            seen.bad += 1
            return true
        } }
        r.carrier.late = { _ in 0.8 }
        await r.keeper.look(list); await r.keeper.start()
        for _ in 0..<150 { if await r.keeper.status.kept == list.count { break }; try await Task.sleep(nanoseconds: 100_000_000) }
        let s = await r.keeper.status
        XCTAssertEqual(seen.bad, 4); XCTAssertNil(s.trouble); XCTAssertEqual(s.kept, list.count); XCTAssertEqual(s.skipped, 0)
        XCTAssertEqual(try FileManager.default.contentsOfDirectory(atPath: r.box.path).count, 0)
        try await r.library.erase(list.compactMap { r.library.book.kept(r.library.id, $0.id)?.photo })
    }

    /// PC 가 앱의 사용 허가를 연장하면 그 기한을 알려 준다. 모르면 비어 있고, 옛 판의 PC 는 아예 말하지 않는다.
    func testSigned() async throws {
        let p = try await Servers.pc(), s = Store(p, wire: PlainWire(), device: "시험", model: "iPhone14,2")
        guard let ctl else { throw XCTSkip("PC 에 일을 시킬 수 없음") }
        var i = try await s.info(), n = try await s.news(); XCTAssertNil(i.signed); XCTAssertNil(n.signed)
        let f = ctl.appendingPathComponent("signed"); defer { try? FileManager.default.removeItem(at: f) }
        try Data("app.movebox.personal.ABCDE12345 1798700000\n".utf8).write(to: f, options: .atomic)
        let want = PCInfo.Signed(app: "app.movebox.personal.ABCDE12345", until: 1_798_700_000, auto: true)
        i = try await s.info(); n = try await s.news(); XCTAssertEqual(i.signed, want); XCTAssertEqual(n.signed, want)
        let old = try JSONDecoder().decode(PCNews.self, from: Data(#"{"inbox":0,"moving":false,"indexed":3,"waiting":0,"away":false}"#.utf8)); XCTAssertNil(old.signed)
    }

    /// PC 에서 보낸 것을 받고, 드라이브의 모든 파일을 본다.
    func testGifts() async throws {
        let p = try await Servers.pc()
        guard let ctl else { throw XCTSkip("PC 에 일을 시킬 수 없음") }
        let s = Store(p, wire: PlainWire(), device: "시험", model: "iPhone14,2"), dir = ctl.appendingPathComponent("보낼 것")
        _ = try await s.info()
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let want = ["바다.HEIC": FakeSource.noise(9000, 1), "바다.MOV": FakeSource.noise(400_000, 2), "안내문 (최종).pdf": FakeSource.noise(700, 3)]
        for (n, d) in want { try d.write(to: dir.appendingPathComponent(n)) }
        try Data((dir.path + "\n").utf8).write(to: ctl.appendingPathComponent("send"), options: .atomic)
        for _ in 0..<50 { if try await s.news().inbox == 3 { break }; try await Task.sleep(nanoseconds: 100_000_000) }
        let list = try await s.gifts(), sets = Gift.sets(list)
        XCTAssertEqual(list.count, 3); XCTAssertEqual(Set(sets.map(\.count)), [1, 2]); XCTAssertEqual(sets.first { $0.count == 2 }?.map(\.k), ["photo", "video"])
        for g in list {
            let f = FileManager.default.temporaryDirectory.appendingPathComponent(Names.random(4))
            try await s.fetch(g.key, to: f)
            XCTAssertEqual(try Data(contentsOf: f), want[g.n.precomposedStringWithCanonicalMapping], g.n); XCTAssertEqual(g.s, Int64(want[g.n]?.count ?? 0))
        }
        try await s.thank(done: [list[0].i, list[1].i], failed: [list[2].i: "full"])
        let news = try await s.news(); XCTAssertEqual(news.inbox, 0)

        let name = "drive-\(Names.random(3))"
        try await s.write("files/\(name)/노래 10.mp3", Data("a".utf8)); try await s.write("files/\(name)/노래 2.mp3", Data("bb".utf8)); try await s.write("files/\(name)/계약서.pdf", Data("ccc".utf8))
        var ask = DriveAsk(); ask.find = "노래"; ask.sort = "name"; ask.up = true
        var page = try await s.drive(ask, from: 0, most: 100)
        for _ in 0..<200 where page.items.count < 2 || page.busy { try await Task.sleep(nanoseconds: 200_000_000); page = try await s.drive(ask, from: 0, most: 100) }
        XCTAssertEqual(page.items.map(\.name), ["노래 2.mp3", "노래 10.mp3"]); XCTAssertEqual(page.items.first?.k, "audio"); XCTAssertEqual(page.items.first?.ext, "MP3")
        let song = try XCTUnwrap(page.items.first), read = try await s.read(song.key); XCTAssertEqual(read, Data("bb".utf8))
        do { try await s.write(song.key, Data("x".utf8)); XCTFail("드라이브에 적음") } catch {}
        do { try await s.remove([song.key]); XCTFail("드라이브의 것을 지움") } catch {}
        do { try await s.drop("drive/"); XCTFail("드라이브를 통째로 지움") } catch {}
        let after = try await s.read(song.key); XCTAssertEqual(after, Data("bb".utf8), "앱에서 드라이브의 것을 지울 수 있음")
        ask = DriveAsk(); ask.tree = true
        page = try await s.drive(ask, from: 0, most: 100); XCTAssertTrue(page.folders.contains { $0.name == "무브박스" }, "\(page.folders)")
        try await s.drop("files/\(name)/")
    }

    /// 저절로 하는 일은 셀룰러를 쓰지 않게 표시해 부른다. 손으로 누른 일은 그대로다.
    func testThrift() async throws {
        actor Ear: Wire {
            var heard: [Bool] = []
            func send(_ r: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) { heard.append(r.allowsCellularAccess); return (Data(), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!) }
            func save(_ r: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse { heard.append(r.allowsCellularAccess); return HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)! }
            func load(_ r: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) { throw URLError(.timedOut) }
        }
        final class Flag: @unchecked Sendable { var on = false }
        var p = Place(id: "s3:x/y", kind: .s3, name: "NAS"); p.at = ["https://nas.example.com"]; p.key = "k"; p.secret = "s"
        let e = Ear(), f = Flag(), hand = Store(p, wire: e, device: "d", model: "m"), own = hand.automatic { f.on }, to = FileManager.default.temporaryDirectory.appendingPathComponent(Names.random(4))
        try await hand.write("a", Data()); try await own.write("a", Data()); try await own.fetch("a", to: to); f.on = true; try await own.write("a", Data())
        let h = await e.heard; XCTAssertEqual(h, [true, false, false, true])
    }

    func testNotes() throws {
        let b = try Book(Base(":memory:"))
        b.note("p|gift|A/L0/001", "1"); b.note("p|gift|가", "2"); b.note("p|got|x", "3"); b.note("q|gift|z", "4")
        XCTAssertEqual(b.notes("p|gift|"), ["A/L0/001": "1", "가": "2"])
        try b.forget("p"); XCTAssertEqual(b.notes("p|gift|"), [:]); XCTAssertEqual(b.notes("q|gift|"), ["z": "4"])
    }

    func testArranged() {
        func shot(_ id: String, _ name: String, _ kind: Int, _ size: Int64, _ fav: Bool = false) -> Shot { Shot(id: id, at: 0, name: name, taken: 0, tz: 0, kind: kind, w: 0, h: 0, secs: 0, tile: nil, fav: fav, trashed: 0, size: size) }
        let l = [shot("a", "IMG_10.HEIC", 0, 5), shot("b", "img_2.MOV", 1, 90, true), shot("c", "IMG_1.HEIC", 2, 5), shot("d", "바다.JPG", 0, 1)]
        func ids(_ k: ShotKind, _ o: ShotOrder) -> String { l.arranged(k, o).map(\.id).joined() }
        XCTAssertEqual(ids(.all, .new), "abcd"); XCTAssertEqual(ids(.all, .old), "dcba"); XCTAssertEqual(ids(.all, .big), "bacd"); XCTAssertEqual(ids(.all, .small), "dacb"); XCTAssertEqual(ids(.all, .name), "cbad")
        XCTAssertEqual(ids(.photo, .new), "acd"); XCTAssertEqual(ids(.video, .new), "b"); XCTAssertEqual(ids(.live, .new), "c"); XCTAssertEqual(ids(.fav, .new), "b")
        let many = (0..<60_000).map { shot("\($0)", "IMG_\($0 * 7919 % 60_000).HEIC", $0 % 3, Int64($0 * 31 % 9973)) }, began = Date()
        let sorted = many.arranged(.all, .name)
        XCTAssertEqual(sorted.first?.name, "IMG_0.HEIC"); XCTAssertEqual(sorted.last?.name, "IMG_59999.HEIC")
        print("[측정] 6만 장 이름순 \(String(format: "%.2f", Date().timeIntervalSince(began)))초")
    }
}
