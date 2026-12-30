import XCTest
@testable import MoveBox

final class PhoneTests: XCTestCase {
    func testSay() {
        Lang.korean = true
        XCTAssertEqual(Say.size(0), "0B"); XCTAssertEqual(Say.size(1_234_567), "1MB"); XCTAssertEqual(Say.size(12_400_000_000), "12.4GB")
        XCTAssertEqual(Say.long(75), "1:15"); XCTAssertEqual(Say.long(3675), "1:01:15")
        XCTAssertEqual(Say.month(2026, 12), "2026년 12월")
    }
}
