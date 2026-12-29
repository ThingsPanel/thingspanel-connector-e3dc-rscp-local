#!/usr/bin/env python3
"""Original stock API install; local image prebuilt, no official download claim."""
from lab_api import *
import subprocess
admin,tenant=init()
entries=[c for c in api('GET','/api/v1/plugin/catalog',admin) if c.get('id')=='e3dc-rscp-local']
assert len(entries)==1
entry=entries[0]
field=entry.get('fields',{}).get('RSCP_ALLOWED_CIDRS',{})
assert entry['version']=='1.0.0' and field.get('required') is True and field.get('secret') is False and not field.get('default') and field.get('pattern')
assert not entry.get('installation')
print('PASS required operator CIDR without default')
image=os.environ['P011_LOCAL_IMAGE_ID']
def none_running():
    assert not subprocess.check_output(['docker','ps','-aq','--filter','ancestor='+image],text=True,timeout=15).strip()
none_running()
row=api('POST','/api/v1/plugin/installs',admin,{'plugin_id':'e3dc-rscp-local','config':{}},headers={'Idempotency-Key':'tp819-lab-p011-install'})
assert row.get('state')=='pending_config' and row.get('id') and row.get('generation',0)==0
assert not row.get('config',{}).get('RSCP_ALLOWED_CIDRS')
none_running()
path='/api/v1/plugin/installs/'+row['id']+'/config'
for forbidden in ('0.0.0.0/0','::/0','not-cidr','172.31.219.240/32,0.0.0.0/0'):
    try:
        api('PUT',path,admin,{'config':{'RSCP_ALLOWED_CIDRS':forbidden}})
    except RuntimeError as exc:
        assert 'HTTP 400' in str(exc) or 'returned code 400' in str(exc)
    else: raise AssertionError('invalid CIDR accepted')
    assert api('GET','/api/v1/plugin/installs/'+row['id'],admin).get('state')=='pending_config'
    none_running()
print('PASS missing and invalid CIDRs keep pending_config with no runtime')
row=api('PUT',path,admin,{'config':{'RSCP_ALLOWED_CIDRS':'172.31.219.240/32'}})
assert row.get('state') in ('installing','enabled') and row.get('config',{}).get('RSCP_ALLOWED_CIDRS')=='172.31.219.240/32'
print('PASS explicit fixture CIDR accepted through actual install config')
for i in range(60):
    row=api('GET','/api/v1/plugin/installs/'+row['id'],admin)
    view={k:row.get(k) for k in ('id','plugin_id','state','desired','health','version','generation','op_step','error_code')}
    print('P011 install',view,flush=True)
    if row.get('state')=='enabled':
        assert row.get('version')=='1.0.0' and row.get('plugin_id')=='e3dc-rscp-local' and row.get('config',{}).get('RSCP_ALLOWED_CIDRS')=='172.31.219.240/32'
        save_private('p011-install-evidence.json',view)
        break
    if row.get('state') in ('failed','disabled','error'):
        raise RuntimeError('P011 installation failed')
    time.sleep(5)
else: raise RuntimeError('P011 install deadline')
