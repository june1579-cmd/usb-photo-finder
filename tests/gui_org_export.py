import sys, os, shutil
sys.path.insert(0, ".")
os.environ["LOCALAPPDATA"] = "/tmp/appdata_test"; os.environ["XDG_CACHE_HOME"] = "/tmp/appdata_test"
from PySide6.QtWidgets import QApplication, QFileDialog, QMessageBox, QDialog
from PySide6.QtCore import QSettings
QSettings.setDefaultFormat(QSettings.IniFormat)
import photofinder.organize_gui as og
from photofinder.gui import MainWindow
app = QApplication(sys.argv)
shutil.rmtree("/tmp/exp", ignore_errors=True); os.makedirs("/tmp/exp")
shutil.rmtree("/tmp/orgcopy", ignore_errors=True); shutil.copytree("/tmp/orgdrive", "/tmp/orgcopy")
QFileDialog.getExistingDirectory = staticmethod(lambda *a, **k: "/tmp/exp")
QMessageBox.question = staticmethod(lambda *a, **k: QMessageBox.Yes)
QMessageBox.information = staticmethod(lambda *a, **k: print("INFO:", a[2].splitlines()[0]))
AX = {"i": 0, "move": False}
def fake_exec(self):
    self.axis.setCurrentIndex(AX["i"]); self.move.setChecked(AX["move"]); self.copy.setChecked(not AX["move"]); return QDialog.Accepted
og.ExportDialog.exec = fake_exec
w = MainWindow(); pg = w.org_page
pg.folder = "/tmp/orgcopy"
pg.lib.set_setting("x", 1)
from photofinder.analyzer import Analyzer
Analyzer("/tmp/orgcopy", pg.lib).run()
pg.reload()
AX.update(i=0, move=False); pg.act_export()
AX.update(i=3, move=True); pg.act_export()
for root, dirs, files in os.walk("/tmp/exp"):
    depth = root.count("/") - 2
    if depth <= 3 and files: print(root.replace("/tmp/exp", ""), len(files))
print("left in source:", sum(len(f) for _, _, f in os.walk("/tmp/orgcopy")))
pg.act_undo()
print("after undo source:", sum(len(f) for _, _, f in os.walk("/tmp/orgcopy")))
print("photos in lib under orgcopy:", pg.org.load("/tmp/orgcopy"))
