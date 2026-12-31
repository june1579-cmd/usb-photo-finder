import Foundation

// 연락처, 캘린더, 미리 알림을 날짜마다 보관한다. 여러 기기를 실시간으로 맞추는 것이 아니라, 잘못 지우거나 폰을 바꿨을 때 되살리려고 둔다.

/// 연락처 하나. 내용은 어디서나 읽는 vCard 다.
struct Card: Codable, Equatable, Sendable, Identifiable {
    var id: String
    var name: String
    var vcard: String
    var sum: String { Signer.sha256(Data(Card.steady(vcard).utf8)) }

    /// 내용은 같은데 내보낼 때마다 달라질 수 있는 줄을 뺀다: 시각과 만든 프로그램, iOS 27 이 사진에서 뽑아 붙이는 배경색(X-IMAGE…). 접힌 줄은 앞줄을 따른다.
    static func steady(_ s: String) -> String {
        var out: [Substring] = [], drop = false
        for l in s.split(whereSeparator: \.isNewline) {
            if l.first != " ", l.first != "\t" { drop = ["REV", "PRODID", "UID", "X-IMAGE"].contains { l.hasPrefix($0) } }
            if !drop { out.append(l) }
        }
        return out.joined(separator: "\n")
    }
}

/// 되풀이 규칙. iCalendar 의 RRULE 과 같다.
struct Rule: Codable, Equatable, Sendable {
    var every = "WEEKLY"         // DAILY, WEEKLY, MONTHLY, YEARLY
    var gap = 1
    var until: Int64?
    var count: Int?
    var days: [String] = []      // MO, 2TU, -1FR
    var monthDays: [Int] = []
    var months: [Int] = []
    var weeks: [Int] = []
    var yearDays: [Int] = []
    var positions: [Int] = []

    func text(allDay: Bool) -> String {
        func list(_ n: [Int]) -> String { n.map(String.init).joined(separator: ",") }
        var out = ["FREQ=" + every]
        if gap > 1 { out.append("INTERVAL=\(gap)") }
        if let count { out.append("COUNT=\(count)") } else if let until { out.append("UNTIL=" + (allDay ? String(Signer.stamp(Date(timeIntervalSince1970: Double(until) / 1000)).prefix(8)) : Signer.stamp(Date(timeIntervalSince1970: Double(until) / 1000)))) }
        if !months.isEmpty { out.append("BYMONTH=" + list(months)) }
        if !weeks.isEmpty { out.append("BYWEEKNO=" + list(weeks)) }
        if !yearDays.isEmpty { out.append("BYYEARDAY=" + list(yearDays)) }
        if !monthDays.isEmpty { out.append("BYMONTHDAY=" + list(monthDays)) }
        if !days.isEmpty { out.append("BYDAY=" + days.joined(separator: ",")) }
        if !positions.isEmpty { out.append("BYSETPOS=" + list(positions)) }
        return out.joined(separator: ";")
    }
}

/// 일정이나 할 일 하나.
struct Plan: Codable, Equatable, Sendable, Identifiable {
    var id: String
    var title: String
    var box: String              // 캘린더나 목록의 이름
    var start: Int64?
    var end: Int64?              // 할 일이면 마감
    var allDay = false
    var zone = ""
    var place = ""
    var note = ""
    var link = ""
    var alarms: [Int] = []       // 시작에서 몇 초 앞뒤
    var rules: [Rule] = []
    var done = false
    var doneAt: Int64?
    var weight = 0               // 중요도

    var sum: String {
        var c = self; c.id = ""
        let e = JSONEncoder(); e.outputFormatting = .sortedKeys
        return Signer.sha256((try? e.encode(c)) ?? Data())
    }
}

/// 어느 날의 모습 전부.
struct Snapshot: Codable, Sendable {
    var v = 1
    var device: String
    var at: Int64
    var cards: [Card] = []
    var events: [Plan] = []
    var chores: [Plan] = []
    /// 연락처, 일정, 할 일이 하나라도 달라졌는지 볼 때 쓴다.
    var sum: String { Signer.sha256(Data((cards.map { $0.id + $0.sum } + ["|"] + events.map { $0.id + $0.sum } + ["|"] + chores.map { $0.id + $0.sum }).sorted().joined().utf8)) }

    /// 그때는 있었는데 지금 없거나 내용이 다른 것.
    static func lost<T: Identifiable>(_ then: [T], _ now: [T], _ sum: (T) -> String) -> (missing: [T], changed: [T]) where T.ID == String {
        let have = Dictionary(now.map { ($0.id, sum($0)) }, uniquingKeysWith: { a, _ in a }), same = Set(have.values)
        var missing: [T] = [], changed: [T] = []
        for t in then {
            let s = sum(t)
            if same.contains(s) { continue } // 다른 번호로 되살려 둔 것도 같은 것으로 본다
            if have[t.id] != nil { changed.append(t) } else { missing.append(t) }
        }
        return (missing, changed)
    }

