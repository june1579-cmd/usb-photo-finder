import XCTest
@testable import Core

final class PeopleTests: XCTestCase {
    func testLost() {
        let a = Card(id: "1", name: "가", vcard: "BEGIN:VCARD\r\nVERSION:3.0\r\nREV:1\r\nFN:가\r\nEND:VCARD"), b = Card(id: "2", name: "나", vcard: "FN:나"), c = Card(id: "3", name: "다", vcard: "FN:다")
        var a2 = a; a2.vcard = "BEGIN:VCARD\nVERSION:3.0\nREV:2\nFN:가\nEND:VCARD"
        XCTAssertEqual(a.sum, a2.sum)
        var b2 = b; b2.vcard = "FN:나나"
        var c2 = c; c2.id = "다른 번호"
        let r = Snapshot.lost([a, b, c], [a2, b2], \.sum); XCTAssertEqual(r.missing, [c]); XCTAssertEqual(r.changed, [b])
        let q = Snapshot.lost([a, b, c], [a2, b, c2], \.sum); XCTAssertEqual(q.missing, []); XCTAssertEqual(q.changed, [])
    }

    func testDays() {
        XCTAssertEqual(Days.folder("iPhone 13 Pro ab12", Date(timeIntervalSince1970: 1_798_543_800), zone: TimeZone(secondsFromGMT: 9 * 3600)!), "people/iPhone 13 Pro ab12/2026-12-29 2030/")
        let list = (0..<100).map { i in Days.folder("x", Date(timeIntervalSince1970: 1_798_543_800 - Double(i) * 86400), zone: TimeZone(secondsFromGMT: 0)!) }
        let out = Days.extra(list)
        XCTAssertFalse(out.contains(list[0])); XCTAssertFalse(out.contains(list[29])); XCTAssertEqual(100 - out.count, 32) // 요즘 서른 번, 그리고 10월과 9월에 하나씩
    }

    /// 다른 프로그램이 읽을 수 있는지 보려고 파일로 남긴다(tools/check_ics.py).
    func testICS() throws {
        var e = Plan(id: "e1", title: "아이들 백일; 가족, 모임\\", box: "가족", start: 1_806_300_000_000, end: 1_806_303_600_000)
        e.place = "부산 해운대구"; e.note = "첫 줄\n둘째 줄 " + String(repeating: "길게 적은 메모 ", count: 20); e.alarms = [-3600, 0]
        e.rules = [Rule(every: "MONTHLY", gap: 2, until: 1_830_000_000_000, days: ["2TU", "-1FR"])]
        var d = Plan(id: "e2", title: "하루 종일", box: "일", start: 1_798_470_000_000, end: 1_798_556_399_000); d.allDay = true; d.zone = "Asia/Seoul"
        var t = Plan(id: "t1", title: "왁스 주문", box: "가게", start: nil, end: 1_798_556_400_000); t.done = true; t.doneAt = 1_798_543_800_000; t.weight = 1
        let s = Snapshot(device: "x", at: 1_798_543_800_000, events: [e, d], chores: [t]), text = s.ics(todo: false)
        for l in text.components(separatedBy: "\r\n") { XCTAssertLessThanOrEqual(l.utf8.count, 75) }
        XCTAssertTrue(text.contains("DTSTART;VALUE=DATE:20261229")); XCTAssertTrue(text.contains("DTEND;VALUE=DATE:20261230"))
        if let dir = ProcessInfo.processInfo.environment["MB_ICS"] { try text.write(toFile: dir + "/a.ics", atomically: true, encoding: .utf8); try s.ics(todo: true).write(toFile: dir + "/b.ics", atomically: true, encoding: .utf8) }
        let back = try JSONDecoder().decode(Snapshot.self, from: JSONEncoder().encode(s)); XCTAssertEqual(back.sum, s.sum); XCTAssertEqual(back.events, s.events)
    }
}
