import Foundation
import Network

/// 지금의 네트워크. Wi-Fi 인지 셀룰러인지, 같은 Wi-Fi 에 어떤 자리가 있을 수 있는지 안다.
final class Net: @unchecked Sendable {
    struct Now: Equatable, Sendable { var on = false; var cellular = false }
    private let monitor = NWPathMonitor()
    var changed: (@Sendable (Now) -> Void)?

    func start() {
        if Trial.cellular { changed?(Now(on: true, cellular: true)); return }
        monitor.pathUpdateHandler = { p in self.changed?(Now(on: p.status == .satisfied, cellular: p.usesInterfaceType(.cellular) && !p.usesInterfaceType(.wifi) && !p.usesInterfaceType(.wiredEthernet))) }
        monitor.start(queue: .global(qos: .utility))
    }

    /// 이 아이폰의 Wi-Fi 주소
    static func own() -> [UInt32] {
        var list: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&list) == 0 else { return [] }
        defer { freeifaddrs(list) }
        var out: [UInt32] = [], at = list
        while let i = at {
            defer { at = i.pointee.ifa_next }
            guard let a = i.pointee.ifa_addr, a.pointee.sa_family == UInt8(AF_INET), String(cString: i.pointee.ifa_name).hasPrefix("en"), i.pointee.ifa_flags & UInt32(IFF_UP) != 0 else { continue }
            let n = a.withMemoryRebound(to: sockaddr_in.self, capacity: 1) { UInt32(bigEndian: $0.pointee.sin_addr.s_addr) }
            if n >> 24 == 10 || n >> 20 == 0xAC1 || n >> 16 == 0xC0A8 { out.append(n) } // 집과 가게의 공유기가 주는 주소만
        }
        return out
    }

    /// 같은 Wi-Fi 에서 PC 가 있을 수 있는 자리들
    @Sendable static func neighbors(_ port: Int) async -> [String] {
        guard let me = own().first else { return [] }
        let near: UInt32 = me & 0xFFFF_FF00
        var out: [String] = []
        for i in UInt32(1)...254 where near | i != me {
            let a: UInt32 = near | i
            let parts: [UInt32] = [a >> 24, (a >> 16) & 255, (a >> 8) & 255, a & 255]
            out.append(parts.map(String.init).joined(separator: ".") + ":" + String(port))
        }
        return out
    }
}
