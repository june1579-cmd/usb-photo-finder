import Foundation

/// 보관할 곳 하나. PC(무브박스)이거나 웹하드다.
struct Place: Codable, Identifiable, Equatable, Hashable, Sendable {
    enum Kind: String, Codable, Sendable { case pc, hub, s3 }

    var id: String
    var kind: Kind
    var name: String
    var at: [String] = []        // PC: 같은 Wi-Fi 에서 부르는 자리(192.168.0.10:28460). 웹하드: 주소
    var outside = ""             // PC: 밖에서 여는 주소
    var mark = ""                // PC 인증서의 지문(SHA-256, base64url)
    var bucket = "movebox"
    var region = "us-east-1"
    var folder = ""              // 웹하드의 버킷 안에서 쓸 폴더. 비어 있지 않으면 / 로 끝난다
    var key = ""
    var secret = ""              // 파일에는 적지 않고 열쇠고리에 둔다
    var photos = true            // 여기에 사진을 보관한다
    var videos = true
    var people = true            // 연락처, 캘린더, 미리 알림

    var isPC: Bool { kind == .pc }

    enum CodingKeys: String, CodingKey { case id, kind, name, at, outside, mark, bucket, region, folder, key, photos, videos, people }

    init(id: String, kind: Kind, name: String) { self.id = id; self.kind = kind; self.name = name }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.decode(Kind.self, forKey: .kind)
        name = try c.decode(String.self, forKey: .name)
        at = try c.decodeIfPresent([String].self, forKey: .at) ?? []
        outside = try c.decodeIfPresent(String.self, forKey: .outside) ?? ""
        mark = try c.decodeIfPresent(String.self, forKey: .mark) ?? ""
        bucket = try c.decodeIfPresent(String.self, forKey: .bucket) ?? "movebox"
        region = try c.decodeIfPresent(String.self, forKey: .region) ?? "us-east-1"
        folder = try c.decodeIfPresent(String.self, forKey: .folder) ?? ""
        key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
        photos = try c.decodeIfPresent(Bool.self, forKey: .photos) ?? true
        videos = try c.decodeIfPresent(Bool.self, forKey: .videos) ?? true
        people = try c.decodeIfPresent(Bool.self, forKey: .people) ?? true
    }

    /// PC 화면의 QR 코드에 든 글을 읽는다. movebox://pair?d=…
    static func read(link: String) -> Place? {
        guard let u = URLComponents(string: link.trimmingCharacters(in: .whitespacesAndNewlines)), u.scheme?.lowercased() == "movebox", u.host == "pair",
              let d = u.queryItems?.first(where: { $0.name == "d" })?.value, let data = Data(base64url: d) else { return nil }
        struct Link: Decodable { var v: Int; var t: String; var n: String?; var i: String?; var a: [String]?; var u: String?; var f: String?; var k: String?; var s: String? }
        guard let l = try? JSONDecoder().decode(Link.self, from: data), l.v == 1, l.t == "pc", let id = l.i, let k = l.k, let s = l.s, !id.isEmpty, !k.isEmpty, !s.isEmpty else { return nil }
        let name = (l.n ?? "").components(separatedBy: .controlCharacters.union(.newlines)).joined(separator: " ").trimmingCharacters(in: .whitespaces) // 남이 지은 이름일 수도 있다. 화면을 어지럽히지 못하게 짧은 한 줄로 만든다
        var p = Place(id: id, kind: .pc, name: name.isEmpty ? "PC" : String(name.prefix(40)))
        p.at = l.a ?? []; p.outside = l.u ?? ""; p.mark = l.f ?? ""; p.key = k; p.secret = s
        return p
    }

    /// Hugging Face 의 비공개 버킷. "이름/버킷" 으로 적는다.
    static func hub(_ path: String, key: String, secret: String) -> Place? {
        var parts = path.trimmingCharacters(in: .whitespacesAndNewlines).split(separator: "/").map(String.init)
        if let i = parts.lastIndex(of: "buckets") { parts = Array(parts[(i + 1)...]) } // 웹 주소를 통째로 붙여 넣은 것
        guard parts.count >= 2, parts[0].range(of: "^[A-Za-z0-9][A-Za-z0-9-]*$", options: .regularExpression) != nil,
              parts[1].range(of: "^[A-Za-z0-9][A-Za-z0-9._-]*$", options: .regularExpression) != nil else { return nil }
        var p = Place(id: "hub:\(parts[0].lowercased())/\(parts[1])", kind: .hub, name: "Hugging Face")
        p.at = ["https://\(parts[0].lowercased()).s3.hf.co"]
        p.bucket = parts[1]
        p.key = key.trimmingCharacters(in: .whitespacesAndNewlines)
        p.secret = secret.trimmingCharacters(in: .whitespacesAndNewlines)
        return p
    }

    /// S3 방식으로 여는 다른 저장소.
    static func s3(name: String, address: String, bucket: String, region: String, folder: String, key: String, secret: String) -> Place? {
        var a = address.trimmingCharacters(in: .whitespacesAndNewlines)
        if !a.contains("://") { a = "https://" + a }
        guard let u = URL(string: a), let host = u.host, !host.isEmpty, u.scheme == "https" || u.scheme == "http", !bucket.isEmpty, !bucket.contains("/") else { return nil }
        var p = Place(id: "s3:\(host.lowercased())/\(bucket)", kind: .s3, name: name.isEmpty ? host : name)
        p.at = ["\(u.scheme!)://\(Signer.host(u))"]
        p.bucket = bucket
        p.region = region.isEmpty ? "us-east-1" : region
        let f = folder.split(separator: "/").joined(separator: "/")
        p.folder = f.isEmpty ? "" : f + "/"
        p.key = key.trimmingCharacters(in: .whitespacesAndNewlines)
        p.secret = secret.trimmingCharacters(in: .whitespacesAndNewlines)
        return p
    }

    /// 버킷이 누구에게나 열려 있는지 물어볼 주소. 열려 있으면 그곳에는 보관하지 않는다.
    var openness: URL? {
        guard kind == .hub, let host = at.first.flatMap({ URL(string: $0)?.host }), let space = host.split(separator: ".").first else { return nil }
        return URL(string: "https://huggingface.co/api/buckets/\(space)/\(bucket)")
    }
}

extension Data {
    init?(base64url s: String) {
        var t = s.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        while t.count % 4 != 0 { t += "=" }
        self.init(base64Encoded: t)
    }

    var base64url: String {
        base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
    }
}
