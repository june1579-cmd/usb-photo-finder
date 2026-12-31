import Foundation

/// 가상 아이폰에서 시험할 때만 쓰는 스위치. 보통은 아무 일도 하지 않는다.
enum Trial {
    private static func value(_ k: String) -> String? { UserDefaults.standard.volatileDomain(forName: UserDefaults.argumentDomain)[k] as? String }

    static var tab: Int? { value("mbTab").flatMap(Int.init) }

    /// -mbCell YES 로 켜면 셀룰러뿐인 것처럼 한다.
    static var cellular: Bool { value("mbCell") == "YES" }

    /// -mbDrop <파일> 로 켜면 다른 앱의 공유 단추에서 넘겨받은 것처럼 한다.
    static var drop: URL? {
        guard let p = value("mbDrop"), !p.isEmpty else { return nil }
        let to = FileManager.default.temporaryDirectory.appending(path: URL(fileURLWithPath: p).lastPathComponent)
        try? FileManager.default.removeItem(at: to)
        return (try? FileManager.default.copyItem(atPath: p, toPath: to.path)) == nil ? nil : to
    }

    /// -mbFresh YES 로 켜면 처음 설치한 것처럼 비우고 시작한다.
    static func start() {
        guard value("mbFresh") == "YES" else { return }
        try? FileManager.default.removeItem(at: URL.applicationSupportDirectory.appending(path: "MoveBox"))
    }
}
