import XCTest
@testable import Core

final class BoardTests: XCTestCase {
    /// 셈으로 알아낸 칸이 하나씩 다 견주어 본 것과 같아야 한다.
    func testBoard() {
        for (counts, width, per, head) in [([5, 1, 40, 3, 17], 390.0, 4, 40.0), ([1], 390, 1, 40), ([300], 320.5, 10, 0), ([7, 7, 7], 844, 14, 40), ([12], 390, 1, 0), ([], 390, 4, 40), ([4], 0, 4, 40)] as [([Int], CGFloat, Int, CGFloat)] {
            let b = Board(counts: counts, width: width, per: per, head: head)
            XCTAssertLessThanOrEqual(CGFloat(per) * b.side + CGFloat(per - 1) * Board.gap, max(width, CGFloat(per - 1) * Board.gap) + 0.001) // 칸이 화면보다 넓어지지 않는다
            var last: CGFloat = 0
            for (s, n) in counts.enumerated() {
                XCTAssertEqual(b.title(s, -100).minY, last, accuracy: 0.001); XCTAssertEqual(b.title(s, 1e9).maxY <= b.height, true)
                for i in 0..<n { let f = b.frame(s, i); XCTAssertGreaterThanOrEqual(f.minY, last + head - 0.001); if b.side > 0 { XCTAssertLessThanOrEqual(f.maxX, width + 0.001) } }
                last = b.title(s, 1e9).maxY
            }
            guard b.side > 0 else { XCTAssertTrue(counts.isEmpty || width == 0); XCTAssertEqual(b.items(0, 0, 0).isEmpty, true, "빈 판"); continue }
            for y in stride(from: -200.0, to: Double(b.height) + 200, by: 37.3) {
                let a = CGFloat(y), z = a + 700, parts = b.parts(a, z)
                for (s, n) in counts.enumerated() {
                    let want = (0..<n).filter { let f = b.frame(s, $0); return f.maxY > a && f.minY < z }
                    let got = parts.contains(s) ? Array(b.items(s, a, z)) : []
                    XCTAssertTrue(Set(want).isSubset(of: got), "\(counts) \(per) \(a) \(s): 보여야 할 칸이 빠짐")
                    XCTAssertLessThanOrEqual(got.count, want.count + per * 2, "너무 많이 만듦")
                }
                if a >= 0, a < b.height { let s = b.parts(a, a).lowerBound, t = b.title(s, a); XCTAssertTrue(t.minY <= a + 0.001 && t.maxY >= min(a, b.title(s, 1e9).minY), "지금 보는 달의 이름이 맨 위에 없음") }
            }
        }
        let b = Board(counts: Array(repeating: 400, count: 150), width: 390, per: 4, head: 40), began = Date() // 6만 장
        var n = 0
        for k in 0..<20_000 { let y = CGFloat(k * 71 % Int(b.height)); for s in b.parts(y, y + 844) { n += b.items(s, y, y + 844).count } }
        XCTAssertGreaterThan(n, 0); XCTAssertLessThan(Date().timeIntervalSince(began), 4)
    }

    /// 내용이 같은 연락처는 내보낼 때 붙는 줄이 달라도 같은 것으로 본다. 접힌 줄도 함께 빼고, 사진과 번호는 남긴다.
    func testSteadyCard() {
        func card(_ made: String, _ color: String, _ tel: String = "010") -> Card { Card(id: "a", name: "파도", vcard: "BEGIN:VCARD\r\nPRODID:-//Apple//\(made)//EN\r\nN:신;파도;;;\r\nX-IMAGE-BACKGROUND-COLORS-DATA:\(color)\r\n \(color)b\r\nPHOTO;ENCODING=b:abc\r\n def\r\nTEL:\(tel)\r\nREV:\(made)\r\nEND:VCARD\r\n") }
        XCTAssertEqual(card("26", "x").sum, card("27", "y").sum)
        XCTAssertNotEqual(card("26", "x").sum, card("26", "x", "011").sum)
        XCTAssertEqual(Card.steady(card("1", "z").vcard), "BEGIN:VCARD\nN:신;파도;;;\nPHOTO;ENCODING=b:abc\n def\nTEL:010\nEND:VCARD")
    }
}
