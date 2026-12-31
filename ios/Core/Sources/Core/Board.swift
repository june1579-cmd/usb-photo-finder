import Foundation

/// 달마다 나눈 바둑판의 셈. 사진이 몇만 장이어도 칸의 자리를 바로 알아낸다.
struct Board: Equatable {
    static let gap: CGFloat = 2
    let counts: [Int]                    // 토막(달)마다 몇 장인지
    let width: CGFloat
    let per: Int                         // 한 줄에 몇 장
    let head: CGFloat                    // 토막 이름의 높이. 나누지 않으면 0
    let side: CGFloat                    // 칸의 한 변. 늘 너비 안에 들어간다
    private let tops: [CGFloat]          // 토막이 시작하는 높이. 맨 뒤는 전체의 높이

    init(counts: [Int] = [], width: CGFloat = 0, per: Int = 1, head: CGFloat = 0) {
        let n = max(1, per), s = max(0, ((width - CGFloat(n - 1) * Board.gap) / CGFloat(n) * 3).rounded(.down) / 3)
        self.counts = counts; self.width = max(0, width); self.per = n; self.head = head; side = s
        var y: CGFloat = 0, t: [CGFloat] = [0]
        for c in counts { y += head + CGFloat((c + n - 1) / n) * (s + Board.gap); t.append(y) }
        tops = t
    }

    var height: CGFloat { tops[counts.count] }

    func frame(_ s: Int, _ i: Int) -> CGRect { CGRect(x: CGFloat(i % per) * (side + Board.gap), y: tops[s] + head + CGFloat(i / per) * (side + Board.gap), width: side, height: side) }

    /// 토막 이름의 자리. 그 토막을 보는 동안 화면의 맨 위(y)에 머물고, 다음 토막이 올라오면 밀려난다.
    func title(_ s: Int, _ y: CGFloat) -> CGRect { CGRect(x: 0, y: max(tops[s], min(y, tops[s + 1] - head)), width: width, height: head) }

    /// 이 높이에 있는 토막
    private func at(_ y: CGFloat) -> Int {
        var a = 0, b = counts.count - 1
        while a < b { let m = (a + b + 1) / 2; if tops[m] <= y { a = m } else { b = m - 1 } }
        return a
    }

    /// 두 높이 사이에 걸리는 토막들
    func parts(_ a: CGFloat, _ b: CGFloat) -> Range<Int> { counts.isEmpty || b < 0 || a > height ? 0..<0 : at(a)..<at(max(a, b)) + 1 }

    /// 토막 s 에서 두 높이 사이에 걸리는 칸들
    func items(_ s: Int, _ a: CGFloat, _ b: CGFloat) -> Range<Int> {
        let top = tops[s] + head, step = side + Board.gap
        guard side > 0, b >= top, a < tops[s + 1] else { return 0..<0 }
        let from = max(0, Int((a - top) / step)) * per, to = min(counts[s], (Int((b - top) / step) + 1) * per)
        return from < to ? from..<to : 0..<0
    }
}
