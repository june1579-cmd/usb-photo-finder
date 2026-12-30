import XCTest

final class WalkTests: XCTestCase {
    func testLaunch() { let a = XCUIApplication(); a.launch(); XCTAssertTrue(a.wait(for: .runningForeground, timeout: 30)) }
}
