import Contacts
import EventKit
import Observation
import UIKit

/// 연락처, 캘린더, 미리 알림을 날마다 보관하고 되살린다.
@MainActor @Observable
final class People {
    enum Kind: String, CaseIterable, Identifiable { case cards, events, chores; var id: String { rawValue } }
    struct Day: Identifiable, Hashable { var folder: String; var device: String; var name: String; var id: String { folder } }

    var allowed: [Kind: Bool] = [:]
    var counts: [Kind: Int] = [:]
    var last: Date?
    var working = false
    @ObservationIgnored private unowned let model: Model
    @ObservationIgnored private let contacts = CNContactStore()
    @ObservationIgnored private let plans = EKEventStore()

    init(_ m: Model) {
        model = m
        if let s = m.book.note("people|last"), let d = Double(s) { last = Date(timeIntervalSince1970: d) }
        look()
    }

    func look() {
        allowed[.cards] = CNContactStore.authorizationStatus(for: .contacts) == .authorized
        allowed[.events] = EKEventStore.authorizationStatus(for: .event) == .fullAccess
        allowed[.chores] = EKEventStore.authorizationStatus(for: .reminder) == .fullAccess
    }

    /// 아직 묻지 않았으면 묻고, 거절했던 것이면 설정을 연다.
    func ask(_ k: Kind) async {
        let asked: Bool
        switch k {
        case .cards: asked = CNContactStore.authorizationStatus(for: .contacts) != .notDetermined
        case .events: asked = EKEventStore.authorizationStatus(for: .event) != .notDetermined
        case .chores: asked = EKEventStore.authorizationStatus(for: .reminder) != .notDetermined
        }
        if asked, let u = URL(string: UIApplication.openSettingsURLString) { await UIApplication.shared.open(u); return }
        switch k {
        case .cards: _ = try? await contacts.requestAccess(for: .contacts)
        case .events: _ = try? await plans.requestFullAccessToEvents()
        case .chores: _ = try? await plans.requestFullAccessToReminders()
        }
        look()
    }

    var any: Bool { allowed.values.contains(true) }
    static func title(_ k: Kind) -> String { k == .cards ? t("연락처", "Contacts") : k == .events ? t("캘린더", "Calendar") : t("미리 알림", "Reminders") }
    private var device: String { Models.name(ProcessInfo.processInfo.machine) + " " + model.prefs.device.prefix(4) }

    // MARK: 지금 모습

    func snapshot() async throws -> Snapshot {
        var s = Snapshot(device: device, at: Date().ms)
        let c = contacts, e = plans
        if allowed[.cards] == true { s.cards = try await Task.detached { try Cards.all(c) }.value } // 읽지 못한 것을 '하나도 없다'고 적지 않는다
        if allowed[.events] == true { s.events = await Task.detached { Plans.events(e) }.value }
        if allowed[.chores] == true { s.chores = await Plans.chores(e) }
        counts = [.cards: s.cards.count, .events: s.events.count, .chores: s.chores.count]
        return s
    }

    /// 하루에 한 번, 달라진 것이 있을 때만 보관한다.
    func daily() async {
        look()
        guard any, !working, last.map({ Date().timeIntervalSince($0) > 20 * 3600 }) ?? true else { return }
        try? await keep(force: false)
    }