    // MARK: 다른 프로그램에서도 열리는 파일

    var vcf: String { cards.map { $0.vcard.trimmingCharacters(in: .whitespacesAndNewlines) }.joined(separator: "\r\n") + "\r\n" }
    func ics(todo: Bool) -> String { ICS.text(todo ? chores : events, todo: todo, at: at) }
}

/// iCalendar(.ics) 적기.
enum ICS {
    static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: ";", with: "\\;").replacingOccurrences(of: ",", with: "\\,").replacingOccurrences(of: "\r\n", with: "\\n").replacingOccurrences(of: "\n", with: "\\n").replacingOccurrences(of: "\r", with: "\\n")
    }

    /// 한 줄은 75바이트까지다. 글자 가운데를 자르지 않는다.
    static func fold(_ line: String) -> String {
        var out = "", used = 0
        for c in line {
            let n = String(c).utf8.count
            if used + n > 73 { out += "\r\n "; used = 1 }
            out.append(c); used += n
        }
        return out
    }

    private static func time(_ name: String, _ ms: Int64, allDay: Bool, zone: String) -> String {
        let d = Date(timeIntervalSince1970: Double(ms) / 1000)
        if allDay { // 하루 종일인 일정은 그 기기가 있던 곳의 날짜다
            var c = Calendar(identifier: .gregorian)
            c.timeZone = TimeZone(identifier: zone) ?? .current
            let p = c.dateComponents([.year, .month, .day], from: d)
            return "\(name);VALUE=DATE:\(p.year!)\(Names.two(p.month!))\(Names.two(p.day!))"
        }
        return "\(name):" + Signer.stamp(d)
    }

    static func text(_ plans: [Plan], todo: Bool, at: Int64) -> String {
        var l = ["BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//MoveBox//KO", "CALSCALE:GREGORIAN"]
        for p in plans {
            l.append(todo ? "BEGIN:VTODO" : "BEGIN:VEVENT")
            l.append("UID:" + escape(p.id))
            l.append("DTSTAMP:" + Signer.stamp(Date(timeIntervalSince1970: Double(at) / 1000)))
            if let s = p.start { l.append(time("DTSTART", s, allDay: p.allDay, zone: p.zone)) }
            if let e = p.end { l.append(time(todo ? "DUE" : "DTEND", !todo && p.allDay ? e + 1000 : e, allDay: p.allDay, zone: p.zone)) }
            l.append("SUMMARY:" + escape(p.title))
            if !p.box.isEmpty { l.append("CATEGORIES:" + escape(p.box)) }
            if !p.place.isEmpty { l.append("LOCATION:" + escape(p.place)) }
            if !p.note.isEmpty { l.append("DESCRIPTION:" + escape(p.note)) }
            if !p.link.isEmpty { l.append("URL:" + p.link) }
            for r in p.rules { l.append("RRULE:" + r.text(allDay: p.allDay)) }
            if todo {
                if p.weight > 0 { l.append("PRIORITY:\(p.weight)") }
                l.append("STATUS:" + (p.done ? "COMPLETED" : "NEEDS-ACTION"))
                if let d = p.doneAt { l.append("COMPLETED:" + Signer.stamp(Date(timeIntervalSince1970: Double(d) / 1000))) }
            }
            for a in p.alarms { l += ["BEGIN:VALARM", "ACTION:DISPLAY", "DESCRIPTION:" + escape(p.title), "TRIGGER:" + (a < 0 ? "-" : "") + "PT\(abs(a))S", "END:VALARM"] }
            l.append(todo ? "END:VTODO" : "END:VEVENT")
        }
        l.append("END:VCALENDAR")
        return l.map(fold).joined(separator: "\r\n") + "\r\n"
    }
}

/// 보관한 날짜들. 폴더 하나가 한 번 보관한 것이다: people/iPhone 13 Pro ab12/2026-12-30 0815/
enum Days {
    static func folder(_ device: String, _ at: Date, zone: TimeZone = .current) -> String {
        let w = Names.wall(at.ms, zone.secondsFromGMT(for: at))
        return "\(Names.people)\(device)/\(Names.month(w))-\(Names.two(w.day!)) \(Names.two(w.hour!))\(Names.two(w.minute!))/"
    }

    /// 요즘 서른 번은 모두 두고, 그보다 옛것은 달마다 하나씩만 둔다. 치울 폴더를 돌려준다.
    static func extra(_ folders: [String]) -> [String] {
        let new = folders.sorted(by: >)
        var month = Set<String>(), out: [String] = []
        for (i, f) in new.enumerated() {
            let m = String(f.split(separator: "/").last?.prefix(7) ?? "")
            if i >= 30, month.contains(m) { out.append(f) }
            month.insert(m)
        }
        return out
    }
}
