import CryptoKit
import Foundation

/// PC 의 인증서를 QR 로 받은 지문과 견준다. 같은 Wi-Fi 의 다른 기계가 PC 인 척해도 이야기하지 않는다.
final class Pins: @unchecked Sendable {
    private let lock = NSLock()
    private var marks: Set<String> = []

    func set(_ m: [String]) { lock.lock(); marks = Set(m); lock.unlock() }

    static func isAddress(_ host: String) -> Bool { host.contains(":") || host.allSatisfy { $0.isNumber || $0 == "." } }

    func answer(_ c: URLAuthenticationChallenge) -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        guard c.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust, let trust = c.protectionSpace.serverTrust, Pins.isAddress(c.protectionSpace.host) else { return (.performDefaultHandling, nil) }
        guard let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first else { return (.cancelAuthenticationChallenge, nil) }
        let mark = Data(SHA256.hash(data: SecCertificateCopyData(leaf) as Data)).base64url
        lock.lock(); defer { lock.unlock() }
        return marks.contains(mark) ? (.useCredential, URLCredential(trust: trust)) : (.cancelAuthenticationChallenge, nil)
    }
}

/// 앞에서 바로 주고받는 요청.
final class PhoneWire: NSObject, Wire, URLSessionDelegate, @unchecked Sendable {
    private let pins: Pins
    private lazy var session: URLSession = {
        let c = URLSessionConfiguration.default
        c.httpMaximumConnectionsPerHost = 6
        c.urlCache = nil
        c.httpCookieStorage = nil
        c.httpShouldSetCookies = false
        c.waitsForConnectivity = false
        return URLSession(configuration: c, delegate: self, delegateQueue: nil)
    }()

    init(_ pins: Pins) { self.pins = pins }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge, completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let (d, c) = pins.answer(challenge)
        completionHandler(d, c)
    }

    /// 얼마나 갔는지 알려 준다.
    private final class Watch: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
        let moved: (@Sendable (Int64) -> Void)?
        var watching: NSKeyValueObservation?
        init(_ moved: (@Sendable (Int64) -> Void)?) { self.moved = moved }
        func urlSession(_ session: URLSession, didCreateTask task: URLSessionTask) {
            guard let moved else { return }
            watching = task.observe(\.countOfBytesReceived) { t, _ in moved(max(t.countOfBytesReceived, t.countOfBytesSent)) }
        }
        func urlSession(_ session: URLSession, task: URLSessionTask, didSendBodyData bytesSent: Int64, totalBytesSent: Int64, totalBytesExpectedToSend: Int64) { moved?(totalBytesSent) }
    }

    /// iOS 가 '로컬 네트워크'를 막아서 생긴 오류인지 가린다.
    static func why(_ e: Error) -> Error {
        let u = (e as NSError).userInfo
        return "\(u["_NSURLErrorNWPathKey"] ?? "")\(u[NSUnderlyingErrorKey] ?? "")".contains("Local network prohibited") ? Trouble.local : e
    }

    func send(_ request: URLRequest, body: Data?) async throws -> (Data, HTTPURLResponse) {
        var r = request
        if let body { r.httpBody = body }
        let d: Data, h: URLResponse
        do { (d, h) = try await session.data(for: r) } catch { throw PhoneWire.why(error) }
        guard let h = h as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        return (d, h)
    }

    func save(_ request: URLRequest, to file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> HTTPURLResponse {
        let (temp, h) = try await session.download(for: request, delegate: Watch(moved))
        guard let h = h as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? FileManager.default.removeItem(at: file)
        try FileManager.default.moveItem(at: temp, to: file)
        return h
    }

    func load(_ request: URLRequest, from file: URL, moved: (@Sendable (Int64) -> Void)?) async throws -> (Data, HTTPURLResponse) {
        let (d, h) = try await session.upload(for: request, fromFile: file, delegate: Watch(moved))
        guard let h = h as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        return (d, h)
    }
}

