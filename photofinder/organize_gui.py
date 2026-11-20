"""[정리] 탭 — 인물·사람 수·상황·시간·장소·연속촬영으로 묶어 보고, 복사·이동·삭제·폴더로 내보내기."""
from __future__ import annotations

import csv
import os
import re
import shutil
import time
from collections import OrderedDict

from PySide6.QtCore import QAbstractListModel, QModelIndex, QSize, Qt, QThread, Signal
from PySide6.QtGui import QIcon, QPixmap
from PySide6.QtWidgets import (QAbstractItemView, QApplication, QCheckBox, QComboBox, QDialog, QDialogButtonBox,
                               QFileDialog, QFormLayout, QHBoxLayout, QInputDialog, QLabel, QLineEdit, QListView,
                               QListWidget, QListWidgetItem, QMenu, QMessageBox, QPlainTextEdit, QProgressBar,
                               QPushButton, QRadioButton, QSlider, QSplitter, QTreeWidget, QTreeWidgetItem,
                               QVBoxLayout, QWidget)

from .library import Library
from .organize import Group, Organizer, default_categories

SECTION_ROLE = Qt.UserRole + 1


def safe_name(s: str) -> str:
    s = re.sub(r'[\\/:*?"<>|]+', "_", s).strip().rstrip(".")
    return s[:80] or "이름없음"


def unique_dest(folder: str, name: str) -> str:
    base, ext = os.path.splitext(name)
    p = os.path.join(folder, name)
    i = 2
    while os.path.exists(p):
        p = os.path.join(folder, f"{base} ({i}){ext}")
        i += 1
    return p


# ---------------------------------------------------------------- 분석 스레드
class AnalyzeThread(QThread):
    progress = Signal(str, int, int, dict)
    log = Signal(str)
    failed = Signal(str)

    def __init__(self, folder, lib, faces):
        super().__init__()
        from .analyzer import Analyzer

        self.an = Analyzer(folder, lib, do_faces=faces,
                           on_progress=lambda *a: self.progress.emit(a[0], a[1], a[2], dict(a[3])),
                           on_log=self.log.emit)

    def run(self):
        try:
            self.an.run()
        except Exception as e:  # pragma: no cover
            import traceback

            self.failed.emit(f"{e}\n\n{traceback.format_exc()}")


# ---------------------------------------------------------------- 썸네일 격자
class ThumbModel(QAbstractListModel):
    def __init__(self, page: "OrganizePage"):
        super().__init__()
        self.page = page
        self.pids: list[int] = []
        self.cache: OrderedDict[int, QPixmap] = OrderedDict()
        self.mark: set[int] = set()

    def set_pids(self, pids, mark=None):
        self.beginResetModel()
        self.pids = list(pids)
        self.mark = set(mark or [])
        self.endResetModel()

    def rowCount(self, parent=QModelIndex()):
        return 0 if parent.isValid() else len(self.pids)

    def pixmap(self, pid):
        pm = self.cache.get(pid)
        if pm is None:
            b = self.page.lib.thumb(pid)
            pm = QPixmap()
            if b:
                pm.loadFromData(b)
                pm = pm.scaled(150, 150, Qt.KeepAspectRatio, Qt.SmoothTransformation)
            self.cache[pid] = pm
            if len(self.cache) > 4000:
                self.cache.popitem(last=False)
        else:
            self.cache.move_to_end(pid)
        return pm

    def data(self, idx, role=Qt.DisplayRole):
        pid = self.pids[idx.row()]
        p = self.page.org.photos.get(pid)
        if role == Qt.DecorationRole:
            return self.pixmap(pid)
        if role == Qt.DisplayRole and p:
            star = "★ " if pid in self.mark else ""
            return star + time.strftime("%Y-%m-%d", time.localtime(p.taken))
        if role == Qt.ToolTipRole and p:
            extra = f"\n{p.place}" if p.place else ""
            src = {"exif": "촬영정보", "name": "파일이름", "mtime": "수정일", "video": "동영상정보"}.get(p.taken_src, "")
            return f"{p.path}\n{time.strftime('%Y-%m-%d %H:%M', time.localtime(p.taken))} ({src}){extra}\n사람 {p.npeople}명"
        if role == Qt.UserRole:
            return pid
        return None


