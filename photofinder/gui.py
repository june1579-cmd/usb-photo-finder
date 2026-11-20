"""USB 사진 찾기 — 화면."""
from __future__ import annotations

import csv
import os
import shutil
import string
import subprocess
import sys
import time

from PIL import Image
from PySide6.QtCore import (QAbstractTableModel, QModelIndex, QObject, QPoint, QRect, QRunnable,
                            QSettings, QSize, QSortFilterProxyModel, Qt, QThread, QThreadPool, QTimer,
                            Signal)
from PySide6.QtGui import QAction, QColor, QFont, QIcon, QImage, QKeySequence, QPainter, QPen, QPixmap
from PySide6.QtWidgets import (QAbstractItemView, QApplication, QCheckBox, QComboBox, QFileDialog,
                               QFrame, QGroupBox, QHBoxLayout, QHeaderView, QLabel, QMainWindow,
                               QMessageBox, QProgressBar, QPushButton, QSizePolicy, QSlider, QSplitter,
                               QTableView, QVBoxLayout, QWidget)

from . import media
from .cache import FeatureCache
from .search import SAME, SIMILAR, Result, Searcher, SearchOptions

APP_NAME = "USB 사진 찾기"
VERSION = "1.1.1"


# ---------------------------------------------------------------- PIL <-> Qt
def pil_to_qimage(img: Image.Image) -> QImage:
    img = img.convert("RGBA")
    data = img.tobytes("raw", "RGBA")
    return QImage(data, img.width, img.height, img.width * 4, QImage.Format_RGBA8888).copy()


def qimage_to_pil(q: QImage) -> Image.Image:
    q = q.convertToFormat(QImage.Format_RGBA8888)
    w, h = q.width(), q.height()
    ptr = q.constBits()
    b = bytes(ptr)[: q.bytesPerLine() * h]
    return Image.frombuffer("RGBA", (w, h), b, "raw", "RGBA", q.bytesPerLine(), 1).convert("RGB")


def human_size(n: int) -> str:
    for u in ("B", "KB", "MB", "GB"):
        if n < 1024 or u == "GB":
            return f"{n:.0f} {u}" if u == "B" else f"{n:.1f} {u}"
        n /= 1024
    return str(n)


def open_path(path: str):
    if sys.platform == "win32":
        os.startfile(path)  # type: ignore[attr-defined]
    elif sys.platform == "darwin":
        subprocess.Popen(["open", path])
    else:
        subprocess.Popen(["xdg-open", path])


def reveal_in_folder(path: str):
    if sys.platform == "win32":
        subprocess.Popen(f'explorer /select,"{os.path.normpath(path)}"')
    elif sys.platform == "darwin":
        subprocess.Popen(["open", "-R", path])
    else:
        subprocess.Popen(["xdg-open", os.path.dirname(path)])


def unique_dest(folder: str, name: str) -> str:
    base, ext = os.path.splitext(name)
    p = os.path.join(folder, name)
    i = 2
    while os.path.exists(p):
        p = os.path.join(folder, f"{base} ({i}){ext}")
        i += 1
    return p


# ---------------------------------------------------------------- 드라이브 목록
def list_drives():
    out = []
    if sys.platform == "win32":
        import ctypes

        k32 = ctypes.windll.kernel32
        mask = k32.GetLogicalDrives()
        for i, L in enumerate(string.ascii_uppercase):
            if not mask & (1 << i):
                continue
            root = f"{L}:\\"
            dtype = k32.GetDriveTypeW(ctypes.c_wchar_p(root))
            if dtype not in (2, 3):  # 2 이동식, 3 고정(USB 외장하드도 대부분 여기)
                continue
            name = ctypes.create_unicode_buffer(261)
            ok = k32.GetVolumeInformationW(ctypes.c_wchar_p(root), name, 261, None, None, None, None, 0)
            if not ok:
                continue
            try:
                du = shutil.disk_usage(root)
                sz = f"{du.total / 1e9:,.0f}GB"
            except OSError:
                sz = ""
            kind = "이동식" if dtype == 2 else ("시스템" if L == "C" else "외장/추가")
            label = name.value or "이름 없음"
            out.append((root, f"{L}:  {label}  ({kind}, {sz})", L != "C"))
    else:
        for base in ("/media", "/mnt", "/run/media", "/Volumes"):
            if os.path.isdir(base):
                for root, dirs, _ in os.walk(base):
                    for d in dirs:
                        p = os.path.join(root, d)
                        if os.path.ismount(p):
                            out.append((p, p, True))
                    if root.count(os.sep) > 3:
                        break
    return out