    func keep(force: Bool) async throws {
        guard !working else { return }
        working = true
        defer { working = false }
        let spots = model.spots.filter { $0.place.people && $0.works && (force || model.ready($0)) }
        guard !spots.isEmpty else { if force { throw Trouble.away }; return }
        let s = try await snapshot(), sum = s.sum, at = Date()
        for spot in spots {
            let key = spot.id + "|people"
            if !force, model.book.note(key) == sum { continue }
            let folder = Days.folder(device, at), st = force ? spot.store : spot.quiet
            let json = try JSONEncoder().encode(s)
            if !s.cards.isEmpty { try await st.write(folder + t("연락처", "Contacts") + ".vcf", Data(s.vcf.utf8), type: "text/vcard; charset=utf-8") }
            if !s.events.isEmpty { try await st.write(folder + t("캘린더", "Calendar") + ".ics", Data(s.ics(todo: false).utf8), type: "text/calendar; charset=utf-8") }
            if !s.chores.isEmpty { try await st.write(folder + t("미리 알림", "Reminders") + ".ics", Data(s.ics(todo: true).utf8), type: "text/calendar; charset=utf-8") }
            try await st.write(folder + "snapshot.json", json, type: "application/json") // 이것이 있어야 다 보관한 날이다
            model.book.note(key, sum)
            let mine = try await st.all(Names.people + device + "/", folders: true).filter(\.isFolder).map(\.key)
            for old in Days.extra(mine) { try await st.remove(try await st.all(old).map(\.key)) }
        }
        last = at
        model.book.note("people|last", String(at.timeIntervalSince1970))
    }

    // MARK: 되살리기

    func days(_ s: Spot) async throws -> [Day] {
        var out: [Day] = []
        for d in try await s.store.all(Names.people, folders: true) where d.isFolder {
            for f in try await s.store.all(d.key, folders: true) where f.isFolder { out.append(Day(folder: f.key, device: d.name, name: f.name)) }
        }
        return out.sorted { ($0.name, $0.device) > ($1.name, $1.device) }
    }

    func open(_ s: Spot, _ d: Day) async throws -> Snapshot { try JSONDecoder().decode(Snapshot.self, from: try await s.store.read(d.folder + "snapshot.json")) }

    /// 고른 것을 아이폰에 되살리고, 되살린 수를 돌려준다.
    func restore(cards: [Card], events: [Plan], chores: [Plan]) async throws -> Int {
        var n = 0
        let c = contacts, e = plans
        if !cards.isEmpty { n += try await Task.detached { try Cards.write(c, cards) }.value }
        if !events.isEmpty { n += try await Task.detached { try Plans.write(e, events, todo: false) }.value }
        if !chores.isEmpty { n += try await Task.detached { try Plans.write(e, chores, todo: true) }.value }
        return n
    }
}

/// 연락처와 vCard 사이를 오간다.
enum Cards {
    private static let keys: [CNKeyDescriptor] = [CNContactVCardSerialization.descriptorForRequiredKeys(), CNContactFormatter.descriptorForRequiredKeys(for: .fullName), CNContactImageDataKey as CNKeyDescriptor, CNContactImageDataAvailableKey as CNKeyDescriptor]

    static func read(_ store: CNContactStore) -> [Card] { (try? all(store)) ?? [] }

    static func all(_ store: CNContactStore) throws -> [Card] {
        var out: [Card] = []
        let r = CNContactFetchRequest(keysToFetch: keys)
        r.sortOrder = .userDefault
        try store.enumerateContacts(with: r) { c, _ in
            autoreleasepool { if let card = card(c) { out.append(card) } }
        }
        return out
    }

    static func card(_ c: CNContact) -> Card? {
        guard let d = try? CNContactVCardSerialization.data(with: [c]) else { return nil }
        var text = String(decoding: d, as: UTF8.self)
        if !text.contains("PHOTO"), c.imageDataAvailable, let i = c.imageData.flatMap(UIImage.init(data:)), let j = small(i), let end = text.range(of: "END:VCARD") {
            text.insert(contentsOf: ICS.fold("PHOTO;ENCODING=b;TYPE=JPEG:" + j.base64EncodedString()) + "\r\n", at: end.lowerBound)
        }
        let name = CNContactFormatter.string(from: c, style: .fullName) ?? (c.organizationName.isEmpty ? c.phoneNumbers.first?.value.stringValue ?? c.emailAddresses.first.map { $0.value as String } ?? "" : c.organizationName)
        return Card(id: c.identifier, name: name, vcard: text)
    }

