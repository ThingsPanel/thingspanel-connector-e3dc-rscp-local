#!/usr/bin/env python3
from lab_api import *
import hashlib
admin,tenant=init()
installation=next(e['installation'] for e in api('GET','/api/v1/plugin/catalog',admin) if e['id']=='e3dc-rscp-local')
assert installation['state']=='enabled'
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'e3dc-rscp-local'})
pid=plugin['id']
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':pid})
assert all(k in json.dumps(form) for k in ('rscp_key','usage','username'))
HOST='172.31.219.240'
SERIAL='TP819-P011-ONLY-SYNTHETIC'
base={'host':HOST,'port':5033,'username':'fixture-e3dc-user','password':'fixture-e3dc-password','rscp_key':'fixture-rscp-key','interval_seconds':10,'timeout_seconds':10}
bad={**base,'usage':'grid','password':'fixture-intentionally-wrong'}
try:
    res=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':json.dumps(bad),'page':1,'page_size':10})
except RuntimeError:
    pass # independent fixture verifies real denied authentication and close before reads.
else:
    assert not res.get('list'), 'bad credentials returned device'
state={}
for task,usage,expected,recovery in [
 ('GRID','grid',{'grid_power_w':-320},{'grid_power_w':0}),
 ('PV','pv',{'pv_raw_power_w':1500,'external_raw_power_w':-200,'pv_power_w':1700},{'pv_raw_power_w':0,'external_raw_power_w':0,'pv_power_w':0}),
 ('BAT','battery',{'battery_power_w':350,'battery_soc_pct':37},{'battery_power_w':0,'battery_soc_pct':0})]:
    number='rscp-'+hashlib.sha256(('e3dc-rscp:'+SERIAL+'\x00'+usage).encode()).hexdigest()[:32]
    name='TP819-LAB-P011-'+task
    cfg={**base,'usage':usage,'external_power':True}
    voucher=json.dumps(cfg)
    aid=api('POST','/api/v1/service/access',tenant,{'name':name,'service_plugin_id':pid,'voucher':voucher})['id']
    records=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})['list']
    assert len(records)==1
    d=records[0];pc=json.loads(d['protocol_config'])
    assert d['device_number']==number==pc['device_number'] and pc['remote_id']==number and not d.get('is_bind',False)
    assert set(pc)=={'remote_id','device_number'} and SERIAL not in json.dumps(d) and base['password'] not in json.dumps(d) and base['rscp_key'] not in json.dumps(d)
    template=api('POST','/api/v1/device/template',tenant,{'name':name,'description':'synthetic read-only E3/DC meter test'})
    if isinstance(template,dict) and template.get('id'):
        tid=template['id']
    else:
        hits=[x for x in api('GET','/api/v1/device/template',tenant,query={'name':name,'page':1,'page_size':10})['list'] if x.get('name')==name]
        assert len(hits)==1
        tid=hits[0]['id']
    for k in expected:
        unit='%' if k.endswith('_pct') else 'W'
        api('POST','/api/v1/device/model/telemetry',tenant,{'data_identifier':k,'data_name':k,'unit':unit,'data_type':'Number','read_write_flag':'R','description':'Synthetic fixture field','device_template_id':tid})
    cid=api('POST','/api/v1/device_config',tenant,{'name':name+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':tid})['id']
    result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':aid,'device_list':[{'device_name':name,'device_number':number,'device_config_id':cid,'protocol_config':d['protocol_config']}]})
    if isinstance(result,list) and len(result)==1:
        bound=result[0]
    else:
        hits=[r for r in api('GET','/api/v1/device/list',tenant,query={'name':name,'page':1,'page_size':10})['list'] if r.get('name')==name]
        assert len(hits)==1
        bound=hits[0]
    state[task]={'device_id':bound['id'],'device_number':number,'voucher':voucher,'expected':expected,'recovery':recovery}
    save_private('p011-bound-ids.json',state)
assert len({x['device_id'] for x in state.values()})==3
print('BIND COMPLETE')
