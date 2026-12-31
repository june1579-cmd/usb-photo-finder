import SwiftUI
import UIKit

/// 두 손가락으로 벌리면 크게(한 줄에 적게), 모으면 작게(한 줄에 많이) 본다. 사진 목록과 드라이브 목록이 함께 쓴다.
@MainActor final class Pinch: NSObject, UIGestureRecognizerDelegate {
    static let steps = [1, 2, 3, 4, 5, 7, 10]
    /// 한 줄에 n 장에서 한 걸음 크게 또는 작게.
    static func next(_ n: Int, bigger: Bool) -> Int { (bigger ? steps.last { $0 < n } : steps.first { $0 > n }) ?? n }

    private weak var view: UICollectionView?
    private let now: () -> Int
    private let set: (Int, IndexPath?, CGFloat) -> Void // 한 줄에 몇 장, 손가락 아래의 칸, 그 칸이 머물 높이
    private let tick = UISelectionFeedbackGenerator()
    private var held: (path: IndexPath?, y: CGFloat) = (nil, 0)
    private var spot = CGPoint.zero

    init(_ v: UICollectionView, now: @escaping () -> Int, set: @escaping (Int, IndexPath?, CGFloat) -> Void) {
        view = v; self.now = now; self.set = set
        super.init()
        let g = UIPinchGestureRecognizer(target: self, action: #selector(pinch(_:)))
        g.delegate = self
        v.addGestureRecognizer(g)
    }

    /// 손가락 아래에 있거나 가장 가까운 칸
    static func path(_ v: UICollectionView, _ p: CGPoint) -> IndexPath? {
        if let i = v.indexPathForItem(at: p) { return i }
        let far: [(IndexPath, CGFloat)] = v.indexPathsForVisibleItems.map { i in
            guard let c = v.layoutAttributesForItem(at: i)?.center else { return (i, .infinity) }
            return (i, hypot(c.x - p.x, c.y - p.y))
        }
        return far.min { $0.1 < $1.1 }?.0
    }

    @objc private func pinch(_ g: UIPinchGestureRecognizer) {
        guard let v = view else { return }
        switch g.state {
        case .began:
            let p = g.location(in: v)
            held = (Pinch.path(v, p), p.y - v.contentOffset.y)
            spot = CGPoint(x: p.x - v.bounds.midX, y: p.y - v.bounds.midY)
            v.isScrollEnabled = false
            tick.prepare()
        case .changed:
            let n = now(), bigger = g.scale > 1.3, to = bigger || g.scale < 0.77 ? Pinch.next(n, bigger: bigger) : n
            if to != n {
                g.scale = 1
                tick.selectionChanged()
                stretch(nil)
                set(to, held.path, held.y)
            } else { stretch(1 + (min(1.3, max(0.77, g.scale)) - 1) * 0.35) } // 다음 걸음까지는 손가락을 조금 따라간다
        default:
            v.isScrollEnabled = true
            stretch(nil)
        }
    }

    /// 안의 그림만 늘였다 줄인다. nil 이면 부드럽게 제자리로. 틀을 늘이면 화면의 다른 것들이 틀의 크기를 다시 재면서 칸이 어긋난다.
    private func stretch(_ k: CGFloat?) {
        guard let l = view?.layer else { return }
        let from = (l.presentation() ?? l).sublayerTransform
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        l.removeAnimation(forKey: "pinch")
        l.sublayerTransform = k.map { CATransform3DMakeAffineTransform(CGAffineTransform(translationX: spot.x * (1 - $0), y: spot.y * (1 - $0)).scaledBy(x: $0, y: $0)) } ?? CATransform3DIdentity
        CATransaction.commit()
        guard k == nil, !CATransform3DIsIdentity(from) else { return }
        let a = CABasicAnimation(keyPath: "sublayerTransform")
        a.fromValue = NSValue(caTransform3D: from)
        a.duration = 0.26
        a.timingFunction = CAMediaTimingFunction(name: .easeOut)
        l.add(a, forKey: "pinch")
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { other === view?.panGestureRecognizer } // 넘기던 손에 한 손가락을 더해도 된다
}

/// 사진 목록의 칸을 놓는다. 셈은 Board 가 한다. 지금 보는 달의 이름은 맨 위에 머문다.
final class Rows: UICollectionViewLayout {
    static let head = UICollectionView.elementKindSectionHeader
    var counts: [Int] = [], columns = 4, months = true
    private(set) var board = Board()

    override func prepare() {
        super.prepare()
        guard let v = collectionView else { return }
        let w = v.bounds.width - v.adjustedContentInset.left - v.adjustedContentInset.right, n = w > 600 ? columns * 2 : columns, h: CGFloat = months ? 40 : 0 // 넓은 화면에서는 두 배로 넣는다
        if board.width != w || board.per != n || board.head != h || board.counts != counts { board = Board(counts: counts, width: w, per: n, head: h) }
    }

    override var collectionViewContentSize: CGSize { CGSize(width: board.width, height: board.height) }
    private var top: CGFloat { collectionView.map { $0.contentOffset.y + $0.adjustedContentInset.top } ?? 0 }

    override func layoutAttributesForItem(at p: IndexPath) -> UICollectionViewLayoutAttributes? {
        guard p.section < board.counts.count, p.item < board.counts[p.section] else { return nil }
        let a = UICollectionViewLayoutAttributes(forCellWith: p)
        a.frame = board.frame(p.section, p.item)
        return a
    }

    override func layoutAttributesForSupplementaryView(ofKind k: String, at p: IndexPath) -> UICollectionViewLayoutAttributes? {
        guard k == Rows.head, board.head > 0, p.section < board.counts.count else { return nil }
        let a = UICollectionViewLayoutAttributes(forSupplementaryViewOfKind: k, with: p)
        a.frame = board.title(p.section, top)
        a.zIndex = 10
        return a
    }

    override func layoutAttributesForElements(in r: CGRect) -> [UICollectionViewLayoutAttributes]? {
        var out: [UICollectionViewLayoutAttributes] = []
        for s in board.parts(r.minY, r.maxY) {
            if let h = layoutAttributesForSupplementaryView(ofKind: Rows.head, at: IndexPath(item: 0, section: s)) { out.append(h) }
            for i in board.items(s, r.minY, r.maxY) { if let a = layoutAttributesForItem(at: IndexPath(item: i, section: s)) { out.append(a) } }
        }
        return out
    }

    override func shouldInvalidateLayout(forBoundsChange b: CGRect) -> Bool { months || b.width != collectionView?.bounds.width }
    override func invalidationContext(forBoundsChange b: CGRect) -> UICollectionViewLayoutInvalidationContext {
        let c = super.invalidationContext(forBoundsChange: b)
        if let v = collectionView, months, b.width == v.bounds.width { // 넘기는 동안에는 맨 위에 머무는 이름만 다시 놓는다
            let i = v.adjustedContentInset.top, a = v.bounds.minY + i, z = b.minY + i
            c.invalidateSupplementaryElements(ofKind: Rows.head, at: board.parts(min(a, z), max(a, z)).map { IndexPath(item: 0, section: $0) })
        }
        return c
    }
}

/// 사진 목록. 몇만 장이어도 가볍게 넘어가도록 UIKit 의 것을 쓴다.
struct Grid: UIViewControllerRepresentable {
    var spot: Spot
    var shots: [Shot]
    var turn: Int
    var months = true                    // 달마다 나눈다. 날짜순이 아니면 나누지 않는다
    @Binding var columns: Int
    var theme: Theme
    @Binding var choosing: Bool
    @Binding var chosen: Set<String>
    @Binding var jump: Int?              // 이 자리로 간다
    var open: (Int) -> Void
    var pull: () async -> Void

    func makeUIViewController(context: Context) -> GridController { GridController() }
    func updateUIViewController(_ v: GridController, context: Context) { v.take(self) }
}

final class GridController: UICollectionViewController {
    private struct Part { var title: String; var from: Int; var count: Int }
    private var me: Grid?
    private var shots: [Shot] = []
    private var parts: [Part] = []
    private var key = ""
    private var pinch: Pinch?
    private let rows = Rows()

    init() { super.init(collectionViewLayout: rows) }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        collectionView.register(TileCell.self, forCellWithReuseIdentifier: "t")
        collectionView.register(MonthHead.self, forSupplementaryViewOfKind: UICollectionView.elementKindSectionHeader, withReuseIdentifier: "h")
        collectionView.alwaysBounceVertical = true
        view.clipsToBounds = true
        collectionView.allowsMultipleSelectionDuringEditing = true
        collectionView.accessibilityIdentifier = "grid"
        let r = UIRefreshControl()
        r.addAction(UIAction { [weak self] _ in Task { await self?.me?.pull(); r.endRefreshing() } }, for: .valueChanged)
        collectionView.refreshControl = r
        pinch = Pinch(collectionView, now: { [weak self] in self?.me?.columns ?? 4 }) { [weak self] n, p, y in self?.zoom(n, p, y) }
    }

    /// 한 줄에 몇 장을 볼지 바꾼다. 손가락 아래의 사진은 그 자리에 머문다.
    private func zoom(_ n: Int, _ p: IndexPath?, _ y: CGFloat) {
        guard let me else { return }
        me.columns = n
        UIView.animate(withDuration: 0.32, delay: 0, usingSpringWithDamping: 0.92, initialSpringVelocity: 0, options: [.allowUserInteraction, .beginFromCurrentState]) { [self] in
            rows.columns = n
            rows.invalidateLayout()
            collectionView.layoutIfNeeded()
            guard let p, let f = rows.layoutAttributesForItem(at: p)?.frame else { return }
            let i = collectionView.adjustedContentInset, end = max(-i.top, rows.collectionViewContentSize.height + i.bottom - collectionView.bounds.height)
            collectionView.contentOffset.y = min(end, max(-i.top, f.midY - y))
            collectionView.layoutIfNeeded()
        } completion: { [weak self] _ in self?.sharpen() }
    }

    func take(_ g: Grid) {
        let old = me
        me = g
        collectionView.backgroundColor = UIColor(g.theme.page)
        let now = "\(g.spot.id)|\(g.turn)|\(g.months)|\(g.shots.count)|\(g.shots.first?.id ?? "")|\(g.shots.last?.id ?? "")|\(Lang.korean)"
        if now != key || g.shots != shots {
            key = now
            shots = g.shots
            parts = g.months ? GridController.months(shots) : shots.isEmpty ? [] : [Part(title: "", from: 0, count: shots.count)]
            rows.counts = parts.map(\.count); rows.months = g.months; rows.columns = g.columns
            rows.invalidateLayout()
            collectionView.reloadData()
        } else if rows.columns != g.columns { rows.columns = g.columns; rows.invalidateLayout(); collectionView.layoutIfNeeded(); sharpen() }
        if g.choosing != collectionView.isEditing {
            collectionView.isEditing = g.choosing
            if !g.choosing { for i in collectionView.indexPathsForSelectedItems ?? [] { collectionView.deselectItem(at: i, animated: false) } }
        }
        if g.choosing { // 화면 밖에서 고르거나 푼 것도 맞춘다
            for i in collectionView.indexPathsForSelectedItems ?? [] where !g.chosen.contains(shots[at(i)].id) { collectionView.deselectItem(at: i, animated: false) }
        }
        if old?.theme != g.theme { collectionView.reloadData() }
        if let j = g.jump, j < shots.count {
            view.layoutIfNeeded()
            let p = path(j)
            collectionView.scrollToItem(at: p, at: .top, animated: false)
            collectionView.contentOffset.y = max(-collectionView.adjustedContentInset.top, collectionView.contentOffset.y - 44)
            DispatchQueue.main.async { g.jump = nil }
        }
    }

    private static func months(_ s: [Shot]) -> [Part] {
        var out: [Part] = [], last = -1
        for (i, x) in s.enumerated() {
            let w = Names.wall(x.taken, x.tz), m = w.year! * 12 + w.month!
            if m != last { out.append(Part(title: Say.month(w.year!, w.month!), from: i, count: 1)); last = m } else { out[out.count - 1].count += 1 }
        }
        return out
    }

    private func at(_ p: IndexPath) -> Int { parts[p.section].from + p.item }
    private func path(_ i: Int) -> IndexPath {
        let s = parts.lastIndex { $0.from <= i } ?? 0
        return IndexPath(item: i - parts[s].from, section: s)
    }

    /// 크게 볼 때는 보이는 칸에 더 또렷한 사진을 넣는다.
    private func sharpen() { for i in collectionView.indexPathsForVisibleItems { if let c = collectionView.cellForItem(at: i) as? TileCell { clear(c, i) } } }
    private func clear(_ c: TileCell, _ i: IndexPath) {
        guard let me, rows.board.side > 170, me.spot.reach == .cable || me.spot.reach == .near else { return }
        let s = shots[at(i)]
        guard s.kind != 1 else { return }
        c.sharpen(me.spot.store, { me.spot.library.book.files(me.spot.id, s.id) }, rows.board.side * traitCollection.displayScale)
    }

    override func numberOfSections(in collectionView: UICollectionView) -> Int { parts.count }
    override func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int { parts[section].count }

    override func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        let c = collectionView.dequeueReusableCell(withReuseIdentifier: "t", for: indexPath) as! TileCell
        if let me { c.show(shots[at(indexPath)], me.spot.store, me.theme); clear(c, indexPath) }
        return c
    }

