from pathlib import Path
from playwright.sync_api import sync_playwright
import json, mimetypes, shutil, sys
root=Path(__file__).resolve().parents[2]
src=root/'web/static'
out=Path(sys.argv[1]) if len(sys.argv)>1 else Path("phase5-report")
out.mkdir(exist_ok=True,parents=True)
shots=out/'screens'
shots.mkdir(exist_ok=True)
names=['tcp-tls','wss-tls','quic','h2-tls','split-http','ws-plain']
paths=[dict(info=dict(path_id=n+'-demo',carrier=n,state='UP' if i==0 else 'DEGRADED',ewma_rtt=135000000+i*25000000,last_rtt=139000000,loss_rate=i*.04,score=89-31*i,remote_addr='192.0.2.10:9443',remote_node_id='edge-02'),active_streams=18) for i,n in enumerate(names[:2])]
data={'capabilities':dict(controls_enabled=True),'paths':dict(active_paths=paths,max_warm_paths=3),'status':dict(daemon_running=True,peer_reachable=True,role='primary',version='v0.9.12',best_path_id='tcp-tls-demo',routing_mode='hybrid',observed_at='2026-12-13T12:20:11Z',uptime_seconds=12450,best_path_score=89,forwarder_totals=dict(active_streams=18,bytes_sent=143221833,bytes_received=453221910),active_streams=18,bytes_sent=143221833,bytes_received=453221910),'policy':dict(policy=dict(mode='hybrid')),'peers':dict(peers=[dict(node_id='edge-02',name='Edge 02',address='192.0.2.10')]),'transports':dict(transports=[dict(spec=dict(name=n,role='primary' if i==0 else 'backup',enabled=i<3,priority=i+1),availability=dict(available=True)) for i,n in enumerate(names)]),'mappings':dict(mappings=[dict(rule=dict(id='map-'+str(i),protocol='tcp',listen_addr='127.0.0.1:'+str(4433+i),target_addr='127.0.0.1:8443',enabled=True),bytes_sent=2345167,active_streams=8) for i in range(3)]),'logs':dict(entries=['Path state changed · tcp-tls · UP','WSS · DEGRADED · RTT 160 ms'])}
results=[dict(protocol=n,status='PASS',phase='PASS',port=9900+i,avg_rtt_ms=130+i,jitter_ms=3.1,loss_pct=0,upload_mbps=89+i,download_mbps=160+i,score=92-i,progress_pct=100) for i,n in enumerate(names)]
data['panel/settings']=dict(tls_mode='auto',listen_addr='127.0.0.1:8088',controls_enabled=True)
data['ops/telemetry']=dict(system=dict(cpu_percent=24,ram_percent=45))
data['linktest/start']=dict(recommended='tcp-tls',recommended_note='RTT 130 ms',done=True,phase='DONE',mode='full',results=results,progress_pct=100,job_id='demo')
data['status']['node_id']='93b44eff715e5'
data['events']=dict(events=[dict(type=k,timestamp='2026-12-13T12:19:14Z',carrier=c,state=v) for k,c,v in [('path_health','wss-tls','DEGRADED'),('route_switch','tcp-tls','UP'),('path_up','tcp-tls','UP')]])
def intercept(route):
 path=route.request.url.split('?')[0].partition('https://panel.test/')[2]
 if path.startswith('api/v1/'):
  route.fulfill(json=data.get(path[7:],{}))
 elif path in ('','index.html','app.js','style.css','vazirmatn.woff2'):
  route.fulfill(path=src/(path or 'index.html'))
 else: route.abort()
data['auth/status']=dict(authenticated=True,username='operator')
rows=data["status"]["profiles"]=[]
for i,k in enumerate(['UP','RECOVERING','OFF']):
 r=dict(name=['Tehran 01','Edge 02','Node 03'][i],protocol=['TCP + TLS 1.3','WebSocket TLS (CDN)','QUIC'][i],direction=['direct','reverse','direct'][i],state=k,paths=int(i==0),connections=19 if not i else 0,up=32.1,down=58.7,tx=201354678,rx=104567890,rtt=83.7,loss=.8,jitter=3.2)
 if not i:r.update(peer=dict(port_sync=[dict(port=8080,udp=True)],test_sync=dict(progress=100)),history=[dict(at="2026-12-17T17:50:00Z",protocol="tcp-tls",direction="reverse",passed=True,up=33,down=62,rtt=91,jitter=2,loss=0)],best="tcp-tls / reverse")
 rows.append(r)
data['capabilities']['controls_enabled']=True
for r in rows:r.update(peer_id="edge-47281",ports=[8080,4433],observed="2099-01-01T00:00:00Z")
local="a1024ee860ee366918fe64345911f780"
remote="b7ea064b5a6550305780ad646a99a382"
saved=[]
def mock(route):
 if not route.request.url.endswith('/managed'):return intercept(route)
 q=route.request.post_data_json
 if q['action']=='test':return route.fulfill(json=dict(job=dict(node=remote,phase='direct',percent=8)))
 if q['action']=='job':return route.fulfill(json=dict(job=dict(node=remote,phase='complete',percent=100,done=True,best='quic / reverse')))
 here=q.get('node')!=remote
 if q['action']=='save':
  saved.append(q)
  if q['node']=='':return route.fulfill(json=dict(id=local,revision='next',writable=True))
  assert q['node']==remote
 ps=[dict(Name="Atlas",Endpoint="127.0.0.1:15020",Peer=local,Direction="reverse",Enabled=False,MaxMbps=120,MaxConns=100,Mappings=[dict(Listen='127.0.0.1:8088',Target='127.0.0.1:8089',Proxy='v1')])]
 if saved:ps=[saved[-1]['profile']]
 return route.fulfill(json=dict(id=local if here else remote,nodes=[remote] if here else [],profiles=[dict(Name='Tehran 01',Peer='edge-47281',Direction='direct',Enabled=True)] if here else ps,peers=[remote if here else local],can_test=True,writable=True,revision="abc",status=[dict(name='Atlas',state='OFF')]))
