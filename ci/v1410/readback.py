#!/usr/bin/env python3
"""Assert actual product API data, not simulator or direct broker reads."""
from lab_api import *
from math import isclose
import re,subprocess,hashlib
admin, tenant=init()
state=read_private('p011-bound-ids.json')
assert set(state)=={'GRID','PV','BAT'}

def equal_number(v,w):
    return (v is w) if isinstance(w,bool) else not isinstance(v,bool) and isinstance(v,(float,int)) and isclose(v,w,rel_tol=0,abs_tol=1e-8)

def wait_for(label, fn, seconds=180):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            if fn():
                print('PASS',label,flush=True)
                return
        except (RuntimeError, TimeoutError, urllib.error.URLError):
            pass
        time.sleep(5)
    raise RuntimeError('Timed out: '+label)

def discovered(info,bound):
    result=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':info['voucher'],'page':1,'page_size':10})
    return any(r.get('device_number')==info['device_number'] and r.get('is_bind',False)==bound for r in result.get('list',[]))

def current(info):
    device=info['device_id']
    got=api('GET','/api/v1/telemetry/datas/current/'+device,tenant)
    if not isinstance(got,list): return False
    fields={row.get('key'):row.get('value') for row in got if row.get('device_id')==device and row.get('ts') is not None}
    return all(equal_number(fields.get(k),v) for k,v in info['expected'].items())

def history(info):
    device=info['device_id']; now=int(time.time())
    for key,value in info['expected'].items():
        rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':device,'key':key,'start_time':now-600,'end_time':now+1})
        if not isinstance(rows,list) or not any(r.get('device_id')==device and r.get('key')==key and r.get('ts') is not None and equal_number(r.get('value'),value) for r in rows): return False
    return True

def online(info):
    status=api('GET','/api/v1/device/online/status/'+info['device_id'],tenant)
    return status.get('is_online')==1 and status.get('device_status')==1

for task,info in state.items():
    wait_for(task+' bound device discovery',lambda:discovered(info,True))
    wait_for(task+' exact current values through tenant API',lambda:current(info))
    wait_for(task+' exact history data through tenant API',lambda:history(info))
    wait_for(task+' online through tenant API',lambda:online(info))
# Actual per-device platform voucher identity is different for each binding;
# second tenant may not see the first tenant's device or its measurements.
vouchers=set()
for info in state.values():
    detail=api('GET','/api/v1/device/detail/'+info['device_id'],tenant)
    v=detail.get('voucher')
    if isinstance(v,str):v=json.loads(v)
    assert isinstance(v,dict) and isinstance(v.get('username'),str) and v['username']
    vouchers.add(v['username'])
assert len(vouchers)==3
foreign={'email':'tp819-lab-foreign@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**foreign,'name':'TP819 Foreign Lab','phone_number':'2025550199','remark':'isolated cross-tenant negative'})
foreign_token=login(foreign)
for info in state.values():
    for path in ('/api/v1/device/detail/','/api/v1/telemetry/datas/current/'):
        try:
            denied=api('GET',path+info['device_id'],foreign_token)
        except RuntimeError:
            pass
        else:
            assert denied in (None,[],{}), 'foreign tenant retrieved a target record'
print('PASS distinct actual per-device vouchers and foreign tenant read rejected',flush=True)
# Each negative phase is entirely synthetic and uses an independent response.
# For every failed sample, actual platform must go offline while retaining
# valid current values and history; bogus sentinel readings never appear.
fixture=ROOT.parent/'private'/'fixture-state'/'state.json'
def change(phase):
    assert phase in ('baseline','non_user','bad_crc','wrong_serial','recovery')
    tmp=fixture.with_suffix('.tmp')
    tmp.write_text(json.dumps({'phase':phase}))
    tmp.chmod(0o644)
    tmp.replace(fixture)
def offline(info):
    status=api('GET','/api/v1/device/online/status/'+info['device_id'],tenant)
    return status.get('is_online')==0
def no_bogus_history(info):
    device=info['device_id']; now=int(time.time())
    for key,val in info['expected'].items():
        rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':device,'key':key,'start_time':now-1200,'end_time':now+1})
        assert isinstance(rows,list)
        if not any(r.get('device_id')==device and r.get('key')==key and equal_number(r.get('value'),val) for r in rows):
            return False
        if any(r.get('device_id')==device and r.get('key')==key and (equal_number(r.get('value'),99999) or equal_number(r.get('value'),99)) for r in rows):
            return False
    return True
for phase in ('non_user','bad_crc','wrong_serial'):
    change(phase)
    for task,info in state.items():
        wait_for(task+' offline for '+phase,lambda:offline(info))
        wait_for(task+' unchanged current/history for '+phase,lambda:current(info) and no_bogus_history(info))
    change('baseline')
    for task,info in state.items():
        wait_for(task+' baseline online again',lambda:online(info))
change('recovery')
for task,info in state.items():
    info['expected']=info['recovery']
    wait_for(task+' exact recovery current values through tenant API',lambda:current(info))
    wait_for(task+' exact recovery history data through tenant API',lambda:history(info))
    wait_for(task+' online after recovery through tenant API',lambda:online(info))
for task,info in state.items():
    api('DELETE','/api/v1/device/'+info['device_id'],tenant)
    wait_for(task+' unbound device discovery',lambda:discovered(info,False),90)
# No discovery queries after this drain. Every polling connection would generate
# a fixture event; after a 25s drain, no new poll for 25s (interval ten seconds).
p=os.environ['TP819_PROJECT'];assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',p)
def fixture_log():
    raw=subprocess.check_output(['docker','logs',p+'-simulator'],stderr=subprocess.STDOUT,timeout=20)
    assert len(raw)<1000000
    return hashlib.sha256(raw).digest()
time.sleep(25)
before=fixture_log()
time.sleep(25)
assert fixture_log()==before, 'post-unbind polling observed'
print('PASS no fixture polling after all three unbind and drain',flush=True)
