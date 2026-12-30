import Foundation
#if canImport(FoundationXML)
import FoundationXML
#endif

/// 저장소가 돌려주는 작은 XML 을 읽는다.
final class XML: NSObject, XMLParserDelegate {
    final class Node {
        let name: String
        var text = ""
        var children: [Node] = []
        init(_ name: String) { self.name = name }
        subscript(_ name: String) -> String? { children.first { $0.name == name }?.text }
        func all(_ name: String) -> [Node] { children.filter { $0.name == name } }
    }

    private var stack = [Node("")]

    static func read(_ data: Data) -> Node? {
        let me = XML(), parser = XMLParser(data: data)
        parser.shouldProcessNamespaces = false
        parser.delegate = me
        guard parser.parse() else { return nil }
        return me.stack[0].children.first
    }

    func parser(_ parser: XMLParser, didStartElement name: String, namespaceURI: String?, qualifiedName: String?, attributes: [String: String] = [:]) {
        let n = Node(name)
        stack[stack.count - 1].children.append(n)
        stack.append(n)
    }

    func parser(_ parser: XMLParser, foundCharacters string: String) { stack[stack.count - 1].text += string }
    func parser(_ parser: XMLParser, didEndElement name: String, namespaceURI: String?, qualifiedName: String?) { stack.removeLast() }

    static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;").replacingOccurrences(of: ">", with: "&gt;").replacingOccurrences(of: "\"", with: "&quot;")
    }
}