    override func collectionView(_ collectionView: UICollectionView, viewForSupplementaryElementOfKind kind: String, at indexPath: IndexPath) -> UICollectionReusableView {
        let h = collectionView.dequeueReusableSupplementaryView(ofKind: kind, withReuseIdentifier: "h", for: indexPath) as! MonthHead
        if let me { h.show(parts[indexPath.section].title, Say.shots(parts[indexPath.section].count), me.theme) }
        return h
    }

    override func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) {
        guard let me else { return }
        if collectionView.isEditing { me.chosen.insert(shots[at(indexPath)].id) } else { collectionView.deselectItem(at: indexPath, animated: false); me.open(at(indexPath)) }
    }
    override func collectionView(_ collectionView: UICollectionView, didDeselectItemAt indexPath: IndexPath) { if collectionView.isEditing { me?.chosen.remove(shots[at(indexPath)].id) } }
    override func collectionView(_ collectionView: UICollectionView, shouldBeginMultipleSelectionInteractionAt indexPath: IndexPath) -> Bool { collectionView.isEditing } // 쓸어서 여러 장을 고른다. 고르는 중이 아닐 때의 두 손가락은 크기를 바꾸는 데 쓴다
    override func collectionView(_ collectionView: UICollectionView, didBeginMultipleSelectionInteractionAt indexPath: IndexPath) { me?.choosing = true }
}

