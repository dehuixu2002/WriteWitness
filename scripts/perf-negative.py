import json,pathlib,tempfile,subprocess
p=pathlib.Path('internal/perf/bench.go').resolve()
with tempfile.TemporaryDirectory() as d:
 t=pathlib.Path(d)
 s=p.read_text()
 marker='return []MicroResult{micro('
 assert s.count(marker)==1
 (t/'broken.go').write_text(s.replace(marker,'jf.Close();'+marker))
 (t/'overlay').write_text(json.dumps({'Replace':{str(p):str(t/'broken.go')}}))
 subprocess.run(['go','build','-overlay',t/'overlay','-o',t/'ww','./cmd/ww'],check=True)
 assert subprocess.run([t/'ww','perf','--mode','smoke','--out-dir',t]).returncode==2
 assert json.load(open(t/'report.json'))['microBenchmarks'][-1]['opsPerSec']==None
 assert all('invalid' in (t/x).read_text() for x in ['summary.md','cells.csv','micro.csv'])
 print('closed journal probe invalid/2, all formats')
 marker='targetNotes[id] = body'
 if s.count(marker)!=1:
  raise RuntimeError("missing fixture mutation point")
 (t/'broken.go').write_text(s.replace(marker,marker+'; if id > 0 {targetNotes[id] += "altered"}'))
 subprocess.run(['go','build','-overlay',t/'overlay','-o',t/'ww','./cmd/ww'],check=True)
 p=subprocess.run([t/'ww','perf','--mode','smoke','--out-dir',t])
 cells=json.loads((t/'report.json').read_text())['cells']
 if p.returncode not in (1,2) or sum(c['mode']=='full_verification' and c['status']!='pass' for c in cells)!=3:
  raise RuntimeError("wrong stored body passed full verification")
 print('altered target rejected')