    private static func small(_ i: UIImage) -> Data? {
        let k = min(1, 720 / max(i.size.width, i.size.height, 1)), size = CGSize(width: (i.size.width * k).rounded(), height: (i.size.height * k).rounded())
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        return UIGraphicsImageRenderer(size: size, format: f).image { _ in i.draw(in: CGRect(origin: .zero, size: size)) }.jpegData(compressionQuality: 0.8)
    }

    /// 접힌 줄을 펴서 사진을 꺼낸다.
    static func photo(_ vcard: String) -> Data? {
        let flat = vcard.replacingOccurrences(of: "\r\n ", with: "").replacingOccurrences(of: "\n ", with: "")
        guard let l = flat.split(whereSeparator: \.isNewline).first(where: { $0.hasPrefix("PHOTO") }), let i = l.firstIndex(of: ":") else { return nil }
        return Data(base64Encoded: String(l[l.index(after: i)...]))
    }

    static func write(_ store: CNContactStore, _ cards: [Card]) throws -> Int {
        let r = CNSaveRequest()
        var n = 0
        for c in cards {
            guard let old = try CNContactVCardSerialization.contacts(with: Data(c.vcard.utf8)).first else { continue }
            let picture = old.imageData ?? photo(c.vcard)
            if let now = try? store.unifiedContact(withIdentifier: c.id, keysToFetch: keys).mutableCopy() as? CNMutableContact { // 있으면 그때 내용으로 되돌린다
                now.contactType = old.contactType
                now.namePrefix = old.namePrefix; now.givenName = old.givenName; now.middleName = old.middleName; now.familyName = old.familyName; now.previousFamilyName = old.previousFamilyName; now.nameSuffix = old.nameSuffix; now.nickname = old.nickname
                now.organizationName = old.organizationName; now.departmentName = old.departmentName; now.jobTitle = old.jobTitle
                now.phoneticGivenName = old.phoneticGivenName; now.phoneticMiddleName = old.phoneticMiddleName; now.phoneticFamilyName = old.phoneticFamilyName; now.phoneticOrganizationName = old.phoneticOrganizationName
                now.birthday = old.birthday; now.nonGregorianBirthday = old.nonGregorianBirthday
                now.phoneNumbers = old.phoneNumbers; now.emailAddresses = old.emailAddresses; now.postalAddresses = old.postalAddresses; now.dates = old.dates; now.urlAddresses = old.urlAddresses
                now.contactRelations = old.contactRelations; now.socialProfiles = old.socialProfiles; now.instantMessageAddresses = old.instantMessageAddresses
                if let picture { now.imageData = picture }
                r.update(now)
            } else {
                let new = old.mutableCopy() as! CNMutableContact
                new.imageData = picture
                r.add(new, toContainerWithIdentifier: nil)
            }
            n += 1
        }
        try store.execute(r)
        return n
    }
}

/// 일정과 할 일.
enum Plans {
    private static func rule(_ r: EKRecurrenceRule) -> Rule {
        var o = Rule()
        o.every = [.daily: "DAILY", .weekly: "WEEKLY", .monthly: "MONTHLY", .yearly: "YEARLY"][r.frequency] ?? "WEEKLY"
        o.gap = r.interval
        if let e = r.recurrenceEnd { if e.occurrenceCount > 0 { o.count = e.occurrenceCount } else { o.until = e.endDate?.ms } }
        o.days = (r.daysOfTheWeek ?? []).map { ($0.weekNumber == 0 ? "" : String($0.weekNumber)) + ["SU", "MO", "TU", "WE", "TH", "FR", "SA"][$0.dayOfTheWeek.rawValue - 1] }
        o.monthDays = (r.daysOfTheMonth ?? []).map(\.intValue); o.months = (r.monthsOfTheYear ?? []).map(\.intValue); o.weeks = (r.weeksOfTheYear ?? []).map(\.intValue)
        o.yearDays = (r.daysOfTheYear ?? []).map(\.intValue); o.positions = (r.setPositions ?? []).map(\.intValue)
        return o
    }