with sync_playwright() as pw:
 b=pw.chromium.launch(channel='chrome')
 p=b.new_page()
 p.set_default_timeout(8000)
 errors=[]
 p.on('pageerror',lambda e:errors.append(str(e)))
 p.on('dialog',lambda d:d.accept())
 p.route('**/*',mock)
 p.goto('https://panel.test/')
 for lang,theme,w,h in [('fa','dark',1440,920),('fa','dark',360,800),('fa','light',390,844),('en','dark',768,1024),('en','light',1280,800)]:
  p.set_viewport_size(dict(width=w,height=h))
  p.evaluate("([l,t])=>{localStorage.setItem('raah_daro_lang',l);localStorage.setItem('raah_daro_theme',t)}",[lang,theme])
  p.reload(wait_until='networkidle')
  p.locator('[data-tab=tunnels]:visible').first.click()
  p.evaluate("document.activeElement.blur()")
  assert p.evaluate("document.documentElement.scrollWidth<=innerWidth")
  assert p.locator('.rd-tools [role=switch]').count()==3
  p.locator('#profile-monitor').screenshot(path=shots/f'cards-{lang}-{theme}-{w}.png',style=".skip-link,nav{visibility:hidden!important}")
  p.locator('#mg-open').click()
  p.locator('#mg-node').select_option(remote)
  p.locator('.mg-row button').first.wait_for()
  p.click('#mg-new')
  p.wait_for_timeout(250)
  p.screenshot(path=shots/f'wizard-{lang}-{theme}-{w}.png')
  p.click('#dialog-close')
  grid=p.locator('#managed-box')
  grid.screenshot(path=shots/f'list-{lang}-{theme}-{w}.png')
  p.locator('.mg-row button').first.click()
  p.wait_for_timeout(350)
  p.screenshot(path=shots/f'form-{lang}-{theme}-{w}.png')
  assert p.locator('#mg-Proxy0').input_value()=='v1'
  print(w,p.evaluate("document.documentElement.scrollWidth<=innerWidth"),grid.evaluate("e=>e.scrollWidth<=e.clientWidth+1"),p.locator('#dialog-body').evaluate("e=>[e.clientWidth,e.scrollWidth]"),errors,flush=True)
  if w!=1280: p.locator('#dialog-close').click()
 p.locator('#mg-MaxMbps').fill("71")
 p.locator('#mg-save').click()
 p.locator('#mg-form').wait_for(state='hidden')
 assert saved[-1]['profile']['MaxMbps']==71 and saved[-1]['original']=='Atlas'
 p.locator('#mg-new').click()
 p.fill('#mg-Name','Node 2')
 p.locator('.rd-templates button').nth(0).click()
 assert p.input_value('#mg-Preset')=='throughput' and p.input_value('#mg-Protocol')=='wss-tls'
 p.locator('.rd-templates button').nth(2).click()
 assert p.input_value('#mg-Direction')=='reverse' and p.input_value('#mg-Role')=='Listener'
 p.locator('.rd-templates button').nth(3).click()
 assert p.input_value('#mg-Listen0')=='127.0.0.1:1053' and p.input_value('#mg-Target0')=='127.0.0.1:53'
 assert p.is_checked('#mg-CarryUDP')
 p.locator('.rd-templates button').nth(1).click()
 assert not p.locator('#mg-Listen0').count()
 for _ in range(3):p.click('#mg-next')
 p.fill('#mg-Endpoint' ,'127.0.0.1:18980')
 for _ in range(2):p.click('#mg-next')
 assert p.locator('.rd-summary textarea').input_value().startswith('raahdaro://')
 link=p.locator('.rd-summary textarea').input_value()
 p.click('#mg-save')
 p.locator('#mg-form').wait_for(state='hidden')
 assert saved[-1]['profile']['Endpoint'].startswith('quic://')
 assert not saved[-1]['profile']['Enabled'] and not saved[-1]['original']
 p.select_option('#mg-node','')
 p.wait_for_function("document.querySelector('#mg-node').value==='' && !document.querySelector('#mg-test')")
 p.evaluate("s=>window.prompt=()=>s",link)
 p.click('#mg-import')
 p.wait_for_selector('#mg-form')
 assert p.input_value('#mg-Peer')==remote and p.input_value('#mg-Direction')=='reverse'
 assert not p.is_checked('#mg-Enabled') and p.is_checked('#mg-CarryUDP')
 assert p.input_value('#mg-Endpoint')==saved[-1]['profile']['Endpoint']
 p.click('#dialog-close')
 p.select_option('#mg-node',remote)
 p.wait_for_selector('#mg-test')
 p.click('#mg-import')
 assert not p.locator('#mg-form').is_visible()
 assert 'Check paired nodes' in p.locator('.mg-note').inner_text()
 p.click('#mg-test')
 p.wait_for_function("document.querySelector('.mg-report').textContent.includes('quic / reverse')")
 p.locator('.rd-tools [role=switch]').first.click()
 p.wait_for_timeout(300)
 assert saved[-1]['original']=='Tehran 01' and not saved[-1]['profile']['Enabled']
 print("switch,edit,create,templates,peer import,wrong destination,bidirectional test PASS",errors)
 assert not errors
 b.close()