final class TileCell: UICollectionViewCell {
    private let picture = UIImageView(), length = UILabel(), mark = UIImageView(), heart = UIImageView(), tick = UIImageView()
    private var job: Task<Void, Never>?, fine: Task<Void, Never>?
    private var tint = UIColor.systemBlue

    override init(frame: CGRect) {
        super.init(frame: frame)
        picture.contentMode = .scaleAspectFill
        picture.clipsToBounds = true
        length.font = .systemFont(ofSize: 11, weight: .semibold); length.textColor = .white
        for v in [length, mark, heart] { v.layer.shadowOpacity = 0.55; v.layer.shadowRadius = 2; v.layer.shadowOffset = .zero; v.layer.shouldRasterize = true; v.layer.rasterizationScale = 3 }
        mark.tintColor = .white; heart.tintColor = .white
        heart.image = UIImage(systemName: "heart.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .semibold))
        for v in [picture, length, mark, heart, tick] { v.translatesAutoresizingMaskIntoConstraints = false; contentView.addSubview(v) }
        NSLayoutConstraint.activate([
            picture.topAnchor.constraint(equalTo: contentView.topAnchor), picture.bottomAnchor.constraint(equalTo: contentView.bottomAnchor), picture.leadingAnchor.constraint(equalTo: contentView.leadingAnchor), picture.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            length.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -5), length.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -4),
            mark.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -5), mark.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 5),
            heart.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 5), heart.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -5),
            tick.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -5), tick.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -5), tick.widthAnchor.constraint(equalToConstant: 22), tick.heightAnchor.constraint(equalToConstant: 22),
        ])
        isAccessibilityElement = true
        accessibilityTraits = .image
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    func show(_ s: Shot, _ store: Store, _ theme: Theme) {
        job?.cancel()
        tint = UIColor(theme.main)
        picture.backgroundColor = UIColor(theme.panel)
        length.text = s.kind == 1 ? Say.long(s.secs) : nil
        mark.image = s.kind == 2 ? UIImage(systemName: "livephoto", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11, weight: .semibold)) : nil
        heart.isHidden = !s.fav
        let w = Say.taken(s.taken, s.tz)
        accessibilityLabel = (s.kind == 1 ? t("동영상", "Video") : t("사진", "Photo")) + ", " + w.day + " " + w.time
        accessibilityIdentifier = "tile"
        picture.image = nil
        guard let n = s.tile else { return blank(s, theme) }
        if let i = Tiles.shared.cached(store.id, n) { picture.image = i; return }
        job = Task { [weak self] in
            let i = await Tiles.shared.image(store, n)
            if !Task.isCancelled { self?.picture.image = i }
        }
    }

    /// 잠깐 머물러 있으면 원본을 받아 또렷하게 바꾼다.
    func sharpen(_ store: Store, _ files: @escaping () -> [FileNote], _ side: CGFloat) {
        fine?.cancel()
        fine = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled, let f = Take.shown(files()), let i = await Tiles.shared.sharp(store, f, side), !Task.isCancelled, let self else { return }
            job?.cancel()
            picture.image = i
        }
    }

    private func blank(_ s: Shot, _ theme: Theme) { // 작은 사진을 만들 수 없는 파일
        picture.image = nil
        length.text = String(Names.split(s.name).ext.dropFirst()).uppercased()
        length.layer.shadowOpacity = 0.55
    }

    override func updateConfiguration(using state: UICellConfigurationState) {
        super.updateConfiguration(using: state)
        tick.isHidden = !state.isEditing
        if !state.isEditing { picture.alpha = 1; length.isHidden = false; return }
        let on = state.isSelected
        length.isHidden = true // 고르는 표와 겹친다
        tick.image = UIImage(systemName: on ? "checkmark.circle.fill" : "circle", withConfiguration: UIImage.SymbolConfiguration(paletteColors: on ? [.white, tint] : [.white]).applying(UIImage.SymbolConfiguration(pointSize: 20)))
        picture.alpha = on ? 0.62 : 1
        accessibilityTraits = on ? [.image, .selected] : .image
    }

    override func prepareForReuse() { super.prepareForReuse(); job?.cancel(); fine?.cancel(); picture.image = nil; length.isHidden = false }
}

final class MonthHead: UICollectionReusableView {
    private let title = UILabel(), count = UILabel()
    override init(frame: CGRect) {
        super.init(frame: frame)
        title.font = .systemFont(ofSize: 17, weight: .bold); count.font = .systemFont(ofSize: 13)
        for v in [title, count] { v.translatesAutoresizingMaskIntoConstraints = false; addSubview(v) }
        NSLayoutConstraint.activate([title.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 14), title.centerYAnchor.constraint(equalTo: centerYAnchor), count.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -14), count.firstBaselineAnchor.constraint(equalTo: title.firstBaselineAnchor)])
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }
    func show(_ a: String, _ b: String, _ theme: Theme) {
        title.text = a; count.text = b
        title.textColor = UIColor(theme.ink); count.textColor = UIColor(theme.dim)
        backgroundColor = UIColor(theme.page).withAlphaComponent(0.94)
        accessibilityTraits = .header
    }
}