    private static func rule(_ o: Rule) -> EKRecurrenceRule {
        let end: EKRecurrenceEnd? = o.count.map { EKRecurrenceEnd(occurrenceCount: $0) } ?? o.until.map { EKRecurrenceEnd(end: Date(timeIntervalSince1970: Double($0) / 1000)) }
        let days = o.days.compactMap { d -> EKRecurrenceDayOfWeek? in
            guard let i = ["SU", "MO", "TU", "WE", "TH", "FR", "SA"].firstIndex(of: String(d.suffix(2))), let w = EKWeekday(rawValue: i + 1) else { return nil }
            return EKRecurrenceDayOfWeek(w, weekNumber: Int(d.dropLast(2)) ?? 0)
        }
        func n(_ a: [Int]) -> [NSNumber]? { a.isEmpty ? nil : a.map { NSNumber(value: $0) } }
        let f: EKRecurrenceFrequency = ["DAILY": .daily, "WEEKLY": .weekly, "MONTHLY": .monthly, "YEARLY": .yearly][o.every] ?? .weekly
        return EKRecurrenceRule(recurrenceWith: f, interval: max(1, o.gap), daysOfTheWeek: days.isEmpty ? nil : days, daysOfTheMonth: n(o.monthDays), monthsOfTheYear: n(o.months), weeksOfTheYear: n(o.weeks), daysOfTheYear: n(o.yearDays), setPositions: n(o.positions), end: end)
    }

    private static func alarms(_ i: EKCalendarItem, _ from: Date?) -> [Int] {
        (i.alarms ?? []).compactMap { a in
            if a.structuredLocation != nil { return nil } // 자리에 닿으면 울리는 것은 옮길 수 없다
            if let d = a.absoluteDate { return from.map { Int(d.timeIntervalSince($0)) } }
            return Int(a.relativeOffset)
        }.sorted()
    }

    static func events(_ store: EKEventStore, now: Date = Date()) -> [Plan] {
        let mine = store.calendars(for: .event).filter { $0.type != .birthday && $0.type != .subscription }
        guard !mine.isEmpty else { return [] }
        var out: [String: Plan] = [:], year: TimeInterval = 365.25 * 86400
        var from = now.addingTimeInterval(-15 * year)
        let end = now.addingTimeInterval(6 * year)
        year *= 3 // 한 번에 4년까지만 찾을 수 있다
        while from < end {
            let to = from.addingTimeInterval(year)
            for e in store.events(matching: store.predicateForEvents(withStart: from, end: to, calendars: mine)) {
                let base = e.calendarItemExternalIdentifier ?? e.eventIdentifier ?? "", id = e.isDetached ? "\(base)#\(e.startDate.ms)" : base
                if out[id] != nil { continue }
                let first = e.hasRecurrenceRules && !e.isDetached ? e.eventIdentifier.flatMap { store.event(withIdentifier: $0) } ?? e : e // 되풀이하는 일정은 맨 처음 것 하나로 적는다
                var p = Plan(id: id, title: first.title ?? "", box: first.calendar?.title ?? "", start: first.startDate.ms, end: first.endDate.ms)
                p.allDay = first.isAllDay; p.zone = (first.timeZone ?? .current).identifier
                p.place = first.location ?? ""; p.note = first.notes ?? ""; p.link = first.url?.absoluteString ?? ""
                p.alarms = alarms(first, first.startDate)
                p.rules = e.isDetached ? [] : (first.recurrenceRules ?? []).map(rule)
                out[id] = p
            }
            from = to
        }
        return out.values.sorted { ($0.start ?? 0, $0.id) < ($1.start ?? 0, $1.id) }
    }

    private static func date(_ c: DateComponents?) -> Date? {
        guard var c else { return nil }
        if c.calendar == nil { c.calendar = Calendar(identifier: .gregorian) }
        return c.date
    }

