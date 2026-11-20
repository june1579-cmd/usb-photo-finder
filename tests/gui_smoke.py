import sys, time
sys.path.insert(0, ".")
from PySide6.QtWidgets import QApplication
from PySide6.QtCore import QTimer, QRect
from PySide6.QtGui import QFont
from photofinder.gui import MainWindow
app = QApplication(sys.argv); app.setFont(QFont("Noto Sans CJK KR", 9))
w = MainWindow(); w.resize(1500, 900); w.show()
w.load_query_file("/tmp/testdrive/query/q_screenshot.png")
w.root = "/tmp/testdrive/drive"; w.root_label.setText(w.root)
w.start_search()
def check():
    if w.thread is None:
        w.table.selectRow(0); app.processEvents()
        w.grab().save("/tmp/gui.png"); print("rows", len(w.model.rows), w.status.text()); app.quit()
    else:
        QTimer.singleShot(300, check)
QTimer.singleShot(500, check)
QTimer.singleShot(4000, lambda: w.grab().save("/tmp/gui_mid.png"))
app.exec()