# ---------------------------------------------------------------- 질문 사진 보기 (끌어놓기·붙여넣기·영역 선택)
class QueryView(QFrame):
    changed = Signal()

    def __init__(self):
        super().__init__()
        self.setAcceptDrops(True)
        self.setMinimumSize(300, 240)
        self.setFrameShape(QFrame.StyledPanel)
        self.setStyleSheet("QueryView{background:#f4f6f8;border:2px dashed #9aa7b4;border-radius:10px}")
        self.img: Image.Image | None = None
        self.pix: QPixmap | None = None
        self.path: str | None = None
        self.sel: QRect | None = None       # 이미지 좌표
        self._drag: QPoint | None = None
        self._cur: QRect | None = None      # 위젯 좌표
        self.setCursor(Qt.CrossCursor)

    def set_image(self, img: Image.Image, path: str | None = None):
        self.img = img
        self.path = path
        self.pix = QPixmap.fromImage(pil_to_qimage(img))
        self.sel = None
        self.update()
        self.changed.emit()

    def clear_selection(self):
        self.sel = None
        self.update()
        self.changed.emit()

    def query_image(self) -> Image.Image | None:
        if self.img is None:
            return None
        if self.sel and self.sel.width() > 16 and self.sel.height() > 16:
            r = self.sel
            return self.img.crop((r.left(), r.top(), r.right(), r.bottom()))
        return self.img

    def _geom(self):
        if not self.pix:
            return None
        W, H = self.width() - 12, self.height() - 12
        s = min(W / self.pix.width(), H / self.pix.height())
        w, h = int(self.pix.width() * s), int(self.pix.height() * s)
        return QRect((self.width() - w) // 2, (self.height() - h) // 2, w, h), s

    def paintEvent(self, e):
        super().paintEvent(e)
        p = QPainter(self)
        p.setRenderHint(QPainter.SmoothPixmapTransform)
        g = self._geom()
        if not g:
            p.setPen(QColor("#5b6773"))
            f = p.font()
            f.setPointSize(11)
            p.setFont(f)
            p.drawText(self.rect(), Qt.AlignCenter,
                       "찾을 사진을 여기에 끌어다 놓으세요\n\n또는 Ctrl+V 로 붙여넣기\n(화면 캡처: Win + Shift + S)")
            return
        rect, s = g
        p.drawPixmap(rect, self.pix)
        sel = None
        if self._cur is not None:
            sel = self._cur
        elif self.sel is not None:
            sel = QRect(int(rect.left() + self.sel.left() * s), int(rect.top() + self.sel.top() * s),
                        int(self.sel.width() * s), int(self.sel.height() * s))
        if sel is not None:
            p.fillRect(rect, QColor(0, 0, 0, 90))
            p.drawPixmap(sel, self.pix, QRect(int((sel.left() - rect.left()) / s), int((sel.top() - rect.top()) / s),
                                               int(sel.width() / s), int(sel.height() / s)))
            p.setPen(QPen(QColor("#ff6a00"), 2))
            p.drawRect(sel)

    def mousePressEvent(self, e):
        if self.pix and e.button() == Qt.LeftButton:
            self._drag = e.position().toPoint()
            self._cur = None

    def mouseMoveEvent(self, e):
        if self._drag is not None:
            g = self._geom()
            if g:
                rect, _ = g
                self._cur = QRect(self._drag, e.position().toPoint()).normalized().intersected(rect)
                self.update()

    def mouseReleaseEvent(self, e):
        if self._drag is None:
            return
        g = self._geom()
        cur = self._cur
        self._drag, self._cur = None, None
        if g and cur is not None and cur.width() > 10 and cur.height() > 10:
            rect, s = g
            self.sel = QRect(int((cur.left() - rect.left()) / s), int((cur.top() - rect.top()) / s),
                             int(cur.width() / s), int(cur.height() / s))
        self.update()
        self.changed.emit()

    def dragEnterEvent(self, e):
        if e.mimeData().hasUrls() or e.mimeData().hasImage():
            e.acceptProposedAction()

    def dropEvent(self, e):
        md = e.mimeData()
        if md.hasUrls():
            for u in md.urls():
                if u.isLocalFile():
                    self.window().load_query_file(u.toLocalFile())
                    return
        if md.hasImage():
            self.set_image(qimage_to_pil(QImage(md.imageData())))


# ---------------------------------------------------------------- 결과 표
COLS = ["", "미리보기", "판정", "일치도", "파일 이름", "폴더", "크기", "날짜"]


class ResultModel(QAbstractTableModel):
    def __init__(self):
        super().__init__()
        self.rows: list[Result] = []
        self.index_of: dict[str, int] = {}
        self.checked: set[str] = set()
        self.icons: dict[str, QPixmap] = {}

    def rowCount(self, parent=QModelIndex()):
        return 0 if parent.isValid() else len(self.rows)

    def columnCount(self, parent=QModelIndex()):
        return len(COLS)

    def headerData(self, s, o, role=Qt.DisplayRole):
        if o == Qt.Horizontal and role == Qt.DisplayRole:
            return COLS[s]
        return None

    def flags(self, idx):
        f = Qt.ItemIsEnabled | Qt.ItemIsSelectable
        if idx.column() == 0:
            f |= Qt.ItemIsUserCheckable
        return f

    def data(self, idx, role=Qt.DisplayRole):
        r = self.rows[idx.row()]
        c = idx.column()
        if role == Qt.CheckStateRole and c == 0:
            return Qt.Checked if r.path in self.checked else Qt.Unchecked
        if role == Qt.DecorationRole and c == 1:
            return self.icons.get(r.path)
        if role == Qt.DisplayRole:
            if c == 2:
                return r.label
            if c == 3:
                return f"{r.score:.0f}%"
            if c == 4:
                return os.path.basename(r.path)
            if c == 5:
                return os.path.dirname(r.path)
            if c == 6:
                return human_size(r.size)
            if c == 7:
                return time.strftime("%Y-%m-%d %H:%M", time.localtime(r.mtime))
        if role == Qt.UserRole:  # 정렬용
            return [None, None, (0 if r.category == SAME else 1000) - r.score, r.score, os.path.basename(r.path).lower(),
                    os.path.dirname(r.path).lower(), r.size, r.mtime][c]
        if role == Qt.ForegroundRole and c == 2:
            return QColor("#c0392b") if r.category == SAME else QColor("#2471a3")
        if role == Qt.FontRole and c == 2 and r.category == SAME:
            f = QFont()
            f.setBold(True)
            return f
        if role == Qt.ToolTipRole:
            extra = f"\nAI 유사도 {r.clip:.3f}" if r.clip is not None else ""
            return f"{r.path}\n{r.label}{extra}"
        if role == Qt.TextAlignmentRole and c in (3, 6):
            return int(Qt.AlignRight | Qt.AlignVCenter)
        return None

    def setData(self, idx, value, role=Qt.EditRole):
        if role == Qt.CheckStateRole and idx.column() == 0:
            p = self.rows[idx.row()].path
            if Qt.CheckState(value) == Qt.Checked:
                self.checked.add(p)
            else:
                self.checked.discard(p)
            self.dataChanged.emit(idx, idx)
            return True
        return False

    def upsert(self, r: Result):
        if r.path in self.index_of:
            i = self.index_of[r.path]
            old = self.rows[i]
            if r.thumb is None:
                r.thumb = old.thumb
            self.rows[i] = r
            self.dataChanged.emit(self.index(i, 0), self.index(i, len(COLS) - 1))
        else:
            self.beginInsertRows(QModelIndex(), len(self.rows), len(self.rows))
            self.index_of[r.path] = len(self.rows)
            self.rows.append(r)
            self.endInsertRows()
        if r.thumb is not None and r.path not in self.icons:
            self.set_icon(r.path, r.thumb)

    def set_icon(self, path, img: Image.Image):
        im = img.copy()
        im.thumbnail((96, 96))
        self.icons[path] = QPixmap.fromImage(pil_to_qimage(im))
        if path in self.index_of:
            i = self.index_of[path]
            self.dataChanged.emit(self.index(i, 1), self.index(i, 1))

    def remove(self, path):
        if path not in self.index_of:
            return
        i = self.index_of[path]
        self.beginRemoveRows(QModelIndex(), i, i)
        self.rows.pop(i)
        self.endRemoveRows()
        self.index_of = {r.path: k for k, r in enumerate(self.rows)}
        self.checked.discard(path)
        self.icons.pop(path, None)

    def clear(self):
        self.beginResetModel()
        self.rows, self.index_of, self.checked, self.icons = [], {}, set(), {}
        self.endResetModel()

    def set_checked(self, paths):
        self.checked = set(paths)
        if self.rows:
            self.dataChanged.emit(self.index(0, 0), self.index(len(self.rows) - 1, 0))


class FilterProxy(QSortFilterProxyModel):
    def __init__(self):
        super().__init__()
        self.cat = None
        self.setSortRole(Qt.UserRole)

    def set_cat(self, cat):
        self.cat = cat
        self.invalidateFilter()

    def filterAcceptsRow(self, row, parent):
        if self.cat is None:
            return True
        return self.sourceModel().rows[row].category == self.cat


# ---------------------------------------------------------------- 백그라운드 작업
class SearchThread(QThread):
    progress = Signal(str, int, int, dict)
    result = Signal(object)
    removed = Signal(str)
    log = Signal(str)
    failed = Signal(str)

    def __init__(self, query, opts, query_path):
        super().__init__()
        self.searcher = Searcher(query, opts, query_path,
                                 on_progress=lambda *a: self.progress.emit(a[0], a[1], a[2], dict(a[3])),
                                 on_result=self.result.emit, on_remove=self.removed.emit, on_log=self.log.emit)

    def run(self):
        try:
            self.searcher.run()
        except Exception as e:  # pragma: no cover
            import traceback

            self.failed.emit(f"{e}\n\n{traceback.format_exc()}")

    def stop(self):
        self.searcher.cancel.set()


class ThumbSignals(QObject):
    done = Signal(str, object)


class ThumbJob(QRunnable):
    def __init__(self, r: Result, sig: ThumbSignals):
        super().__init__()
        self.r, self.sig = r, sig

    def run(self):
        try:
            L = media.load_for_search(self.r.path, self.r.kind, fast=True, video_frames=1)
            if L.previews:
                self.sig.done.emit(self.r.path, L.previews[0].image)
        except Exception:
            pass


# ---------------------------------------------------------------- 메인 창
class MainWindow(QMainWindow):
    def __init__(self):
        super().__init__()
        self.setWindowTitle(f"{APP_NAME}  v{VERSION}")
        self.resize(1380, 860)
        self.settings = QSettings("RESEA", "USBPhotoFinder")
        self.thread: SearchThread | None = None
        self.pool = QThreadPool()
        self.pool.setMaxThreadCount(2)
        self.thumb_sig = ThumbSignals()
        self.thumb_sig.done.connect(self._thumb_done)
        self._build()
        self._load_settings()
        QTimer.singleShot(0, self.refresh_drives)

    # ------------------------------------------------------------ UI 구성
    def _build(self):
        from PySide6.QtWidgets import QTabWidget

        self.tabs = QTabWidget()
        self.tabs.setStyleSheet("QTabBar::tab{padding:8px 18px;font-size:13px}")
        self.setCentralWidget(self.tabs)
        central = QWidget()
        self.tabs.addTab(central, "사진 찾기")
        root = QHBoxLayout(central)
        split = QSplitter(Qt.Horizontal)
        root.addWidget(split)

        # 왼쪽: 설정
        left = QWidget()
        lv = QVBoxLayout(left)
        lv.setContentsMargins(4, 4, 4, 4)

        g1 = QGroupBox("① 찾을 사진")
        v1 = QVBoxLayout(g1)
        self.qview = QueryView()
        self.qview.changed.connect(self._query_changed)
        v1.addWidget(self.qview, 1)
        self.qinfo = QLabel("사진 일부만 찾으려면 마우스로 네모를 그려 선택하세요.")
        self.qinfo.setWordWrap(True)
        self.qinfo.setStyleSheet("color:#5b6773")
        v1.addWidget(self.qinfo)
        h = QHBoxLayout()
        b = QPushButton("사진 열기…")
        b.clicked.connect(self.open_query)
        h.addWidget(b)
        b = QPushButton("붙여넣기")
        b.clicked.connect(self.paste_query)
        h.addWidget(b)
        self.btn_clear_sel = QPushButton("선택 해제")
        self.btn_clear_sel.clicked.connect(self.qview.clear_selection)
        h.addWidget(self.btn_clear_sel)
        v1.addLayout(h)
        lv.addWidget(g1, 1)

        g2 = QGroupBox("② 찾을 곳")
        v2 = QVBoxLayout(g2)
        h = QHBoxLayout()
        self.drive_cb = QComboBox()
        self.drive_cb.currentIndexChanged.connect(self._drive_picked)
        h.addWidget(self.drive_cb, 1)
        b = QPushButton("↻")
        b.setToolTip("드라이브 목록 새로고침")
        b.setFixedWidth(34)
        b.clicked.connect(self.refresh_drives)
        h.addWidget(b)
        v2.addLayout(h)
        h = QHBoxLayout()
        self.root_label = QLabel("-")
        self.root_label.setWordWrap(True)
        h.addWidget(self.root_label, 1)
        b = QPushButton("폴더 선택…")
        b.clicked.connect(self.pick_folder)
        h.addWidget(b)
        v2.addLayout(h)
        lv.addWidget(g2)

        g3 = QGroupBox("③ 찾는 방법")
        v3 = QVBoxLayout(g3)
        self.chk_ai = QCheckBox("비슷한 사진까지 찾기 (AI · 처음엔 느림)")
        self.chk_ai.setChecked(True)
        v3.addWidget(self.chk_ai)
        h = QHBoxLayout()
        h.addWidget(QLabel("비슷함 기준"))
        self.sl = QSlider(Qt.Horizontal)
        self.sl.setRange(70, 95)
        self.sl.setValue(82)
        self.sl_lbl = QLabel("82")
        self.sl.valueChanged.connect(lambda v: self.sl_lbl.setText(str(v)))
        h.addWidget(QLabel("넓게"))
        h.addWidget(self.sl, 1)
        h.addWidget(QLabel("엄격"))
        h.addWidget(self.sl_lbl)
        v3.addLayout(h)
        self.chk_ai.toggled.connect(self.sl.setEnabled)
        h = QHBoxLayout()
        self.chk_img = QCheckBox("일반 사진")
        self.chk_heif = QCheckBox("아이폰 HEIC")
        self.chk_raw = QCheckBox("RAW")
        self.chk_vid = QCheckBox("동영상")
        for c in (self.chk_img, self.chk_heif, self.chk_raw, self.chk_vid):
            c.setChecked(True)
            h.addWidget(c)
        v3.addLayout(h)
        h = QHBoxLayout()
        self.chk_cache = QCheckBox("검색하며 본 사진 기억 (다음 검색 빠르게)")
        self.chk_cache.setChecked(True)
        h.addWidget(self.chk_cache, 1)
        b = QPushButton("기억 지우기")
        b.clicked.connect(self.clear_cache)
        h.addWidget(b)
        v3.addLayout(h)
        lv.addWidget(g3)

        h = QHBoxLayout()
        self.btn_go = QPushButton("찾기")
        self.btn_go.setMinimumHeight(46)
        self.btn_go.setStyleSheet("QPushButton{font-size:16px;font-weight:bold;background:#0b6bcb;color:white;"
                                  "border-radius:8px}QPushButton:disabled{background:#9db6cf}")
        self.btn_go.clicked.connect(self.start_search)
        h.addWidget(self.btn_go, 3)
        self.btn_stop = QPushButton("중지")
        self.btn_stop.setMinimumHeight(46)
        self.btn_stop.setEnabled(False)
        self.btn_stop.clicked.connect(self.stop_search)
        h.addWidget(self.btn_stop, 1)
        lv.addLayout(h)
        split.addWidget(left)

        # 가운데: 결과
        mid = QWidget()
        mv = QVBoxLayout(mid)
        mv.setContentsMargins(4, 4, 4, 4)
        self.status = QLabel("찾을 사진을 넣고 [찾기] 를 누르세요.")
        self.status.setStyleSheet("font-size:13px")
        mv.addWidget(self.status)
        self.bar = QProgressBar()
        self.bar.setTextVisible(True)
        mv.addWidget(self.bar)
        h = QHBoxLayout()
        self.filter_cb = QComboBox()
        self.filter_cb.addItems(["전체 보기", "같은 사진만", "비슷한 사진만"])
        self.filter_cb.currentIndexChanged.connect(self._filter_changed)
        h.addWidget(self.filter_cb)
        self.count_lbl = QLabel("")
        h.addWidget(self.count_lbl, 1)
        mv.addLayout(h)

        self.model = ResultModel()
        self.proxy = FilterProxy()
        self.proxy.setSourceModel(self.model)
        self.table = QTableView()
        self.table.setModel(self.proxy)
        self.table.setSortingEnabled(True)
        self.table.setSelectionBehavior(QAbstractItemView.SelectRows)
        self.table.setSelectionMode(QAbstractItemView.ExtendedSelection)
        self.table.setIconSize(QSize(96, 96))
        self.table.verticalHeader().setDefaultSectionSize(100)
        self.table.verticalHeader().hide()
        self.table.setAlternatingRowColors(True)
        hh = self.table.horizontalHeader()
        for i, w in enumerate([28, 104, 230, 64, 220, 260, 80, 130]):
            self.table.setColumnWidth(i, w)
        hh.setSectionResizeMode(5, QHeaderView.Stretch)
        self.table.doubleClicked.connect(lambda _: self.act_open())
        self.table.selectionModel().selectionChanged.connect(self._selection_changed)
        mv.addWidget(self.table, 1)

        h = QHBoxLayout()
        for text, fn in [("열기", self.act_open), ("폴더에서 보기", self.act_reveal),
                         ("같은 사진 모두 체크", self.check_same), ("체크 해제", lambda: self.model.set_checked([]))]:
            b = QPushButton(text)
            b.clicked.connect(fn)
            h.addWidget(b)
        h.addStretch(1)
        for text, fn in [("체크한 것 복사…", self.act_copy), ("체크한 것 이동…", self.act_move),
                         ("체크한 것 휴지통으로", self.act_trash), ("목록 저장(CSV)", self.act_csv)]:
            b = QPushButton(text)
            b.clicked.connect(fn)
            h.addWidget(b)
        mv.addLayout(h)
        split.addWidget(mid)

        # 오른쪽: 크게 보기
        right = QWidget()
        rv = QVBoxLayout(right)
        rv.setContentsMargins(4, 4, 4, 4)
        self.big = QLabel("결과를 누르면\n크게 보여 줍니다")
        self.big.setAlignment(Qt.AlignCenter)
        self.big.setMinimumSize(260, 260)
        self.big.setSizePolicy(QSizePolicy.Ignored, QSizePolicy.Ignored)
        self.big.setStyleSheet("background:#f4f6f8;border-radius:8px;color:#5b6773")
        rv.addWidget(self.big, 1)
        self.big_info = QLabel("")
        self.big_info.setWordWrap(True)
        self.big_info.setTextInteractionFlags(Qt.TextSelectableByMouse)
        rv.addWidget(self.big_info)
        split.addWidget(right)
        split.setSizes([380, 760, 300])

        from .organize_gui import OrganizePage

        self.org_page = OrganizePage(self)
        self.tabs.addTab(self.org_page, "정리 (인물·상황·시간·장소)")
        self._org_loaded = False
        self.tabs.currentChanged.connect(self._tab_changed)

        paste = QAction(self)
        paste.setShortcut(QKeySequence.Paste)
        paste.triggered.connect(self.paste_query)
        self.addAction(paste)

    def _tab_changed(self, i):
        if i == 1 and not self._org_loaded:
            self._org_loaded = True
            self.org_page.reload()

    # ------------------------------------------------------------ 설정 저장
    def _load_settings(self):
        s = self.settings
        self.root = s.value("root", "")
        self.chk_ai.setChecked(s.value("ai", True, type=bool))
        self.sl.setValue(int(s.value("thr", 82)))
        self.chk_vid.setChecked(s.value("video", True, type=bool))
        self.chk_raw.setChecked(s.value("raw", True, type=bool))
        self.chk_heif.setChecked(s.value("heif", True, type=bool))
        self.chk_cache.setChecked(s.value("cache", True, type=bool))
        self.root_label.setText(self.root or "-")

    def _save_settings(self):
        s = self.settings
        s.setValue("root", self.root)
        s.setValue("ai", self.chk_ai.isChecked())
        s.setValue("thr", self.sl.value())
        s.setValue("video", self.chk_vid.isChecked())
        s.setValue("raw", self.chk_raw.isChecked())
        s.setValue("heif", self.chk_heif.isChecked())
        s.setValue("cache", self.chk_cache.isChecked())

    # ------------------------------------------------------------ 질문 사진
    def load_query_file(self, path: str):
        try:
            img = media.open_query_image(path)
        except Exception as e:
            QMessageBox.warning(self, APP_NAME, f"이 파일을 열 수 없습니다.\n{path}\n\n{e}")
            return
        self.qview.set_image(img, path)

    def open_query(self):
        p, _ = QFileDialog.getOpenFileName(self, "찾을 사진 선택", self.settings.value("qdir", ""),
                                           "사진/동영상 (*.jpg *.jpeg *.png *.bmp *.gif *.webp *.tif *.tiff *.heic "
                                           "*.heif *.avif *.dng *.cr2 *.cr3 *.nef *.arw *.mp4 *.mov);;모든 파일 (*)")
        if p:
            self.settings.setValue("qdir", os.path.dirname(p))
            self.load_query_file(p)

    def paste_query(self):
        md = QApplication.clipboard().mimeData()
        if md.hasUrls():
            for u in md.urls():
                if u.isLocalFile() and media.kind_of(u.toLocalFile()):
                    self.load_query_file(u.toLocalFile())
                    return
        if md.hasImage():
            qi = QApplication.clipboard().image()
            if not qi.isNull():
                self.qview.set_image(qimage_to_pil(qi), None)
                return
        self.status.setText("클립보드에 사진이 없습니다. (Win + Shift + S 로 캡처한 뒤 붙여넣기)")

    def _query_changed(self):
        q = self.qview
        if q.img is None:
            return
        src = os.path.basename(q.path) if q.path else "클립보드 이미지"
        sel = f" · 선택 영역 {q.sel.width()}×{q.sel.height()}" if q.sel else ""
        self.qinfo.setText(f"{src} ({q.img.width}×{q.img.height}){sel}\n일부만 찾으려면 마우스로 네모를 그리세요.")

    # ------------------------------------------------------------ 찾을 곳
    def refresh_drives(self):
        self.drive_cb.blockSignals(True)
        self.drive_cb.clear()
        self.drive_cb.addItem("— 드라이브 선택 —", "")
        pick = 0
        for i, (root, label, preferred) in enumerate(list_drives(), 1):
            self.drive_cb.addItem(label, root)
            if self.root and os.path.splitdrive(self.root)[0] and self.root.upper().startswith(root[:2].upper()):
                pick = i
            elif not self.root and preferred and pick == 0:
                pick = i
        self.drive_cb.setCurrentIndex(pick)
        self.drive_cb.blockSignals(False)
        if not self.root and pick:
            self._drive_picked(pick)

    def _drive_picked(self, i):
        root = self.drive_cb.itemData(i)
        if root:
            self.root = root
            self.root_label.setText(root)

    def pick_folder(self):
        d = QFileDialog.getExistingDirectory(self, "찾을 폴더 선택", self.root or "")
        if d:
            self.root = d
            self.root_label.setText(d)

    def clear_cache(self):
        c = FeatureCache()
        n = c.count()
        if QMessageBox.question(self, APP_NAME, f"기억해 둔 사진 정보 {n:,}개를 지울까요?\n(사진 파일은 지워지지 않습니다)") \
                == QMessageBox.Yes:
            c.clear()
        c.close()

    # ------------------------------------------------------------ 검색
    def start_search(self):
        q = self.qview.query_image()
        if q is None:
            QMessageBox.information(self, APP_NAME, "먼저 찾을 사진을 넣어 주세요.")
            return
        if not self.root or not os.path.isdir(self.root):
            QMessageBox.information(self, APP_NAME, "찾을 드라이브나 폴더를 선택해 주세요.")
            return
        self._save_settings()
        opts = SearchOptions(
            roots=[self.root], find_similar=self.chk_ai.isChecked(), sim_threshold=self.sl.value() / 100,
            include_images=self.chk_img.isChecked(), include_heif=self.chk_heif.isChecked(),
            include_raw=self.chk_raw.isChecked(), include_video=self.chk_vid.isChecked(),
            use_cache=self.chk_cache.isChecked())
        qpath = self.qview.path if self.qview.sel is None else None
        self.model.clear()
        self.thread = SearchThread(q, opts, qpath)
        self.thread.progress.connect(self._progress)
        self.thread.result.connect(self._result)
        self.thread.removed.connect(self.model.remove)
        self.thread.failed.connect(lambda m: QMessageBox.critical(self, APP_NAME, "검색 중 문제가 생겼습니다.\n\n" + m))
        self.thread.finished.connect(self._finished)
        self.btn_go.setEnabled(False)
        self.btn_stop.setEnabled(True)
        self.t_start = time.time()
        self.thread.start()

    def stop_search(self):
        if self.thread:
            self.thread.stop()
            self.status.setText("중지하는 중…")

    def _progress(self, phase, done, total, st):
        if phase == "prepare":
            self.status.setText("AI 준비 중…")
            self.bar.setRange(0, 0)
        elif phase == "walk":
            self.status.setText(f"파일 목록 읽는 중… {done:,}개")
            self.bar.setRange(0, 0)
        elif phase == "scan":
            self.bar.setRange(0, max(1, total))
            self.bar.setValue(done)
            el = time.time() - self.t_start
            eta = ""
            if done > 50 and total > done:
                rate = done / max(0.1, el)
                eta = f" · 남은 시간 약 {self._fmt_sec((total - done) / rate)}"
            self.status.setText(f"사진 확인 중 {done:,} / {total:,}{eta} · 기억에서 {st.get('cached', 0):,}개")
        elif phase == "verify":
            self.bar.setRange(0, max(1, total))
            self.bar.setValue(done)
            self.status.setText(f"후보를 원본으로 다시 확인 중 {done:,} / {total:,}")
        elif phase == "done":
            self.bar.setRange(0, 1)
            self.bar.setValue(1)
            err = f" · 읽지 못한 파일 {st.get('errors', 0):,}개" if st.get("errors") else ""
            self.status.setText(f"완료 · {st.get('files', 0):,}개 파일을 {self._fmt_sec(st.get('seconds', 0))} 동안 확인했습니다{err}")
        self._update_counts()

    @staticmethod
    def _fmt_sec(s):
        s = int(s)
        if s < 60:
            return f"{s}초"
        if s < 3600:
            return f"{s // 60}분 {s % 60}초"
        return f"{s // 3600}시간 {s % 3600 // 60}분"

    def _result(self, r: Result):
        self.model.upsert(r)
        if r.thumb is None and r.path not in self.model.icons:
            self.pool.start(ThumbJob(r, self.thumb_sig))
        self._update_counts()

    def _thumb_done(self, path, img):
        self.model.set_icon(path, img)

    def _update_counts(self):
        same = sum(1 for r in self.model.rows if r.category == SAME)
        sim = len(self.model.rows) - same
        self.count_lbl.setText(f"  같은 사진 {same:,}개 · 비슷한 사진 {sim:,}개")

    def _finished(self):
        self.btn_go.setEnabled(True)
        self.btn_stop.setEnabled(False)
        if self.thread and self.thread.searcher.cancel.is_set():
            self.status.setText("중지했습니다. 지금까지 찾은 결과를 보여 줍니다.")
        self.table.sortByColumn(2, Qt.AscendingOrder)
        self.thread = None
        self._update_counts()

    def _filter_changed(self, i):
        self.proxy.set_cat([None, SAME, SIMILAR][i])

    # ------------------------------------------------------------ 결과 다루기
    def _selected(self) -> list[Result]:
        rows = {self.proxy.mapToSource(i).row() for i in self.table.selectionModel().selectedRows()}
        return [self.model.rows[r] for r in sorted(rows)]

    def _checked(self) -> list[Result]:
        out = [r for r in self.model.rows if r.path in self.model.checked]
        if not out:
            out = self._selected()
        return out

    def _selection_changed(self):
        sel = self._selected()
        if not sel:
            return
        r = sel[0]
        try:
            img = media.load_for_verify(r.path, r.kind, r.t)
            pm = QPixmap.fromImage(pil_to_qimage(img))
            self.big.setPixmap(pm.scaled(self.big.size(), Qt.KeepAspectRatio, Qt.SmoothTransformation))
        except Exception:
            self.big.setText("미리보기를 만들 수 없습니다")
        wh = f"{r.width}×{r.height} · " if r.width else ""
        sim = f"<br>AI 유사도 {r.clip * 100:.1f}%" if r.clip is not None else ""
        self.big_info.setText(f"<b>{r.label}</b> ({r.score:.0f}%)<br>{wh}{human_size(r.size)}{sim}<br>"
                              f"<span style='color:#5b6773'>{r.path}</span>")

    def check_same(self):
        self.model.set_checked([r.path for r in self.model.rows if r.category == SAME])

    def act_open(self):
        for r in self._selected()[:5]:
            open_path(r.path)

    def act_reveal(self):
        sel = self._selected()
        if sel:
            reveal_in_folder(sel[0].path)

    def _transfer(self, move: bool):
        items = self._checked()
        if not items:
            QMessageBox.information(self, APP_NAME, "체크(또는 선택)한 결과가 없습니다.")
            return
        d = QFileDialog.getExistingDirectory(self, "어디로 " + ("옮길까요?" if move else "복사할까요?"),
                                             self.settings.value("outdir", ""))
        if not d:
            return
        self.settings.setValue("outdir", d)
        ok, fail = 0, []
        for r in items:
            try:
                dst = unique_dest(d, os.path.basename(r.path))
                if move:
                    shutil.move(r.path, dst)
                    self.model.remove(r.path)
                else:
                    shutil.copy2(r.path, dst)
                ok += 1
            except Exception as e:
                fail.append(f"{r.path}: {e}")
        msg = f"{ok}개 {'옮겼' if move else '복사했'}습니다."
        if fail:
            msg += f"\n실패 {len(fail)}개:\n" + "\n".join(fail[:10])
        QMessageBox.information(self, APP_NAME, msg)

    def act_copy(self):
        self._transfer(False)

    def act_move(self):
        self._transfer(True)

    def act_trash(self):
        items = self._checked()
        if not items:
            QMessageBox.information(self, APP_NAME, "체크(또는 선택)한 결과가 없습니다.")
            return
        if QMessageBox.question(self, APP_NAME, f"{len(items)}개 파일을 휴지통으로 보낼까요?\n"
                                "(USB 드라이브에 따라 휴지통 없이 바로 지워질 수 있습니다)") != QMessageBox.Yes:
            return
        from send2trash import send2trash

        ok, fail = 0, []
        for r in items:
            try:
                send2trash(os.path.normpath(r.path))
                self.model.remove(r.path)
                ok += 1
            except Exception as e:
                fail.append(f"{r.path}: {e}")
        msg = f"{ok}개를 휴지통으로 보냈습니다."
        if fail:
            msg += f"\n실패 {len(fail)}개:\n" + "\n".join(fail[:10])
        QMessageBox.information(self, APP_NAME, msg)

    def act_csv(self):
        if not self.model.rows:
            return
        p, _ = QFileDialog.getSaveFileName(self, "목록 저장", "사진찾기_결과.csv", "CSV (*.csv)")
        if not p:
            return
        with open(p, "w", newline="", encoding="utf-8-sig") as f:
            w = csv.writer(f)
            w.writerow(["판정", "설명", "일치도", "AI유사도", "파일", "크기(바이트)", "수정일", "동영상위치(초)"])
            for r in self.model.rows:
                w.writerow(["같은 사진" if r.category == SAME else "비슷한 사진", r.label, r.score,
                            "" if r.clip is None else round(r.clip, 4), r.path, r.size,
                            time.strftime("%Y-%m-%d %H:%M:%S", time.localtime(r.mtime)),
                            "" if r.t is None else round(r.t, 1)])

    def closeEvent(self, e):
        self._save_settings()
        self.org_page.shutdown()
        if self.thread:
            self.thread.stop()
            self.thread.wait(3000)
        super().closeEvent(e)


def main():
    if sys.platform == "win32":
        try:
            import ctypes

            ctypes.windll.shell32.SetCurrentProcessExplicitAppUserModelID("RESEA.USBPhotoFinder")
        except Exception:
            pass
    app = QApplication(sys.argv)
    app.setApplicationName(APP_NAME)
    if sys.platform == "win32":
        app.setFont(QFont("Malgun Gothic", 9))
    icon = os.path.join(getattr(sys, "_MEIPASS", os.path.dirname(os.path.abspath(__file__)) + "/.."), "app.ico")
    if os.path.exists(icon):
        app.setWindowIcon(QIcon(icon))
    w = MainWindow()
    w.show()
    if len(sys.argv) > 1 and os.path.isfile(sys.argv[1]):
        w.load_query_file(sys.argv[1])
    code = app.exec()
    w.settings.sync()
    # 멈춘 파일을 읽던 작업 스레드가 남아 있어도 창을 닫으면 바로 끝나도록
    os._exit(code)
