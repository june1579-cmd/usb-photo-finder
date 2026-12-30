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
final class PhoneCarrier: NSObject, Carrier, URLSessionDataDelegate, @unchecked Sendable {
    private let pins: Pins
    private let name: String
    private let lock = NSLock()
    private var bodies: [String: Data] = [:]
    private var files: [String: URL] = [:]
    private var moving: Set<String> = []        // iOS 에 넘기느라 멈춘 것
    private var _asleep = false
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

    func start(_ r: URLRequest, _ file: URL, _ ticket: String) { launch(asleep ? slow : fast, r, file, ticket) }

    private func launch(_ s: URLSession, _ r: URLRequest, _ file: URL, _ ticket: String) {
        lock.lock(); files[ticket] = file; bodies[ticket] = nil; lock.unlock()
        guard FileManager.default.fileExists(atPath: file.path) else { return tell(Landed(ticket: ticket, status: 0)) }
        let t = s.uploadTask(with: r, fromFile: file)
        t.taskDescription = ticket
        t.resume()
    }

    func flying() async -> Set<String> {
        var out = Set<String>()
        for s in [fast, slow] { for t in await s.allTasks where t.state == .running || t.state == .suspended { if let k = t.taskDescription { out.insert(k) } } }
        return out
    }

    func sleep(_ on: Bool) {
        lock.lock(); let was = _asleep; _asleep = on; lock.unlock()
        guard on, !was else { return }
        fast.getAllTasks { all in
            for t in all where t.state == .running || t.state == .suspended {
                guard let k = t.taskDescription, let r = t.originalRequest else { continue }
                self.lock.lock(); let f = self.files[k]; if f != nil { self.moving.insert(k) }; self.lock.unlock()
                guard let f else { continue }
                t.cancel()
                self.launch(self.slow, r, f, k)
            }
        }
    }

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
        guard let k = task.taskDescription else { return }
        lock.lock()
        if session === fast, moving.remove(k) != nil, error != nil { lock.unlock(); return }
        let body = bodies.removeValue(forKey: k) ?? Data()
        files[k] = nil
        lock.unlock()
        var l = Landed(ticket: k, status: 0, body: body)
        if error == nil, let h = task.response as? HTTPURLResponse {
            l.status = h.statusCode
            for (n, v) in h.allHeaderFields { l.headers["\(n)".lowercased()] = "\(v)" }
        }
        tell(l)
    }

    func urlSessionDidFinishEvents(forBackgroundURLSession session: URLSession) { drained?() }
}
