import Foundation
#if canImport(SQLite3)
import SQLite3
#else
import CSQLite
#endif

/// 앱 안의 작은 데이터베이스(SQLite). 없어져도 보관한 곳의 기록장에서 다시 만들 수 있다.
final class Base: @unchecked Sendable {
    struct Oops: Error, CustomStringConvertible { var description: String }

    private var db: OpaquePointer?
    private let lock = NSRecursiveLock()
    private var ready: [String: OpaquePointer] = [:]
    private static let copy = unsafeBitCast(-1, to: sqlite3_destructor_type.self)

    init(_ path: String) throws {
        guard sqlite3_open_v2(path, &db, SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_FULLMUTEX, nil) == SQLITE_OK else {
            let why = db.map { String(cString: sqlite3_errmsg($0)) } ?? "open"
            sqlite3_close(db)
            throw Oops(description: why)
        }
        sqlite3_busy_timeout(db, 5000)
        try run("PRAGMA journal_mode=WAL")
        try run("PRAGMA synchronous=NORMAL")
    }

    deinit {
        for s in ready.values { sqlite3_finalize(s) }
        sqlite3_close(db)
    }

    struct Row {
        let s: OpaquePointer
        func int(_ i: Int32) -> Int64 { sqlite3_column_int64(s, i) }
        func num(_ i: Int32) -> Double { sqlite3_column_double(s, i) }
        func text(_ i: Int32) -> String { sqlite3_column_text(s, i).map { String(cString: $0) } ?? "" }
        func null(_ i: Int32) -> Bool { sqlite3_column_type(s, i) == SQLITE_NULL }
        func data(_ i: Int32) -> Data {
            guard let p = sqlite3_column_blob(s, i) else { return Data() }
            return Data(bytes: p, count: Int(sqlite3_column_bytes(s, i)))
        }
    }

    func rows<T>(_ sql: String, _ args: [Any?] = [], _ read: (Row) throws -> T) throws -> [T] {
        lock.lock(); defer { lock.unlock() }
        var s = ready[sql]
        if s == nil {
            guard sqlite3_prepare_v2(db, sql, -1, &s, nil) == SQLITE_OK, let s else { throw Oops(description: String(cString: sqlite3_errmsg(db)) + " · " + sql) }
            ready[sql] = s
        }
        guard let s else { return [] }
        defer { sqlite3_reset(s); sqlite3_clear_bindings(s) }
        for (n, a) in args.enumerated() {
            let i = Int32(n + 1)
            switch a {
            case nil: sqlite3_bind_null(s, i)
            case let v as Int: sqlite3_bind_int64(s, i, Int64(v))
            case let v as Int64: sqlite3_bind_int64(s, i, v)
            case let v as Bool: sqlite3_bind_int64(s, i, v ? 1 : 0)
            case let v as Double: sqlite3_bind_double(s, i, v)
            case let v as String: sqlite3_bind_text(s, i, v, -1, Base.copy)
            case let v as Data: _ = v.withUnsafeBytes { sqlite3_bind_blob(s, i, $0.baseAddress, Int32(v.count), Base.copy) }
            default: throw Oops(description: "쓸 수 없는 값")
            }
        }
        var out: [T] = []
        while true {
            switch sqlite3_step(s) {
            case SQLITE_ROW: out.append(try read(Row(s: s)))
            case SQLITE_DONE: return out
            default: throw Oops(description: String(cString: sqlite3_errmsg(db)) + " · " + sql)
            }
        }
    }

    func run(_ sql: String, _ args: [Any?] = []) throws { _ = try rows(sql, args) { _ in } }

    func one(_ sql: String, _ args: [Any?] = []) -> Int64 { ((try? rows(sql, args) { $0.int(0) }) ?? []).first ?? 0 }

    /// 여러 일을 한꺼번에 적는다. 도중에 잘못되면 하나도 적지 않는다.
    func together(_ body: () throws -> Void) throws {
        lock.lock(); defer { lock.unlock() }
        if sqlite3_get_autocommit(db) == 0 { return try body() }
        try run("BEGIN IMMEDIATE")
        do { try body(); try run("COMMIT") } catch { try? run("ROLLBACK"); throw error }
    }
}
