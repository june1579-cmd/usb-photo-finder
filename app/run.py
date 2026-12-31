"""소트박스를 시작한다. SortBox.exe 가 이 파일을 실행한다.

  run.py                 엔진과 화면 서버를 연다(창은 SortBox.exe 가 띄운다)
  run.py --worker N F    분석 일꾼(엔진이 스스로 부른다)
"""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

if __name__ == "__main__":
    if len(sys.argv) > 2 and sys.argv[1] == "--worker":
        from sortbox.worker import main

        main(int(sys.argv[2]), sys.argv[3] == "1")
    else:
        from sortbox.server import main

        raise SystemExit(main(sys.argv[1:]))
