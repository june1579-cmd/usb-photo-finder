import sys, os
sys.path.insert(0, ".")
os.environ["LOCALAPPDATA"] = "/tmp/appdata_test"; os.environ["XDG_CACHE_HOME"] = "/tmp/appdata_test"
from PySide6.QtWidgets import QApplication
from PySide6.QtCore import QTimer, QSettings
from PySide6.QtGui import QFont
QSettings.setDefaultFormat(QSettings.IniFormat)
from photofinder.gui import MainWindow
app = QApplication(sys.argv); app.setFont(QFont("Noto Sans CJK KR", 9))
w = MainWindow(); w.resize(1500, 950); w.show()
pg = w.org_page
pg.folder = "/tmp/orgdrive"; pg.folder_lbl.setText(pg.folder)
w.tabs.setCurrentIndex(1)
pg.start_analysis()
step = {"n": 0}
def check():
    if pg.thread is not None:
        QTimer.singleShot(300, check); return
    app.processEvents()
    top = [pg.tree.topLevelItem(i) for i in range(pg.tree.topLevelItemCount())]
    for t in top:
        print(t.text(0), "|", ", ".join(t.child(j).text(0) for j in range(min(6, t.childCount()))))
    # 첫 인물 묶음 선택 → 이름 붙이기 흉내
    people = pg.sections["people"]; pg.tree.setCurrentItem(people.child(0)); app.processEvents()
    g = pg.cur_group
    person = pg.lib.add_person("테스트인물"); pg.lib.assign_faces([f for f, p in g.extra["faces"]], person, 2)
    pg.rebuild(["people"]); app.processEvents()
    print("after naming:", pg.sections["people"].child(0).text(0))
    pg.tree.setCurrentItem(pg.sections["people"].child(0)); app.processEvents()
    w.grab().save("/tmp/gui_org.png")
    pg.tree.setCurrentItem(pg.sections["time"].child(0)); app.processEvents()
    pg.grid.selectAll(); print("sel", len(pg.selected_pids()))
    app.quit()
QTimer.singleShot(500, check)
app.exec()