# ---------------------------------------------------------------- 분류 목록 편집
class CategoryDialog(QDialog):
    def __init__(self, parent, cats: list[dict], lib: Library, current_pids: list[int]):
        super().__init__(parent)
        self.setWindowTitle("상황·장르 분류 목록 편집")
        self.resize(760, 520)
        self.cats = [dict(c) for c in cats]
        self.lib = lib
        self.current = current_pids
        lay = QHBoxLayout(self)
        left = QVBoxLayout()
        self.lst = QListWidget()
        self.lst.currentRowChanged.connect(self._show)
        left.addWidget(self.lst, 1)
        h = QHBoxLayout()
        for t, fn in [("추가", self._add), ("삭제", self._del), ("위로", lambda: self._move(-1)),
                      ("아래로", lambda: self._move(1)), ("기본값", self._reset)]:
            b = QPushButton(t)
            b.clicked.connect(fn)
            h.addWidget(b)
        left.addLayout(h)
        lay.addLayout(left, 2)
        right = QVBoxLayout()
        form = QFormLayout()
        self.name = QLineEdit()
        form.addRow("분류 이름", self.name)
        self.prompts = QPlainTextEdit()
        self.prompts.setPlaceholderText("한 줄에 하나씩, 영어로 사진을 설명하세요\n예) a photo of surfing on a wave\n예) a painted surfboard")
        form.addRow("AI 설명(영어)", self.prompts)
        self.ex_lbl = QLabel("예시 사진 0장")
        form.addRow("예시 사진", self.ex_lbl)
        right.addLayout(form)
        h = QHBoxLayout()
        b = QPushButton("지금 보고 있는 사진을 예시로 추가")
        b.setToolTip("정리 화면에서 선택한 사진들을 이 분류의 예시로 씁니다 (영어 설명 없이도 분류 가능)")
        b.clicked.connect(self._add_examples)
        h.addWidget(b)
        b = QPushButton("예시 비우기")
        b.clicked.connect(self._clear_examples)
        h.addWidget(b)
        right.addLayout(h)
        tip = QLabel("· 영어 설명이 어려우면 예시 사진만 넣어도 됩니다 (비슷한 사진을 같은 분류로 묶음).\n"
                     "· 단체사진(2명 이상)·1명 사진은 얼굴 수로 따로 묶이므로 여기 넣지 않아도 됩니다.")
        tip.setStyleSheet("color:#5b6773")
        tip.setWordWrap(True)
        right.addWidget(tip)
        bb = QDialogButtonBox(QDialogButtonBox.Ok | QDialogButtonBox.Cancel)
        bb.accepted.connect(self._ok)
        bb.rejected.connect(self.reject)
        right.addStretch(1)
        right.addWidget(bb)
        lay.addLayout(right, 3)
        self._row = -1
        self._fill()

    def _fill(self):
        self.lst.blockSignals(True)
        self.lst.clear()
        for c in self.cats:
            self.lst.addItem(c["name"])
        self.lst.blockSignals(False)
        self._row = -1
        if self.cats:
            self.lst.setCurrentRow(0)

    def _store(self):
        if 0 <= self._row < len(self.cats):
            c = self.cats[self._row]
            c["name"] = self.name.text().strip() or c["name"]
            c["prompts"] = [l.strip() for l in self.prompts.toPlainText().splitlines() if l.strip()]
            self.lst.item(self._row).setText(c["name"])

    def _show(self, row):
        self._store()
        self._row = row
        if 0 <= row < len(self.cats):
            c = self.cats[row]
            self.name.setText(c["name"])
            self.prompts.setPlainText("\n".join(c.get("prompts", [])))
            self.ex_lbl.setText(f"예시 사진 {len(c.get('examples', []))}장")

    def _add(self):
        self._store()
        self.cats.append({"name": f"새 분류 {len(self.cats) + 1}", "prompts": []})
        self._fill()
        self.lst.setCurrentRow(len(self.cats) - 1)

    def _del(self):
        r = self.lst.currentRow()
        if 0 <= r < len(self.cats):
            self.cats.pop(r)
            self._row = -1
            self._fill()

    def _move(self, d):
        self._store()
        r = self.lst.currentRow()
        j = r + d
        if 0 <= r < len(self.cats) and 0 <= j < len(self.cats):
            self.cats[r], self.cats[j] = self.cats[j], self.cats[r]
            self._row = -1
            self._fill()
            self.lst.setCurrentRow(j)

    def _reset(self):
        if QMessageBox.question(self, "분류 목록", "기본 분류 목록으로 되돌릴까요?") == QMessageBox.Yes:
            self.cats = default_categories()
            self._row = -1
            self._fill()

    def _add_examples(self):
        r = self.lst.currentRow()
        if r < 0:
            return
        sel = self.parent().selected_pids() if hasattr(self.parent(), "selected_pids") else []
        if not sel:
            QMessageBox.information(self, "예시 사진", "정리 화면의 사진 격자에서 예시로 쓸 사진을 먼저 선택해 주세요.")
            return
        ex = list(dict.fromkeys(self.cats[r].get("examples", []) + sel))
        self.cats[r]["examples"] = ex
        self.ex_lbl.setText(f"예시 사진 {len(ex)}장")

    def _clear_examples(self):
        r = self.lst.currentRow()
        if r >= 0:
            self.cats[r]["examples"] = []
            self.ex_lbl.setText("예시 사진 0장")

    def _ok(self):
        self._store()
        self.accept()