/// 사진을 실어 나른다. 앱이 앞에 있으면 바로 보내고, 뒤로 가면 iOS 에 맡겨 앱이 잠든 사이에도 가게 한다.
/// 셀룰러 데이터는 써도 된다고 한 때에만 쓴다. iOS 에 맡긴 것은 Wi-Fi 가 다시 잡힐 때까지 iOS 가 쥐고 기다린다.
final class PhoneCarrier: NSObject, Carrier, URLSessionDataDelegate, @unchecked Sendable {
    private let pins: Pins
    private let name: String
    private let lock = NSLock()
    private var bodies: [String: Data] = [:]
    private var files: [String: URL] = [:]
    private var moving: Set<String> = []        // 다른 줄로 옮기느라 멈춘 것
    private var line: [(r: URLRequest, file: URL, ticket: String)] = [] // 앞에서 보낼 차례를 기다리는 것
    private var active: Set<Int> = []           // 앞에서 지금 보내는 것
    private static let most = 4                 // 앞에서 한꺼번에 보내는 수. 더 많으면 저마다 느려지고, 끊겼을 때 다시 보낼 것도 많아진다
    private var _asleep = false
    private var _cellular = false
    private let lane: OperationQueue = { let q = OperationQueue(); q.maxConcurrentOperationCount = 1; return q }()

    var landed: (@Sendable (Landed) async -> Void)?
    var drained: (@Sendable () -> Void)?        // iOS 가 맡은 것을 다 보냈다

    private lazy var fast: URLSession = {
        let c = URLSessionConfiguration.default
        c.httpMaximumConnectionsPerHost = 6
        c.urlCache = nil
        c.timeoutIntervalForRequest = 60
        return URLSession(configuration: c, delegate: self, delegateQueue: lane)
    }()
    private lazy var slow: URLSession = {
        let c = URLSessionConfiguration.background(withIdentifier: name)
        c.sessionSendsLaunchEvents = true
        c.isDiscretionary = false
        c.httpMaximumConnectionsPerHost = 4
        c.timeoutIntervalForResource = 2 * 86400
        c.urlCache = nil
        return URLSession(configuration: c, delegate: self, delegateQueue: lane)
    }()

    init(_ pins: Pins, name: String = "app.movebox.send") { self.pins = pins; self.name = name }

    /// 지난번에 iOS 에 맡긴 것과 다시 잇는다.
    func wake() { _ = slow }

    var asleep: Bool { lock.lock(); defer { lock.unlock() }; return _asleep }
    var cellular: Bool { lock.lock(); defer { lock.unlock() }; return _cellular }

    /// 케이블로 나가는 문은 앱이 깨어 있는 동안에만 있다.
    private static func wired(_ r: URLRequest?) -> Bool { r?.url?.host == "127.0.0.1" && r?.url?.scheme == "https" }

    func start(_ r: URLRequest, _ file: URL, _ ticket: String) {
        if asleep { // 잠든 사이에는 iOS 가 알아서 나누어 보내므로 모두 맡긴다
            return PhoneCarrier.wired(r) ? fail(ticket) : launch(slow, r, file, ticket)
        }
        lock.lock(); line.append((r, file, ticket)); lock.unlock()
        next()
    }

    /// 자리가 나면 기다리던 것을 보낸다.
    private func next() {
        while true {
            lock.lock()
            let x = !_asleep && active.count < PhoneCarrier.most && !line.isEmpty ? line.removeFirst() : nil
            lock.unlock()
            guard let x else { return }
            launch(fast, x.r, x.file, x.ticket)
            if asleep { hand() } // 그사이에 잠들었다
        }
    }

    /// 차례를 기다리던 것을 돌려준다. 길이 바뀌었으면 보관하는 쪽이 주소부터 새로 적어 다시 맡긴다.
    func renew() {
        lock.lock(); let rest = line; line = []; lock.unlock()
        for x in rest { tell(Landed(ticket: x.ticket, status: -1)) }
    }

    private func fail(_ ticket: String) {
        lock.lock(); files[ticket] = nil; lock.unlock()
        tell(Landed(ticket: ticket, status: 0))
    }

