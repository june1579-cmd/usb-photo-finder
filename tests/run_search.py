import sys, time
sys.path.insert(0, ".")
from photofinder.search import Searcher, SearchOptions
from photofinder.media import open_query_image
q = sys.argv[1]; cache = "--nocache" not in sys.argv; sim = "--nosim" not in sys.argv
opts = SearchOptions(roots=["/tmp/testdrive/drive"], use_cache=cache, find_similar=sim)
s = Searcher(open_query_image(q), opts, query_path=q, on_log=print)
t = time.time(); res = s.run()
print(f"--- {time.time()-t:.1f}s  stats={s.stats}")
for r in res: print(f"{r.score:6.1f}  {r.category:7s} clip={r.clip and round(r.clip,3)} h={r.hdist} v={r.verified}  {r.label:35s} {r.path.replace('/tmp/testdrive/drive/','')}")
