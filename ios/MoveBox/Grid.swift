import SwiftUI
import UIKit

/// 사진 목록. 몇만 장이어도 가볍게 넘어가도록 UIKit 의 것을 쓴다.
struct Grid: UIViewControllerRepresentable {
    var spot: Spot
    var shots: [Shot]
    var turn: Int
    var columns: Int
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
    private var width: CGFloat = 0
    private let flow = UICollectionViewFlowLayout()

    init() {
        flow.minimumInteritemSpacing = 2
        flow.minimumLineSpacing = 2
        flow.sectionHeadersPinToVisibleBounds = true
        super.init(collectionViewLayout: flow)
    }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        collectionView.register(TileCell.self, forCellWithReuseIdentifier: "t")
        collectionView.register(MonthHead.self, forSupplementaryViewOfKind: UICollectionView.elementKindSectionHeader, withReuseIdentifier: "h")
        collectionView.alwaysBounceVertical = true
        collectionView.allowsMultipleSelectionDuringEditing = true
        collectionView.accessibilityIdentifier = "grid"
        let r = UIRefreshControl()
        r.addAction(UIAction { [weak self] _ in Task { await self?.me?.pull(); r.endRefreshing() } }, for: .valueChanged)
        collectionView.refreshControl = r
    }

    func take(_ g: Grid) {
        let old = me
        me = g
        collectionView.backgroundColor = UIColor(g.theme.page)
        let now = "\(g.spot.id)|\(g.turn)|\(g.shots.count)|\(g.shots.first?.id ?? "")|\(g.shots.last?.id ?? "")|\(Lang.korean)"
        if now != key || g.shots != shots {
            key = now
            shots = g.shots
            parts = GridController.months(shots)
            collectionView.reloadData()
        }
        if old?.columns != g.columns { width = 0; view.setNeedsLayout() }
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

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        let w = collectionView.bounds.width - collectionView.adjustedContentInset.left - collectionView.adjustedContentInset.right
        guard w != width, w > 0, let me else { return }
        width = w
        let n = CGFloat(max(2, w > 600 ? me.columns * 2 : me.columns)), side = ((w - (n - 1) * 2) / n * 3).rounded(.down) / 3
        flow.itemSize = CGSize(width: side, height: side)
        flow.headerReferenceSize = CGSize(width: w, height: 40)
        flow.invalidateLayout()
    }

    override func numberOfSections(in collectionView: UICollectionView) -> Int { parts.count }
    override func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int { parts[section].count }

    override func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        let c = collectionView.dequeueReusableCell(withReuseIdentifier: "t", for: indexPath) as! TileCell
        if let me { c.show(shots[at(indexPath)], me.spot.store, me.theme) }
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
    override func collectionView(_ collectionView: UICollectionView, shouldBeginMultipleSelectionInteractionAt indexPath: IndexPath) -> Bool { true } // 쓸어서 여러 장을 고른다
    override func collectionView(_ collectionView: UICollectionView, didBeginMultipleSelectionInteractionAt indexPath: IndexPath) { me?.choosing = true }
}

final class TileCell: UICollectionViewCell {
    private let picture = UIImageView(), length = UILabel(), mark = UIImageView(), heart = UIImageView(), tick = UIImageView()
    private var job: Task<Void, Never>?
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

    override func prepareForReuse() { super.prepareForReuse(); job?.cancel(); picture.image = nil; length.isHidden = false }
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
