"""Verify actual stock Agent runtime; raw secrets never printed."""
import json, os, re, subprocess, sys
def cmd(*args):return subprocess.check_output(args,stderr=subprocess.DEVNULL,text=True,timeout=30)
agent='tp-agent-'+os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp-agent-tp819-ci-[0-9]+-[0-9]+',agent)
r=json.loads(cmd('docker','exec',agent,'cat','/run/agent/state/state.json.activation'))['instances']['e3dc-rscp-local']
cid=r['container_id'];assert re.fullmatch(r'[0-9a-f]{64}',cid) and r.get('started') is True and r.get('revoked') is False
x=json.loads(cmd('docker','inspect',cid))[0]
assert x['Id']==cid and x['Image']==sys.argv[1] and x['State']['Running']
c=x['Config'];h=x['HostConfig']
assert c['User']=='65534:65534' and c['Entrypoint']==['/app']
assert h['ReadonlyRootfs'] is True and 'ALL' in h['CapDrop'] and h['Privileged'] is False and not h.get('CapAdd')
env=dict(v.split('=',1) for v in c['Env'] if '=' in v)
assert env['RSCP_ALLOWED_CIDRS']=='172.31.219.240/32' and env['SERVICE_SYNC_INTERVAL']=='10s' and env['CONNECTOR_SERVICE_IDENTIFIER']=='e3dc-rscp-local'
assert json.loads(cmd('docker','exec',cid,'wget','-qO-','http://127.0.0.1:9001/health'))['status']=='ok'
print('PASS actual stock Agent exact image /app UID65534 read-only/no added caps explicit CIDR and 10s refresh')
