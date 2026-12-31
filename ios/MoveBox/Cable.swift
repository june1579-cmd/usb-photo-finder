import Foundation
import Network

/// 케이블로 PC 와 이야기하는 길.
///
/// 케이블 너머로 먼저 말을 걸 수 있는 것은 PC 뿐이다. 그래서 앱이 창구를 열어 두면 PC 의 무브박스가 줄을 몇 개 미리 이어 둔다.
/// 앱이 PC 를 부를 때는 앱 안에 있는 문으로 나가고, 그 말이 미리 이어 둔 줄 하나를 타고 그대로 흘러간다.
/// 말은 앱과 PC 사이에서 이미 암호화되어 있고 PC 의 지문도 똑같이 확인한다. 다른 컴퓨터에 꽂아도 새는 것이 없다.
final class Cable: @unchecked Sendable {
    static let ports: [UInt16] = [28471, 28472, 28473] // PC 쪽(internal/apple/cable.go)과 같아야 한다
    private static let piece = 256 << 10

    /// PC 가 이어 둔 줄 하나. 쓰기 전부터 듣고 있어야 케이블이 빠진 것을 안다.
    private final class Line {
        let c: NWConnection
        var caller: NWConnection?
        var over = false
        init(_ c: NWConnection) { self.c = c }
    }

    private let lane = DispatchQueue(label: "movebox.cable", qos: .userInitiated)
    private var outer: NWListener?               // PC 가 두드리는 창구
    private var inner: NWListener?               // 앱이 나가는 문
    private var lines: [Line] = []
    private var callers: [NWConnection] = []     // 줄이 나기를 기다리는 말
    private var number: UInt16 = 0               // 문의 번호
    private let lock = NSLock()
    private var on = false
    private var way: URL?

    var changed: (@Sendable (Bool) -> Void)?     // 케이블로 이어지거나 끊겼다

    /// 케이블로 이어져 있으면 PC 로 나가는 문. 아니면 nil.
    var door: URL? { lock.lock(); defer { lock.unlock() }; return on ? way : nil }

    func start() {
        lock.lock(); let was = on; on = true; lock.unlock()
        if !was { lane.async { self.open() } }
    }

    /// 앱이 잠들면 iOS 가 창구를 거두어 간다. 그 전에 스스로 닫는다.
    func stop() {
        lock.lock(); let was = on; on = false; way = nil; lock.unlock()
        if was { lane.async { self.shut() } }
    }

    private var wanted: Bool { lock.lock(); defer { lock.unlock() }; return on }

    /// 이 아이폰 안에서만 닿는 창구를 만든다. 같은 Wi-Fi 에서는 보이지 않는다.
    private static func listener(_ port: UInt16) -> NWListener? {
        let p = NWParameters.tcp
        (p.defaultProtocolStack.transportProtocol as? NWProtocolTCP.Options)?.noDelay = true
        p.allowLocalEndpointReuse = true
        p.requiredLocalEndpoint = .hostPort(host: .ipv4(.loopback), port: NWEndpoint.Port(rawValue: port) ?? .any)
        return try? NWListener(using: p)
    }

    private func open() {
        shut()
        guard wanted else { return }
        listen(0)
        guard let l = Cable.listener(0) else { return }
        l.stateUpdateHandler = { [weak self, weak l] s in
            guard let self, let l, l === inner else { return }
            switch s {
            case .ready: number = l.port?.rawValue ?? 0; tell()
            case .failed: number = 0; tell(); l.cancel()
            default: break
            }
        }
        l.newConnectionHandler = { [weak self] c in self?.call(c) }
        inner = l
        l.start(queue: lane)
    }

    private func listen(_ i: Int) {
        guard i < Cable.ports.count, let l = Cable.listener(Cable.ports[i]) else { return }
        l.stateUpdateHandler = { [weak self, weak l] s in
            guard let self, let l, l === outer else { return }
            switch s {
            case .failed, .waiting: l.cancel(); outer = nil; listen(i + 1) // 다른 앱이 쓰고 있다
            default: break
            }
        }
        l.newConnectionHandler = { [weak self] c in self?.take(c) }
        outer = l
        l.start(queue: lane)
    }

    private func shut() {
        outer?.cancel(); inner?.cancel()
        outer = nil; inner = nil; number = 0
        for l in lines { l.over = true; l.c.cancel(); l.caller?.cancel() }
        for c in callers { c.cancel() }
        lines = []; callers = []
        tell()
    }

    /// 이어졌는지 끊겼는지를 알린다.
    private func tell() {
        let now = number != 0 && !lines.isEmpty ? URL(string: "https://127.0.0.1:\(number)") : nil
        lock.lock()
        let was = way
        way = on ? now : nil
        let new = way
        lock.unlock()
        if (was == nil) != (new == nil) { changed?(new != nil) }
    }

    /// PC 가 줄을 이었다.
    private func take(_ c: NWConnection) {
        let l = Line(c)
        lines.append(l)
        c.stateUpdateHandler = { [weak self] s in
            switch s {
            case .failed, .waiting: self?.drop(l)
            default: break
            }
        }
        c.start(queue: lane)
        hear(l)
        serve()
        tell()
    }

    /// 앱이 PC 를 부른다.
    private func call(_ c: NWConnection) {
        c.start(queue: lane)
        callers.append(c)
        serve()
        lane.asyncAfter(deadline: .now() + 3) { [weak self] in // 줄이 나지 않으면 놓는다. 부른 쪽이 다른 길을 찾는다
            guard let self, let i = callers.firstIndex(where: { $0 === c }) else { return }
            callers.remove(at: i)
            c.cancel()
        }
    }

    private func serve() {
        while !callers.isEmpty, let l = lines.first(where: { $0.caller == nil }) {
            let c = callers.removeFirst()
            l.caller = c
            c.stateUpdateHandler = { [weak self] s in
                switch s {
                case .failed, .waiting: self?.drop(l)
                default: break
                }
            }
            talk(c, l)
        }
    }

    /// PC 가 하는 말을 앱에 넘긴다.
    private func hear(_ l: Line) {
        l.c.receive(minimumIncompleteLength: 1, maximumLength: Cable.piece) { [weak self] d, _, end, e in
            guard let self, !l.over else { return }
            guard let d, !d.isEmpty, let to = l.caller else { return drop(l) } // 케이블이 빠졌거나, 부르지도 않았는데 말을 걸었다
            to.send(content: d, completion: .contentProcessed { [weak self] bad in if bad != nil || end || e != nil { self?.drop(l) } else { self?.hear(l) } })
        }
    }

    /// 앱이 하는 말을 PC 에 넘긴다.
    private func talk(_ c: NWConnection, _ l: Line) {
        c.receive(minimumIncompleteLength: 1, maximumLength: Cable.piece) { [weak self] d, _, end, e in
            guard let self, !l.over else { return }
            guard let d, !d.isEmpty else { return drop(l) }
            l.c.send(content: d, completion: .contentProcessed { [weak self] bad in if bad != nil || end || e != nil { self?.drop(l) } else { self?.talk(c, l) } })
        }
    }

    private func drop(_ l: Line) {
        guard !l.over else { return }
        l.over = true
        l.c.cancel(); l.caller?.cancel()
        lines.removeAll { $0 === l }
        tell()
    }
}