    static func chores(_ store: EKEventStore) async -> [Plan] {
        let list = store.predicateForReminders(in: nil)
        return await withCheckedContinuation { c in
            store.fetchReminders(matching: list) { all in
                c.resume(returning: (all ?? []).map { r in
                    let due = date(r.dueDateComponents)
                    var p = Plan(id: r.calendarItemExternalIdentifier ?? r.calendarItemIdentifier, title: r.title ?? "", box: r.calendar?.title ?? "", start: date(r.startDateComponents)?.ms, end: due?.ms)
                    p.allDay = r.dueDateComponents.map { $0.hour == nil } ?? false
                    p.zone = (r.timeZone ?? .current).identifier
                    p.place = r.location ?? ""; p.note = r.notes ?? ""; p.link = r.url?.absoluteString ?? ""
                    p.alarms = alarms(r, due); p.rules = (r.recurrenceRules ?? []).map(rule)
                    p.done = r.isCompleted; p.doneAt = r.completionDate?.ms; p.weight = r.priority
                    return p
                }.sorted { $0.id < $1.id })
            }
        }
    }

    private static func box(_ store: EKEventStore, _ name: String, _ kind: EKEntityType) -> EKCalendar? {
        let can = store.calendars(for: kind).filter(\.allowsContentModifications)
        return can.first { $0.title == name } ?? (kind == .event ? store.defaultCalendarForNewEvents : store.defaultCalendarForNewReminders()) ?? can.first
    }

    static func write(_ store: EKEventStore, _ plans: [Plan], todo: Bool) throws -> Int {
        var n = 0
        for p in plans {
            let old = store.calendarItems(withExternalIdentifier: p.id).first { !($0 is EKEvent) == todo && ($0.calendar?.allowsContentModifications ?? false) }
            let at = (todo ? p.end : p.start).map { Date(timeIntervalSince1970: Double($0) / 1000) }
            func fill(_ i: EKCalendarItem) {
                i.title = p.title
                i.location = p.place.isEmpty ? nil : p.place; i.notes = p.note.isEmpty ? nil : p.note; i.url = p.link.isEmpty ? nil : URL(string: p.link)
                i.alarms = p.alarms.map { off in todo ? at.map { EKAlarm(absoluteDate: $0.addingTimeInterval(Double(off))) } ?? EKAlarm(relativeOffset: Double(off)) : EKAlarm(relativeOffset: Double(off)) }
                i.recurrenceRules = p.rules.isEmpty ? nil : p.rules.map(rule)
            }
            if todo {
                let r = old as? EKReminder ?? EKReminder(eventStore: store)
                if old == nil { r.calendar = box(store, p.box, .reminder) }
                guard r.calendar != nil else { continue }
                let parts: Set<Calendar.Component> = p.allDay ? [.year, .month, .day] : [.year, .month, .day, .hour, .minute]
                r.dueDateComponents = at.map { Calendar.current.dateComponents(parts, from: $0) }
                r.startDateComponents = p.start.map { Calendar.current.dateComponents(parts, from: Date(timeIntervalSince1970: Double($0) / 1000)) }
                fill(r)
                r.priority = p.weight
                r.isCompleted = p.done
                if p.done, let d = p.doneAt { r.completionDate = Date(timeIntervalSince1970: Double(d) / 1000) }
                try store.save(r, commit: false)
            } else {
                guard let at, let end = p.end else { continue }
                let e = old as? EKEvent ?? EKEvent(eventStore: store)
                if old == nil { e.calendar = box(store, p.box, .event) }
                guard e.calendar != nil else { continue }
                e.isAllDay = p.allDay
                e.startDate = at; e.endDate = Date(timeIntervalSince1970: Double(end) / 1000)
                if !p.allDay { e.timeZone = TimeZone(identifier: p.zone) }
                fill(e)
                try store.save(e, span: .futureEvents, commit: false)
            }
            n += 1
        }
        try store.commit()
        return n
    }
}