# ---------------------------------------------------------------- 내보내기
class ExportDialog(QDialog):
    def __init__(self, parent, has_selection: bool):
        super().__init__(parent)
        self.setWindowTitle("폴더로 정리해 내보내기")
        lay = QVBoxLayout(self)
        lay.addWidget(QLabel("어떤 기준으로 폴더를 나눌까요?"))
        self.axis = QComboBox()
        self.axis.addItems(["인물", "사람 수", "상황·장르", "시간 (현재 묶기 방식)", "장소"])
        lay.addWidget(self.axis)
        self.only_sel = QCheckBox("왼쪽에서 선택한 묶음만")
        self.only_sel.setEnabled(has_selection)
        lay.addWidget(self.only_sel)
        h = QHBoxLayout()
        self.copy = QRadioButton("복사 (원본 그대로)")
        self.copy.setChecked(True)
        self.move = QRadioButton("이동")
        h.addWidget(self.copy)
        h.addWidget(self.move)
        lay.addLayout(h)
        note = QLabel("· 한 사진이 여러 묶음에 들어 있으면(예: 여러 사람이 나온 사진) 복사는 묶음마다 넣고,\n"
                      "  이동은 첫 번째 묶음으로만 옮깁니다.\n· 옮긴 기록은 대상 폴더에 CSV 로 남고 [마지막 이동 되돌리기] 로 되돌릴 수 있습니다.")
        note.setStyleSheet("color:#5b6773")
        lay.addWidget(note)
        bb = QDialogButtonBox(QDialogButtonBox.Ok | QDialogButtonBox.Cancel)
        bb.accepted.connect(self.accept)
        bb.rejected.connect(self.reject)
        lay.addWidget(bb)