    private func launch(_ s: URLSession, _ r: URLRequest, _ file: URL, _ ticket: String) {
        lock.lock(); files[ticket] = file; bodies[ticket] = nil; let cell = _cellular; lock.unlock()
        guard FileManager.default.fileExists(atPath: file.path) else { return fail(ticket) }
        var r = r
        r.allowsCellularAccess = cell
        let t = s.uploadTask(with: r, fromFile: file)
        t.taskDescription = ticket
        if s === fast { lock.lock(); active.insert(t.taskIdentifier); lock.unlock() }
        t.resume()
    }

    private var waiting: Set<String> { lock.lock(); defer { lock.unlock() }; return Set(line.map(\.ticket)) }

    func flying() async -> Set<String> {
        var out = waiting
        for s in [fast, slow] { for t in await s.allTasks where t.state == .running || t.state == .suspended { if let k = t.taskDescription { out.insert(k) } } }
        return out
    }

    func sleep(_ on: Bool) {
        lock.lock(); let was = _asleep; _asleep = on; lock.unlock()
        if !on { next() } else if !was { hand() }
    }

    /// 앞에서 보내던 것과 기다리던 것을 모두 iOS 에 맡긴다.
    private func hand() {
        lock.lock(); let rest = line; line = []; lock.unlock()
        fast.getAllTasks { all in for t in all where t.state == .running || t.state == .suspended { self.shift(t, to: self.slow) } }
        for x in rest { start(x.r, x.file, x.ticket) }
    }

    /// 보내던 것을 다른 줄로 옮긴다. 케이블로 가던 것은 주소부터 달라져야 하므로 끊긴 것으로 알리고, 보관하는 쪽이 다시 보내게 한다.
    private func shift(_ t: URLSessionTask, to s: URLSession) {
        guard let k = t.taskDescription, let r = t.originalRequest else { return }
        let wired = PhoneCarrier.wired(r)
        lock.lock(); let f = wired ? nil : files[k]; if f != nil { moving.insert(k) }; lock.unlock()
        t.cancel()
        if let f { launch(s, r, f, k) }
    }

    /// 셀룰러 데이터를 써도 되는지 바꾼다. 이미 보내고 있던 것도 새로 정한 대로 다시 보낸다.
    func cellular(_ on: Bool) {
        lock.lock(); _cellular = on; lock.unlock()
        for s in [fast, slow] {
            s.getAllTasks { all in for t in all where t.state == .running || t.state == .suspended { if let r = t.originalRequest, r.allowsCellularAccess != on, !PhoneCarrier.wired(r) { self.shift(t, to: s) } } }
        }
    }

    /// 맡은 것을 모두 버린다. 시험할 때만 쓴다.
    func quit() async { lock.withLock { line = [] }; for s in [fast, slow] { for t in await s.allTasks { t.cancel() }; s.invalidateAndCancel() } }

    /// 지금 맡아 있는 요청들. 시험할 때 본다.
    func requests() async -> [URLRequest] { await (fast.allTasks + slow.allTasks).filter { $0.state == .running || $0.state == .suspended }.compactMap(\.originalRequest) }

    private func tell(_ l: Landed) { if let landed { Task { await landed(l) } } }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge, completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let (d, c) = pins.answer(challenge)
        completionHandler(d, c)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        guard let k = dataTask.taskDescription else { return }
        lock.lock(); if (bodies[k]?.count ?? 0) < 65536 { bodies[k, default: Data()].append(data) }; lock.unlock()
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        if session === fast { lock.lock(); active.remove(task.taskIdentifier); lock.unlock() }
        defer { next() }
        guard let k = task.taskDescription else { return }
        lock.lock()
        let shifted = moving.remove(k) != nil
        if shifted, error != nil { lock.unlock(); return }
        let body = bodies.removeValue(forKey: k) ?? Data()
        files[k] = nil
        lock.unlock()
        var l = Landed(ticket: k, status: 0, body: body)
        if error == nil, let h = task.response as? HTTPURLResponse {
            l.status = h.statusCode
            for (n, v) in h.allHeaderFields { l.headers["\(n)".lowercased()] = "\(v)" }
        }
        tell(l)
        if error != nil, session === fast { renew() } // 길이 끊겼다. 기다리던 것은 새 길로 보내게 한다
    }

    func urlSessionDidFinishEvents(forBackgroundURLSession session: URLSession) { drained?() }
}
