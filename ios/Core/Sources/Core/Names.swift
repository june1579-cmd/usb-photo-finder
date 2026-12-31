import Foundation

/// 보관한 파일의 이름을 짓는다. 케이블로 옮기는 무브박스와 글자 하나까지 같아야, 같은 사진을 두 번 두지 않는다.
enum Names {
    static let photos = "photos/", files = "files/", people = "people/", inner = ".movebox/"
    static let log = inner + "log/", base = inner + "base/", tiles = inner + "thumb/", trash = inner + "trash/", mark = inner + "store.json"
    static let drive = "drive/", inbox = "inbox/" // PC 에만 있다: 드라이브의 모든 파일(읽기만), PC 에서 이 아이폰으로 보낸 것
    static let keep = ".keep"
    static let edited = ["_편집본", "_edited"]

    static func two(_ n: Int) -> String { n < 10 ? "0\(n)" : "\(n)" }

    /// 그곳의 벽시계로 본 날짜와 시각
    static func wall(_ ms: Int64, _ zone: Int) -> DateComponents {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(secondsFromGMT: 0)!
        let sec = Int64((Double(ms) / 1000).rounded(.down))
        return c.dateComponents([.year, .month, .day, .hour, .minute, .second], from: Date(timeIntervalSince1970: Double(sec + Int64(zone))))
    }

    private static func four(_ n: Int) -> String { String(repeating: "0", count: max(0, 4 - String(n).count)) + String(n) }

    static func month(_ d: DateComponents) -> String { four(d.year!) + "-" + two(d.month!) }
    static func day(_ d: DateComponents) -> String { four(d.year!) + two(d.month!) + two(d.day!) }

    /// 사진 한 장의 번호이자 파일 이름의 줄기: 2026-12/20261229_113000_IMG_0001
    static func shot(taken: Int64, zone: Int, name: String, turn: Int = 1) -> String {
        let d = wall(taken, zone), stem = clean(split(name).stem), dashed = four(d.year!) + "-" + two(d.month!) + "-" + two(d.day!)
        var s = stem
        if !stem.contains(day(d)), !stem.contains(dashed) { s = "\(day(d))_\(two(d.hour!))\(two(d.minute!))\(two(d.second!))_\(stem)" }
        return month(d) + "/" + s + (turn > 1 ? " (\(turn))" : "")
    }

    static func split(_ name: String) -> (stem: String, ext: String) {
        guard let dot = name.lastIndex(of: "."), dot != name.startIndex else { return (name, "") }
        return (String(name[..<dot]), String(name[dot...]))
    }

    /// Windows 에서 쓸 수 없는 글자를 뺀다.
    static func clean(_ name: String) -> String {
        var s = String(String.UnicodeScalarView(name.precomposedStringWithCanonicalMapping.unicodeScalars.map { $0.value < 32 || "<>:\"/\\|?*".unicodeScalars.contains($0) ? "_" : $0 }))
        while let l = s.last, l == "." || l == " " { s.removeLast() }
        if s.unicodeScalars.count > 120 { s = String(String.UnicodeScalarView(s.unicodeScalars.prefix(120))) }
        if ["", "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "LPT1", "LPT2", "LPT3"].contains(s.uppercased()) { s = "_" + s }
        return s
    }

    /// 사진을 이루는 파일 하나의 이름. 편집한 모습에는 표시를 붙인다.
    static func file(_ id: String, _ name: String, role: String, korean: Bool) -> String {
        let ext = split(name).ext
        if role.hasPrefix("edited") { return photos + id + (korean ? edited[0] : edited[1]) + ext.uppercased() }
        return photos + id + ext
    }

    /// 화면에 보이는 이름: 20261229_113000_IMG_0001.HEIC → IMG_0001.HEIC
    static func plain(_ name: String) -> String {
        let n = Array(name.utf8)
        guard n.count > 16, n[8] == 0x5F, n[15] == 0x5F, n[..<8].allSatisfy({ (0x30...0x39).contains($0) }), n[9..<15].allSatisfy({ (0x30...0x39).contains($0) }) else { return name }
        return String(decoding: n[16...], as: UTF8.self)
    }

    /// 기록과 작은 사진 묶음의 이름
    static func sheet(_ dir: String, _ device: String, _ ext: String, now: Date = Date()) -> String {
        dir + stamp(now) + "_" + device + "_" + random(2) + ext
    }

    static func stamp(_ d: Date) -> String {
        let ms = Int64((d.timeIntervalSince1970 * 1000).rounded()), w = wall(ms, 0), rest = Int(ms % 1000)
        return day(w) + two(w.hour!) + two(w.minute!) + two(w.second!) + (rest < 100 ? "0" : "") + two(rest)
    }

    static func random(_ bytes: Int) -> String { Signer.hex((0..<bytes).map { _ in UInt8.random(in: 0...255) }) }

    /// 폴더와 파일의 이름으로 쓸 수 있는지. 어느 저장소에서나 되는 이름만 받는다.
    static func fits(_ name: String) -> Bool {
        !name.isEmpty && name != "." && !name.hasSuffix("..") && name != keep && name.lowercased() != ".movebox" && name.utf8.count <= 240 && !name.hasPrefix(" ") && !name.hasSuffix(" ") &&
            !name.unicodeScalars.contains { $0.value < 32 || $0.value == 127 || $0 == "/" || $0 == "\\" }
    }

    /// 이미 있는 이름이면 뒤에 번호를 붙인다.
    static func free(_ name: String, among taken: Set<String>) -> String {
        guard taken.contains(name.lowercased()) else { return name }
        let (stem, ext) = split(name)
        var n = 2
        while taken.contains("\(stem) (\(n))\(ext)".lowercased()) { n += 1 }
        return "\(stem) (\(n))\(ext)"
    }

    /// 이름을 줄 세울 때 쓰는 열쇠. 숫자는 수의 크기로 견준다: 2 는 10 보다 앞이다.
    static func rank(_ name: String) -> String {
        var out = "", run = ""
        func end() { if !run.isEmpty { out += String(repeating: "0", count: max(0, 18 - run.count)) + run; run = "" } }
        for c in name.precomposedStringWithCanonicalMapping.lowercased().unicodeScalars { if (48...57).contains(c.value) { run.unicodeScalars.append(c) } else { end(); out.unicodeScalars.append(c) } }
        end()
        return out
    }

    private static let types = ["heic": "image/heic", "heif": "image/heif", "jpg": "image/jpeg", "jpeg": "image/jpeg", "png": "image/png", "gif": "image/gif", "webp": "image/webp", "dng": "image/x-adobe-dng",
        "tif": "image/tiff", "tiff": "image/tiff", "mov": "video/quicktime", "mp4": "video/mp4", "m4v": "video/x-m4v", "pdf": "application/pdf", "txt": "text/plain; charset=utf-8", "json": "application/json",
        "zip": "application/zip", "mp3": "audio/mpeg", "m4a": "audio/mp4", "wav": "audio/wav", "vcf": "text/vcard; charset=utf-8", "ics": "text/calendar; charset=utf-8", "csv": "text/csv; charset=utf-8"]

    static func type(_ name: String) -> String { types[String(split(name).ext.dropFirst()).lowercased()] ?? "application/octet-stream" }
}