# ---------------------------------------------------------------- 정리 탭
class OrganizePage(QWidget):
    def __init__(self, main):
        super().__init__()
        self.main = main
        self.lib = Library()
        self.org = Organizer(self.lib)
        self.folder = self.main.settings.value("org_folder", "")
        self.groups: dict[str, Group] = {}
        self.cur_group: Group | None = None
        self.thread: AnalyzeThread | None = None
        self.sections: dict[str, QTreeWidgetItem] = {}
        self._build()

    # ------------------------------------------------------------ 화면
    def _build(self):
        v = QVBoxLayout(self)
        v.setContentsMargins(4, 4, 4, 4)
        h = QHBoxLayout()
        b = QPushButton("정리할 폴더 선택…")
        b.clicked.connect(self.pick_folder)
        h.addWidget(b)
        self.folder_lbl = QLabel(self.folder or "폴더를 선택하세요 (외장하드 전체도 가능)")
        h.addWidget(self.folder_lbl, 1)
        self.chk_faces = QCheckBox("얼굴 분석")
        self.chk_faces.setChecked(True)
        h.addWidget(self.chk_faces)
        self.btn_an = QPushButton("분석 시작 / 이어서")
        self.btn_an.setStyleSheet("QPushButton{font-weight:bold;background:#0b6bcb;color:white;padding:6px 14px;"
                                  "border-radius:6px}QPushButton:disabled{background:#9db6cf}")
        self.btn_an.clicked.connect(self.start_analysis)
        h.addWidget(self.btn_an)
        self.btn_stop = QPushButton("중지")
        self.btn_stop.setEnabled(False)
        self.btn_stop.clicked.connect(self.stop_analysis)
        h.addWidget(self.btn_stop)
        v.addLayout(h)
        h = QHBoxLayout()
        self.status = QLabel("분석한 사진은 PC 에 기억해 두므로, 중간에 멈춰도 다음에 이어서 분석합니다.")
        h.addWidget(self.status, 1)
        self.btn_skipped = QPushButton("건너뛴 파일 보기")
        self.btn_skipped.setToolTip("읽지 못했거나 너무 오래 걸려 건너뛴 파일 목록")
        self.btn_skipped.clicked.connect(self.show_skipped)
        h.addWidget(self.btn_skipped)
        v.addLayout(h)
        self.bar = QProgressBar()
        v.addWidget(self.bar)

        split = QSplitter(Qt.Horizontal)
        v.addWidget(split, 1)
        # 왼쪽: 묶음 트리
        left = QWidget()
        lv = QVBoxLayout(left)
        lv.setContentsMargins(0, 0, 0, 0)
        h = QHBoxLayout()
        h.addWidget(QLabel("시간 묶기"))
        self.time_mode = QComboBox()
        self.time_mode.addItems(["연/월", "이벤트", "이벤트+장소"])
        self.time_mode.setCurrentIndex(int(self.main.settings.value("org_time_mode", 2)))
        self.time_mode.currentIndexChanged.connect(lambda _: self.rebuild(["time"]))
        h.addWidget(self.time_mode)
        h.addWidget(QLabel("끊김"))
        self.gap = QComboBox()
        for t in ["1시간", "3시간", "6시간", "12시간", "하루"]:
            self.gap.addItem(t)
        self.gap.setCurrentIndex(int(self.main.settings.value("org_gap", 1)))
        self.gap.setToolTip("사진 촬영이 이 시간 이상 끊기면 다른 이벤트로 나눕니다")
        self.gap.currentIndexChanged.connect(lambda _: self.rebuild(["time"]))
        h.addWidget(self.gap)
        lv.addLayout(h)
        h = QHBoxLayout()
        h.addWidget(QLabel("분류 기준"))
        h.addWidget(QLabel("넓게"))
        self.cat_sl = QSlider(Qt.Horizontal)
        self.cat_sl.setRange(-15, 25)
        self.cat_sl.setValue(int(self.main.settings.value("org_cat_th", 0)))
        self.cat_sl.sliderReleased.connect(lambda: self.rebuild(["cat"]))
        h.addWidget(self.cat_sl, 1)
        h.addWidget(QLabel("엄격"))
        b = QPushButton("분류 목록 편집…")
        b.clicked.connect(self.edit_categories)
        h.addWidget(b)
        lv.addLayout(h)
        self.tree = QTreeWidget()
        self.tree.setHeaderHidden(True)
        self.tree.setIconSize(QSize(36, 36))
        self.tree.itemSelectionChanged.connect(self._group_selected)
        self.tree.setContextMenuPolicy(Qt.CustomContextMenu)
        self.tree.customContextMenuRequested.connect(self._tree_menu)
        lv.addWidget(self.tree, 1)
        h = QHBoxLayout()
        for t, fn in [("이름 붙이기", self.name_group), ("인물 합치기", self.merge_group),
                      ("기준 사진으로 인물 등록…", self.register_person)]:
            b = QPushButton(t)
            b.clicked.connect(fn)
            h.addWidget(b)
        lv.addLayout(h)
        split.addWidget(left)

        # 오른쪽: 사진 격자
        right = QWidget()
        rv = QVBoxLayout(right)
        rv.setContentsMargins(0, 0, 0, 0)
        self.grp_lbl = QLabel("왼쪽에서 묶음을 고르세요")
        self.grp_lbl.setStyleSheet("font-size:14px;font-weight:bold")
        rv.addWidget(self.grp_lbl)
        self.model = ThumbModel(self)
        self.grid = QListView()
        self.grid.setModel(self.model)
        self.grid.setViewMode(QListView.IconMode)
        self.grid.setResizeMode(QListView.Adjust)
        self.grid.setMovement(QListView.Static)
        self.grid.setUniformItemSizes(True)
        self.grid.setIconSize(QSize(150, 150))
        self.grid.setGridSize(QSize(166, 196))
        self.grid.setLayoutMode(QListView.Batched)
        self.grid.setBatchSize(300)
        self.grid.setSelectionMode(QAbstractItemView.ExtendedSelection)
        self.grid.doubleClicked.connect(lambda _: self.act_open())
        rv.addWidget(self.grid, 1)
        h = QHBoxLayout()
        for t, fn in [("열기", self.act_open), ("폴더에서 보기", self.act_reveal), ("모두 선택", self.grid.selectAll),
                      ("대표 빼고 선택", self.select_non_best), ("이 사람 아님(빼기)", self.reject_faces),
                      ("다른 인물로 옮기기…", self.move_faces)]:
            b = QPushButton(t)
            b.clicked.connect(fn)
            h.addWidget(b)
        h.addStretch(1)
        rv.addLayout(h)
        h = QHBoxLayout()
        for t, fn in [("선택 복사…", lambda: self.act_transfer(False)), ("선택 이동…", lambda: self.act_transfer(True)),
                      ("선택 휴지통으로", self.act_trash), ("폴더로 정리해 내보내기…", self.act_export),
                      ("마지막 이동 되돌리기", self.act_undo)]:
            b = QPushButton(t)
            b.clicked.connect(fn)
            h.addWidget(b)
        h.addStretch(1)
        rv.addLayout(h)
        split.addWidget(right)
        split.setSizes([380, 1000])

    # ------------------------------------------------------------ 폴더·분석
    def pick_folder(self):
        d = QFileDialog.getExistingDirectory(self, "정리할 폴더", self.folder or self.main.root or "")
        if d:
            self.folder = d
            self.folder_lbl.setText(d)
            self.main.settings.setValue("org_folder", d)
            self.reload()

    def start_analysis(self):
        if not self.folder or not os.path.isdir(self.folder):
            QMessageBox.information(self, "정리", "먼저 정리할 폴더를 선택해 주세요.")
            return
        self.thread = AnalyzeThread(self.folder, self.lib, self.chk_faces.isChecked())
        self.thread.progress.connect(self._progress)
        self.thread.log.connect(self.status.setText)
        self.thread.failed.connect(lambda m: QMessageBox.critical(self, "정리", "분석 중 문제가 생겼습니다.\n\n" + m))
        self.thread.finished.connect(self._an_done)
        self.btn_an.setEnabled(False)
        self.btn_stop.setEnabled(True)
        self.t0 = time.time()
        self.thread.start()

    def stop_analysis(self):
        if self.thread:
            self.thread.an.cancel.set()
            self.status.setText("멈추는 중… (지금까지 분석한 것은 저장됩니다)")

    def _progress(self, phase, done, total, st):
        if phase == "walk":
            self.bar.setRange(0, 0)
            self.status.setText(f"사진 목록 읽는 중… {done:,}개")
        elif phase == "analyze":
            self.bar.setRange(0, max(1, total))
            self.bar.setValue(done)
            new = st.get("new", 0)
            el = time.time() - self.t0
            eta = ""
            remain = total - done
            if new > 20 and remain > 0:
                eta = f" · 남은 시간 약 {self.main._fmt_sec(remain / (new / el))}"
            skip = f" · 건너뜀 {st['errors']:,}개" if st.get("errors") else ""
            self.status.setText(f"분석 중 {done:,} / {total:,}{eta} · 찾은 얼굴 {st.get('faces', 0):,}개"
                                f" · 이미 분석된 사진 {st.get('skipped', 0):,}개{skip}")
        elif phase == "done":
            self.bar.setRange(0, 1)
            self.bar.setValue(1)
            err = f" · 건너뛴 파일 {st.get('errors', 0)}개 (오른쪽 [건너뛴 파일 보기])" if st.get("errors") else ""
            self.status.setText(f"분석 완료 · {st.get('files', 0):,}개 ({self.main._fmt_sec(st.get('seconds', 0))}){err}")

    def show_skipped(self):
        if not self.folder:
            return
        rows = self.lib.skipped_under(self.folder)
        dlg = QDialog(self)
        dlg.setWindowTitle(f"건너뛴 파일 {len(rows)}개")
        dlg.resize(820, 420)
        lay = QVBoxLayout(dlg)
        lay.addWidget(QLabel("손상됐거나 너무 오래 걸려 분석하지 못한 파일입니다. 다음 분석 때도 건너뜁니다."))
        te = QPlainTextEdit("\n".join(f"{p}    ← {why}" for p, why in rows) or "(없음)")
        te.setReadOnly(True)
        lay.addWidget(te, 1)
        bb = QDialogButtonBox(QDialogButtonBox.Close)
        retry = bb.addButton("다음 분석 때 다시 시도", QDialogButtonBox.ActionRole)
        retry.clicked.connect(lambda: (self.lib.clear_skipped(self.folder), dlg.accept()))
        bb.rejected.connect(dlg.reject)
        lay.addWidget(bb)
        dlg.exec()

    def _an_done(self):
        self.btn_an.setEnabled(True)
        self.btn_stop.setEnabled(False)
        self.thread = None
        self.reload()

    # ------------------------------------------------------------ 묶음 만들기
    def categories(self):
        return self.lib.get_setting("categories", None) or default_categories()

    def reload(self):
        if not self.folder:
            return
        QApplication.setOverrideCursor(Qt.WaitCursor)
        try:
            n = self.org.load(self.folder)
            self.model.cache.clear()
            if n == 0:
                self.tree.clear()
                self.status.setText("이 폴더는 아직 분석하지 않았습니다. [분석 시작] 을 누르세요.")
                return
            self.rebuild()
        finally:
            QApplication.restoreOverrideCursor()

    def _face_icon(self, fid):
        b = self.lib.face_crop(fid) if fid else None
        if not b:
            return QIcon()
        pm = QPixmap()
        pm.loadFromData(b)
        return QIcon(pm)

    def _photo_icon(self, pid):
        return QIcon(self.model.pixmap(pid)) if pid else QIcon()

    def _add(self, parent, g: Group, icon=None):
        it = QTreeWidgetItem(parent, [f"{g.title}  ({len(g.pids):,})"])
        it.setData(0, Qt.UserRole, g.key)
        self.groups[g.key] = g
        if icon is not None:
            it.setIcon(0, icon)
        for c in g.extra.get("children", []):
            self._add(it, c)
        return it

    def _section(self, key, title):
        old = self.sections.get(key)
        idx = self.tree.indexOfTopLevelItem(old) if old else -1
        expanded = old.isExpanded() if old else key in ("people", "count", "cat")
        if old:
            self.tree.takeTopLevelItem(idx)
        it = QTreeWidgetItem([title])
        f = it.font(0)
        f.setBold(True)
        it.setFont(0, f)
        it.setData(0, SECTION_ROLE, key)
        if idx >= 0:
            self.tree.insertTopLevelItem(idx, it)
        else:
            self.tree.addTopLevelItem(it)
        it.setExpanded(expanded)
        self.sections[key] = it
        return it

    def rebuild(self, which=None):
        if not self.org.photos:
            return
        if which is None:
            self.tree.clear()
            self.sections = {}
            self.groups = {}
            which = ["people", "count", "cat", "time", "place", "burst"]
        s = self.main.settings
        s.setValue("org_time_mode", self.time_mode.currentIndex())
        s.setValue("org_gap", self.gap.currentIndex())
        s.setValue("org_cat_th", self.cat_sl.value())
        QApplication.setOverrideCursor(Qt.WaitCursor)
        try:
            if "people" in which:
                groups, other = self.org.people()
                sec = self._section("people", f"인물  ({sum(1 for g in groups if g.key.startswith('person:'))}명 이름 있음)")
                for g in groups:
                    self._add(sec, g, self._face_icon(g.icon_face))
                if other:
                    self._add(sec, other, self._face_icon(other.icon_face))
            if "count" in which:
                sec = self._section("count", "사람 수")
                for g in self.org.headcount():
                    self._add(sec, g)
            if "cat" in which:
                sec = self._section("cat", "상황·장르")
                try:
                    groups, none = self.org.categories(self.categories(), self.cat_sl.value() / 1000)
                    for g in groups:
                        self._add(sec, g, self._photo_icon(g.pids[0] if g.pids else None))
                    self._add(sec, none)
                except Exception as e:
                    QTreeWidgetItem(sec, [f"(분류 모델을 불러오지 못했습니다: {e})"])
            if "time" in which:
                mode = self.time_mode.currentIndex()
                gap = [1, 3, 6, 12, 24][self.gap.currentIndex()]
                sec = self._section("time", ["시간 (연/월)", "시간 (이벤트)", "시간 (이벤트+장소)"][mode])
                gs = self.org.by_month() if mode == 0 else self.org.events(gap, with_place=(mode == 2))
                for g in gs:
                    self._add(sec, g)
            if "place" in which:
                sec = self._section("place", "장소")
                for g in self.org.by_place():
                    self._add(sec, g)
            if "burst" in which:
                bs = self.org.bursts()
                sec = self._section("burst", f"정리 도우미 · 연속 촬영 묶음 ({len(bs)})")
                allb = Group("burst:all", "연속 촬영 전체 (★ = 가장 선명한 대표)", [p for g in bs for p in g.pids],
                             extra={"best": [g.extra["best"] for g in bs]})
                self._add(sec, allb)
                for g in bs:
                    g.extra["best"] = [g.extra["best"]]
                    self._add(sec, g, self._photo_icon(g.icon_photo))
        finally:
            QApplication.restoreOverrideCursor()
        if self.cur_group and self.cur_group.key in self.groups:
            self._show(self.groups[self.cur_group.key])

    # ------------------------------------------------------------ 선택
    def _group_selected(self):
        items = self.tree.selectedItems()
        if not items:
            return
        key = items[0].data(0, Qt.UserRole)
        if key and key in self.groups:
            self._show(self.groups[key])

    def _show(self, g: Group):
        self.cur_group = g
        pids = sorted(g.pids, key=lambda p: self.org.photos[p].taken if p in self.org.photos else 0)
        self.model.set_pids(pids, g.extra.get("best", []))
        self.grp_lbl.setText(f"{g.title} · {len(pids):,}장")

    def selected_pids(self) -> list[int]:
        return [self.model.pids[i.row()] for i in self.grid.selectionModel().selectedIndexes()]

    def _sel_or_all(self):
        s = self.selected_pids()
        return s if s else list(self.model.pids)

    def select_non_best(self):
        best = self.model.mark
        sm = self.grid.selectionModel()
        sm.clear()
        for i, p in enumerate(self.model.pids):
            if p not in best:
                sm.select(self.model.index(i), sm.SelectionFlag.Select)

    # ------------------------------------------------------------ 인물 관리
    def _cur_face_group(self):
        g = self.cur_group
        if not g or not (g.key.startswith("person:") or g.key.startswith("cluster:") or g.key == "faces:other"):
            QMessageBox.information(self, "인물", "왼쪽 [인물] 에서 사람(얼굴 묶음)을 먼저 고르세요.")
            return None
        return g

    def _ask_person(self, title, label, exclude=None):
        names = [n for pid, n, h in self.lib.persons() if pid != exclude and not h]
        name, ok = QInputDialog.getItem(self, title, label, names, 0, True) if names else \
            QInputDialog.getText(self, title, label)
        name = (name or "").strip()
        return name if ok and name else None

    def name_group(self):
        g = self._cur_face_group()
        if not g:
            return
        if g.key.startswith("person:"):
            pid = g.extra["person"]
            name, ok = QInputDialog.getText(self, "이름 바꾸기", "새 이름:", text=g.title)
            if ok and name.strip():
                existing = {n: i for i, n, h in self.lib.persons()}
                if name.strip() in existing and existing[name.strip()] != pid:
                    self.lib.merge_persons(pid, existing[name.strip()])
                else:
                    self.lib.rename_person(pid, name.strip())
                self.rebuild(["people"])
            return
        name = self._ask_person("이름 붙이기", "이 사람의 이름 (이미 있는 이름을 고르면 합쳐집니다):")
        if not name:
            return
        person = self.lib.add_person(name)
        fids = [f for f, p in g.extra.get("faces", [])]
        if g.key == "faces:other":
            sel = set(self.selected_pids())
            if not sel:
                QMessageBox.information(self, "인물", "'기타 얼굴' 에서는 이 사람이 나온 사진을 먼저 선택해 주세요.")
                return
            fids = [f for f, p in g.extra.get("faces", []) if p in sel]
        self.lib.assign_faces(fids, person, 2)
        self.cur_group = Group(f"person:{person}", name, [])
        self.rebuild(["people"])

    def merge_group(self):
        g = self._cur_face_group()
        if not g:
            return
        exclude = g.extra.get("person")
        name = self._ask_person("인물 합치기", "어느 인물과 합칠까요? (이름을 고르거나 새로 입력)", exclude)
        if not name:
            return
        dst = self.lib.add_person(name)
        if g.key.startswith("person:"):
            self.lib.merge_persons(g.extra["person"], dst)
        else:
            self.lib.assign_faces([f for f, p in g.extra.get("faces", [])], dst, 2)
        self.rebuild(["people"])

    def _faces_in_selection(self):
        g = self._cur_face_group()
        if not g:
            return None, []
        sel = set(self.selected_pids())
        if not sel:
            QMessageBox.information(self, "인물", "오른쪽에서 사진을 먼저 선택해 주세요.")
            return None, []
        return g, [f for f, p in g.extra.get("faces", []) if p in sel]

    def reject_faces(self):
        g, fids = self._faces_in_selection()
        if not fids:
            return
        if g.key.startswith("person:"):
            self.lib.reject_faces(fids, g.extra["person"])
        else:  # 이름 없는 묶음: '확인 안 됨' 으로 두고 다음 묶기에서 다시 판단
            other = self.lib.add_person("__미분류__")
            self.lib.assign_faces(fids, other, 2)
            self.lib.conn().execute("UPDATE persons SET hidden=1 WHERE id=?", (other,))
            self.lib.conn().commit()
        self.rebuild(["people"])

    def move_faces(self):
        g, fids = self._faces_in_selection()
        if not fids:
            return
        name = self._ask_person("다른 인물로 옮기기", "선택한 사진의 이 얼굴은 누구인가요?", g.extra.get("person"))
        if not name:
            return
        dst = self.lib.add_person(name)
        if g.key.startswith("person:"):
            self.lib.reject_faces(fids, g.extra["person"])
        self.lib.assign_faces(fids, dst, 2)
        self.rebuild(["people"])

    def register_person(self):
        from . import faces as F
        from . import media

        name = self._ask_person("기준 사진으로 인물 등록", "등록할 사람 이름:")
        if not name:
            return
        files, _ = QFileDialog.getOpenFileNames(self, f"{name} 의 얼굴이 잘 나온 사진 (여러 장 선택 가능)", "",
                                                "사진 (*.jpg *.jpeg *.png *.heic *.heif *.webp *.bmp)")
        if not files:
            return
        person = self.lib.add_person(name)
        ok, bad = 0, []
        for f in files:
            try:
                img = media.open_query_image(f)
                fs = [x for x in F.detect(img) if x.emb is not None]
                if not fs:
                    bad.append(os.path.basename(f))
                    continue
                self.lib.add_reference_face(person, max(fs, key=lambda x: x.size_px))
                ok += 1
            except Exception:
                bad.append(os.path.basename(f))
        msg = f"{name}: 기준 얼굴 {ok}장 등록"
        if bad:
            msg += f"\n얼굴을 찾지 못한 사진: {', '.join(bad[:10])}"
        QMessageBox.information(self, "인물 등록", msg)
        self.rebuild(["people"])

    def _tree_menu(self, pos):
        it = self.tree.itemAt(pos)
        if not it:
            return
        key = it.data(0, Qt.UserRole)
        if not key or not (key.startswith("person:") or key.startswith("cluster:")):
            return
        m = QMenu(self)
        m.addAction("이름 붙이기 / 바꾸기", self.name_group)
        m.addAction("다른 인물과 합치기", self.merge_group)
        if key.startswith("person:"):
            m.addAction("이름 지우기 (자동 묶음으로 되돌리기)", self.unname_person)
        m.exec(self.tree.viewport().mapToGlobal(pos))

    def unname_person(self):
        g = self.cur_group
        if g and g.key.startswith("person:"):
            if QMessageBox.question(self, "인물", f"'{g.title}' 이름을 지울까요? (사진은 그대로)") == QMessageBox.Yes:
                self.lib.delete_person(g.extra["person"])
                self.rebuild(["people"])

    # ------------------------------------------------------------ 분류 편집
    def edit_categories(self):
        dlg = CategoryDialog(self, self.categories(), self.lib, self.selected_pids())
        if dlg.exec() == QDialog.Accepted:
            self.lib.set_setting("categories", dlg.cats)
            self.rebuild(["cat"])

    # ------------------------------------------------------------ 파일 다루기
    def _paths(self, pids):
        return [(p, self.org.photos[p].path) for p in pids if p in self.org.photos]

    def act_open(self):
        from .gui import open_path

        for _, path in self._paths(self.selected_pids()[:5]):
            open_path(path)

    def act_reveal(self):
        from .gui import reveal_in_folder

        s = self._paths(self.selected_pids()[:1])
        if s:
            reveal_in_folder(s[0][1])

    def _log_path(self, dest):
        return os.path.join(dest, f"정리기록_{time.strftime('%Y%m%d_%H%M%S')}.csv")

    def _do_transfer(self, plan: list[tuple[int, str, str]], move: bool, dest_root: str):
        """plan: (pid, 원본 경로, 대상 폴더)"""
        log = []
        moved = set()
        fail = []
        for pid, src, folder in plan:
            if move and pid in moved:
                continue
            try:
                os.makedirs(folder, exist_ok=True)
                dst = unique_dest(folder, os.path.basename(src))
                if move:
                    shutil.move(src, dst)
                    moved.add(pid)
                    self.lib.moved_photo(pid, dst)
                else:
                    shutil.copy2(src, dst)
                log.append((src, dst, "이동" if move else "복사"))
            except Exception as e:
                fail.append(f"{src}: {e}")
        if log:
            lp = self._log_path(dest_root)
            with open(lp, "w", newline="", encoding="utf-8-sig") as f:
                w = csv.writer(f)
                w.writerow(["원래 위치", "새 위치", "방식"])
                w.writerows(log)
            if move:
                self.main.settings.setValue("org_last_move_log", lp)
        msg = f"{len(log)}개 {'이동' if move else '복사'} 완료."
        if fail:
            msg += f"\n실패 {len(fail)}개:\n" + "\n".join(fail[:8])
        QMessageBox.information(self, "정리", msg)
        if move:
            self.reload()

    def act_transfer(self, move: bool):
        pids = self.selected_pids()
        if not pids:
            QMessageBox.information(self, "정리", "오른쪽에서 사진을 먼저 선택해 주세요. ([모두 선택] 가능)")
            return
        d = QFileDialog.getExistingDirectory(self, "어디로 " + ("옮길까요?" if move else "복사할까요?"),
                                             self.main.settings.value("outdir", ""))
        if not d:
            return
        self.main.settings.setValue("outdir", d)
        self._do_transfer([(p, path, d) for p, path in self._paths(pids)], move, d)

    def act_trash(self):
        pids = self.selected_pids()
        if not pids:
            QMessageBox.information(self, "정리", "오른쪽에서 사진을 먼저 선택해 주세요.")
            return
        if QMessageBox.question(self, "정리", f"선택한 {len(pids)}개 파일을 휴지통으로 보낼까요?\n"
                                "(USB 드라이브는 휴지통이 없어 바로 지워질 수 있습니다)") != QMessageBox.Yes:
            return
        from send2trash import send2trash

        ok, fail = 0, []
        for p, path in self._paths(pids):
            try:
                send2trash(os.path.normpath(path))
                self.lib.delete_photo(p)
                ok += 1
            except Exception as e:
                fail.append(f"{path}: {e}")
        msg = f"{ok}개를 휴지통으로 보냈습니다."
        if fail:
            msg += f"\n실패 {len(fail)}개:\n" + "\n".join(fail[:8])
        QMessageBox.information(self, "정리", msg)
        self.reload()

    def act_export(self):
        if not self.org.photos:
            return
        sel_key = self.cur_group.key if self.cur_group else None
        dlg = ExportDialog(self, sel_key is not None)
        if dlg.exec() != QDialog.Accepted:
            return
        d = QFileDialog.getExistingDirectory(self, "정리한 폴더를 만들 곳", self.main.settings.value("outdir", ""))
        if not d:
            return
        self.main.settings.setValue("outdir", d)
        axis = dlg.axis.currentIndex()
        sec = ["people", "count", "cat", "time", "place"][axis]
        root_item = self.sections.get(sec)
        plan = []

        def walk(item, parts):
            key = item.data(0, Qt.UserRole)
            g = self.groups.get(key) if key else None
            if g is None:
                return
            if g.key in ("faces:other",):
                return
            title = safe_name(g.title)
            kids = [item.child(i) for i in range(item.childCount())]
            if kids:
                for k in kids:
                    walk(k, parts + [title])
            else:
                folder = os.path.join(d, *parts, title)
                for p, path in self._paths(g.pids):
                    plan.append((p, path, folder))

        top = safe_name(dlg.axis.currentText().split(" (")[0])
        if dlg.only_sel.isChecked() and sel_key:
            item = next((it for it in self.tree.findItems("*", Qt.MatchWildcard | Qt.MatchRecursive)
                         if it.data(0, Qt.UserRole) == sel_key), None)
            if item:
                walk(item, [top])
        elif root_item:
            for i in range(root_item.childCount()):
                walk(root_item.child(i), [top])
        if not plan:
            QMessageBox.information(self, "정리", "내보낼 사진이 없습니다.")
            return
        n = len({p for p, _, _ in plan})
        if QMessageBox.question(self, "정리", f"사진 {n:,}장을 '{d}' 안에 '{top}' 기준 폴더로 "
                                f"{'옮길' if dlg.move.isChecked() else '복사할'}까요?") != QMessageBox.Yes:
            return
        QApplication.setOverrideCursor(Qt.WaitCursor)
        try:
            self._do_transfer(plan, dlg.move.isChecked(), d)
        finally:
            QApplication.restoreOverrideCursor()

    def act_undo(self):
        lp = self.main.settings.value("org_last_move_log", "")
        if not lp or not os.path.exists(lp):
            QMessageBox.information(self, "정리", "되돌릴 이동 기록이 없습니다.")
            return
        rows = list(csv.reader(open(lp, encoding="utf-8-sig")))[1:]
        rows = [r for r in rows if len(r) >= 3 and r[2] == "이동"]
        if QMessageBox.question(self, "정리", f"마지막 이동({len(rows)}개)을 원래 자리로 되돌릴까요?\n기록: {lp}") != QMessageBox.Yes:
            return
        ok, fail = 0, []
        for src, dst, _ in rows:
            try:
                if os.path.exists(dst) and not os.path.exists(src):
                    os.makedirs(os.path.dirname(src), exist_ok=True)
                    shutil.move(dst, src)
                    vid, rel, _r = self.lib.key(dst)
                    row = self.lib.conn().execute("SELECT id FROM photos WHERE vol=? AND rel=?", (vid, rel)).fetchone()
                    if row:
                        self.lib.moved_photo(row[0], src)
                    ok += 1
                else:
                    fail.append(dst)
            except Exception as e:
                fail.append(f"{dst}: {e}")
        os.replace(lp, lp.replace(".csv", "_되돌림.csv"))
        self.main.settings.setValue("org_last_move_log", "")
        msg = f"{ok}개를 원래 자리로 되돌렸습니다."
        if fail:
            msg += f"\n되돌리지 못한 파일 {len(fail)}개 (이미 옮겨졌거나 같은 이름이 있음)"
        QMessageBox.information(self, "정리", msg)
        self.reload()

    def shutdown(self):
        if self.thread:
            self.thread.an.cancel.set()
            self.thread.wait(5000)
