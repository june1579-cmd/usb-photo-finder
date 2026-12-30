import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

// S3 방식의 서명(AWS Signature Version 4). 열쇠의 비밀 글자는 아이폰 밖으로 나가지 않는다.

struct Signer: Sendable, Equatable {
    var id: String
    var secret: String
    var region = "us-east-1"

    static let unsigned = "UNSIGNED-PAYLOAD"

    /// 주소 뒤에 서명을 붙인다. 앱이 잠든 뒤 iOS 가 대신 올릴 때도 쓸 수 있게 기한을 길게 줄 수 있다(최대 7일).
    func presign(_ method: String, _ base: URL, _ path: String, query: [String: String] = [:], headers: [String: String] = [:], expires: Int, now: Date) -> URL {
        let stamp = Signer.stamp(now), scope = "\(stamp.prefix(8))/\(region)/s3/aws4_request"
        var signed = headers.reduce(into: ["host": Signer.host(base)]) { $0[$1.key.lowercased()] = $1.value }
        signed["host"] = Signer.host(base)
        let names = signed.keys.sorted().joined(separator: ";")
        var q = query
        q["X-Amz-Algorithm"] = "AWS4-HMAC-SHA256"
        q["X-Amz-Credential"] = "\(id)/\(scope)"
        q["X-Amz-Date"] = stamp
        q["X-Amz-Expires"] = String(expires)
        q["X-Amz-SignedHeaders"] = names
        let s = signature(method, path, Signer.query(q), signed, Signer.unsigned, stamp, scope)
        return Signer.url(base, path, Signer.query(q) + "&X-Amz-Signature=" + s)
    }

    /// 머리글에 서명을 적은 요청을 만든다.
    func request(_ method: String, _ base: URL, _ path: String, query: [String: String] = [:], headers: [String: String] = [:], payload: String, now: Date) -> URLRequest {
        let stamp = Signer.stamp(now), scope = "\(stamp.prefix(8))/\(region)/s3/aws4_request"
        var signed = ["host": Signer.host(base), "x-amz-date": stamp, "x-amz-content-sha256": payload]
        for (k, v) in headers where k.lowercased().hasPrefix("x-amz-") { signed[k.lowercased()] = v }
        let names = signed.keys.sorted().joined(separator: ";")
        let s = signature(method, path, Signer.query(query), signed, payload, stamp, scope)
        var r = URLRequest(url: Signer.url(base, path, Signer.query(query)))
        r.httpMethod = method
        for (k, v) in headers { r.setValue(v, forHTTPHeaderField: k) }
        r.setValue(stamp, forHTTPHeaderField: "x-amz-date")
        r.setValue(payload, forHTTPHeaderField: "x-amz-content-sha256")
        r.setValue("AWS4-HMAC-SHA256 Credential=\(id)/\(scope), SignedHeaders=\(names), Signature=\(s)", forHTTPHeaderField: "Authorization")
        return r
    }

    private func signature(_ method: String, _ path: String, _ query: String, _ headers: [String: String], _ payload: String, _ stamp: String, _ scope: String) -> String {
        let names = headers.keys.sorted()
        let lines = names.map { "\($0):\(headers[$0]!.split(whereSeparator: \.isWhitespace).joined(separator: " "))\n" }.joined()
        let canonical = [method, Signer.escape(path, slash: false), query, lines, names.joined(separator: ";"), payload].joined(separator: "\n")
        let text = ["AWS4-HMAC-SHA256", stamp, scope, Signer.hex(SHA256.hash(data: Data(canonical.utf8)))].joined(separator: "\n")
        var key = SymmetricKey(data: Data(("AWS4" + secret).utf8))
        for part in scope.split(separator: "/") { key = SymmetricKey(data: Data(HMAC<SHA256>.authenticationCode(for: Data(part.utf8), using: key))) }
        return Signer.hex(HMAC<SHA256>.authenticationCode(for: Data(text.utf8), using: key))
    }

    static func hex<S: Sequence>(_ bytes: S) -> String where S.Element == UInt8 {
        let digits = Array("0123456789abcdef".utf8)
        var out = [UInt8]()
        for b in bytes { out.append(digits[Int(b >> 4)]); out.append(digits[Int(b & 15)]) }
        return String(decoding: out, as: UTF8.self)
    }

    static func sha256(_ data: Data) -> String { hex(SHA256.hash(data: data)) }

    /// 영문, 숫자와 -_.~ 만 그대로 둔다. 서명에 쓰는 것과 주소에 쓰는 것이 한 글자도 다르면 안 된다.
    static func escape(_ s: String, slash: Bool) -> String {
        let digits = Array("0123456789ABCDEF".utf8)
        var out = [UInt8]()
        out.reserveCapacity(s.utf8.count * 2)
        for c in s.utf8 {
            switch c {
            case 0x30...0x39, 0x41...0x5A, 0x61...0x7A, 0x2D, 0x5F, 0x2E, 0x7E: out.append(c)
            case 0x2F where !slash: out.append(c)
            default: out += [0x25, digits[Int(c >> 4)], digits[Int(c & 15)]]
            }
        }
        return String(decoding: out, as: UTF8.self)
    }

    static func query(_ q: [String: String]) -> String {
        q.map { (escape($0.key, slash: true), escape($0.value, slash: true)) }.sorted { $0.0 < $1.0 }.map { "\($0.0)=\($0.1)" }.joined(separator: "&")
    }

    static func host(_ base: URL) -> String {
        let name = (base.host ?? "").lowercased()
        guard let port = base.port, port != (base.scheme == "https" ? 443 : 80) else { return name }
        return "\(name):\(port)"
    }

    static func url(_ base: URL, _ path: String, _ query: String) -> URL {
        URL(string: "\(base.scheme ?? "https")://\(host(base))\(escape(path, slash: false))\(query.isEmpty ? "" : "?" + query)")!
    }

    /// 20261229T113000Z 모양의 시각
    static func stamp(_ d: Date) -> String {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(secondsFromGMT: 0)!
        let p = c.dateComponents([.year, .month, .day, .hour, .minute, .second], from: d)
        func two(_ n: Int?) -> String { (n ?? 0) < 10 ? "0\(n ?? 0)" : "\(n ?? 0)" }
        return "\(p.year ?? 2026)\(two(p.month))\(two(p.day))T\(two(p.hour))\(two(p.minute))\(two(p.second))Z"
    }
}
