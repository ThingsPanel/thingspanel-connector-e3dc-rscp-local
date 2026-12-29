#!/usr/bin/env python3
"""Read-only anonymous immutable registry export. No Docker, login, push, or signing."""
import copy, gzip, hashlib, io, json, pathlib, re, struct, sys, tarfile, time
import urllib.error, urllib.parse, urllib.request

REPO='thingspanel/thingspanel-connector-e3dc-rscp-local'
HOST='https://ghcr.io'; SOURCE='b21aec942fcf79e230434d751dc51767570a8187'
INDEX='sha256:7221c0042f616b7de673dec44e3e0b44bfa521e033906bbf28017697b8243b9f'
PIN={
 'amd64':('sha256:f5978f2054acda927fcc1b5148b558e3fba1192599505b86fffb290b231d6846','sha256:25d965dd0da7f95fd562dd21a1fb84624847dc744ad0ec5cc49b6683184a2f2b','sha256:f907cb2e8e40d4fc10514597ba2f6eb282414909f1ce4e9636fd086d276a2295'),
 'arm64':('sha256:8da3a13727795da0ae04e1da420788ed0712b79de6bc594430f548b385f909d5','sha256:f684914890ce8dad0fc3b58370d90b3e305f294b72b7f96fb358d0dabe64035e','sha256:d5b06c984125bfa253afcd7507a3569b4d3307d27615d07b2aab95c3ffbb79ac')}
FIRST={'LICENSE':'sha256:cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30','LICENSE_SCOPE.md':'sha256:31b35be4e5c3871dc6133f8570f68ace2d22f5061c2d7caf28bbe7e5895d9fbf','NOTICE':'sha256:3a03496ad91c9f587233401330138c9472a11051e236d22d7656b78413bc253f'}
GO={'go-build-toolchain-LICENSE.txt':'sha256:2d36597f7117c38b006835ae7f537487207d8ec407aa9d9980794b2030cbc067','go-build-toolchain-PATENTS.txt':'sha256:96f408bfae65bf137fc2525d3ecb030271c50c1e90799f87abf8846d8dd505cc'}
ACCEPT=', '.join(['application/vnd.oci.image.index.v1+json','application/vnd.docker.distribution.manifest.list.v2+json','application/vnd.oci.image.manifest.v1+json','application/vnd.docker.distribution.manifest.v2+json'])

def digest(b):return 'sha256:'+hashlib.sha256(b).hexdigest()
def jb(v):return json.dumps(v,sort_keys=True,separators=(',',':')).encode()
class SafeRedirect(urllib.request.HTTPRedirectHandler):
 def redirect_request(self,req,fp,code,msg,h,newurl):
  n=urllib.parse.urlsplit(newurl)
  if n.scheme!='https' or n.username or n.password:raise RuntimeError('invalid registry redirect')
  r=super().redirect_request(req,fp,code,msg,h,newurl)
  if r and n.hostname!='ghcr.io':r.remove_header('Authorization')
  return r
OPENER=urllib.request.build_opener(SafeRedirect())

def open_read(req,timeout):
 for retry in range(3):
  try:return OPENER.open(req,timeout=timeout)
  except urllib.error.HTTPError:raise
  except (urllib.error.URLError,TimeoutError,ConnectionError):
   if retry==2:raise
   time.sleep(2*(retry+1))

def anonymous_token():
 q=urllib.parse.urlencode({'service':'ghcr.io','scope':f'repository:{REPO}:pull'})
 # No Authorization header, no GitHub token, no Docker config or login.
 with open_read(HOST+'/token?'+q,20) as r:
  data=r.read(65537);assert len(data)<=65536
 token=json.loads(data)['token'];assert isinstance(token,str) and 0<len(token)<16384
 return token

def fetch(kind,d,token,cache,size=None):
 assert kind in ('manifests','blobs') and re.fullmatch(r'sha256:[0-9a-f]{64}',d)
 limit=2**20 if size is None else size
 assert 0<limit<=64*2**20
 p=cache/d[7:]
 if p.exists():b=p.read_bytes()
 else:
  req=urllib.request.Request(f'{HOST}/v2/{REPO}/{kind}/{d}',headers={'Accept':ACCEPT} if kind=='manifests' else {})
  req.add_unredirected_header('Authorization','Bearer '+token)
  with open_read(req,45) as r:
   b=r.read(limit+1)
  assert len(b)<=limit and digest(b)==d and (size is None or len(b)==size)
  p.write_bytes(b)
 assert digest(b)==d and (size is None or len(b)==size)
 return b

def member(t,name,b):
 m=tarfile.TarInfo(name);m.size=len(b);m.uid=m.gid=0;m.mode=0o644;m.mtime=0;t.addfile(m,io.BytesIO(b))

def main(src,validator,out,cache):
 sys.path.insert(0,str(validator/'tools'))
 from build_connector_catalog import image_metadata
 import plugin_catalog,plugin_bundle
 assert not out.exists();out.mkdir(mode=0o700);cache.mkdir(mode=0o700)
 token=anonymous_token()
 index=json.loads(fetch('manifests',INDEX,token,cache))
 assert sorted((x['platform']['os'],x['platform']['architecture']) for x in index['manifests'])==[('linux','amd64'),('linux','arm64')]
 templatefile=src/'plugin-catalog-entry.example.json';template=json.loads(templatefile.read_bytes());
 assert template['id']=='e3dc-rscp-local' and template['version']=='1.0.0' and template['delivery']=='on-demand' and 'SERVICE_SYNC_INTERVAL=10s' in template['env']
 field=template['env_user']['RSCP_ALLOWED_CIDRS'];assert field['required'] is True and field['secret'] is False and not field.get('default')
 (out/'source-template.exact.json').write_bytes(templatefile.read_bytes())
 third={f.relative_to(src/'licenses').as_posix():f.read_bytes() for f in (src/'licenses').rglob('*') if f.is_file()};assert len(third)==12
 images={}
 for arch,(childpin,cfgpin,apppin) in PIN.items():
  desc=next(x for x in index['manifests'] if x['platform']['architecture']==arch);assert desc['digest']==childpin
  child=json.loads(fetch('manifests',childpin,token,cache,desc['size']));cfg=child['config'];assert cfg['digest']==cfgpin
  config=json.loads(fetch('blobs',cfgpin,token,cache,cfg['size']));c=config['config']
  assert config['architecture']==arch and config['os']=='linux' and c['User']=='65534:65534' and c['Entrypoint']==['/app'] and not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild') and set(c.get('ExposedPorts',{}))=={'9001/tcp'}
  assert c.get('Env')==['PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin']
  layers=child['layers'];assert layers and len(layers)==len(config['rootfs']['diff_ids']) and sum(x['size'] for x in layers)<64*2**20
  paths=['blobs/sha256/'+x['digest'][7:] for x in layers];cp='blobs/sha256/'+cfgpin[7:];tag=f'ghcr.io/{REPO}:compatibility-test-{arch}'
  found={}
  for lay,diff in zip(layers,config['rootfs']['diff_ids']):
   compressed=fetch('blobs',lay['digest'],token,cache,lay['size'])
   with gzip.GzipFile(fileobj=io.BytesIO(compressed)) as g:dec=g.read(128*2**20+1)
   assert len(dec)<=128*2**20 and digest(dec)==diff
   with tarfile.open(fileobj=io.BytesIO(dec),mode='r:') as ts:
    for m in ts:
     n=m.name.removeprefix('./').lstrip('/')
     if n=='app' or n.startswith('licenses/'):
      assert '.wh.' not in n and (m.isfile() or m.isdir())
      if m.isfile():assert n not in found;found[n]=ts.extractfile(m).read()
  app=found['app'];assert digest(app)==apppin and app[:6]==b'\x7fELF\x02\x01' and struct.unpack_from('<H',app,18)[0]=={'amd64':62,'arm64':183}[arch]
  for name,d in FIRST.items():assert digest(found['licenses/'+name])==d and found['licenses/'+name]==(src/name).read_bytes()
  for name,d in GO.items():assert digest(found['licenses/third-party/'+name])==d
  for name,b in third.items():assert found['licenses/third-party/'+name]==b
  assert set(found)=={'app'}|{'licenses/'+name for name in FIRST}|{'licenses/third-party/'+name for name in set(third)|set(GO)}
  p=out/plugin_bundle._release_image_name('e3dc-rscp-local',arch)
  with tarfile.open(p,'w',format=tarfile.USTAR_FORMAT) as t:
   member(t,'oci-layout',jb({'imageLayoutVersion':'1.0.0'}));member(t,'index.json',jb({'schemaVersion':2,'manifests':[desc]}));member(t,'manifest.json',jb([{'Config':cp,'Layers':paths,'RepoTags':[tag]}]))
   for item in [desc,cfg]+layers:
    b=(cache/item['digest'][7:]).read_bytes();assert digest(b)==item['digest'] and len(b)==item['size'];member(t,'blobs/sha256/'+item['digest'][7:],b)
  meta=image_metadata(p,arch,'e3dc-rscp-local');assert meta['image_id']==cfgpin and meta['manifest_id']==childpin
  for store in ('classic','containerd'):
   e=copy.deepcopy(template);e.update(image_id=cfgpin if store=='classic' else childpin,image_platform='linux/'+arch,image_archive_sha256=meta['image_archive_sha256'],image_archive_size=meta['image_archive_size'],source_commit=SOURCE);plugin_catalog.check_entry(e)
   (out/f'candidate-entry-{arch}-{store}.review-only.json').write_bytes(jb(e))
  images[arch]={**meta,'release_asset':p.name,'repo_tag':tag,'app_sha256':apppin[7:],'diff_ids':config['rootfs']['diff_ids'],'license_file_sha256':{k:digest(v)[7:] for k,v in found.items() if k!='app'}}
  print('PASS anonymous exact',arch,meta['image_archive_sha256'],meta['image_archive_size'],flush=True)
 receipt={'schema':'tp819-candidate-archive-preflight-v1','status':'anonymous immutable archive preflight, not signed or published; platform acceptance separate','task':'P011','id':'e3dc-rscp-local','version':'1.0.0','source_commit':SOURCE,'repository':'ThingsPanel/thingspanel-connector-e3dc-rscp-local','public_index':HOST.removeprefix('https://')+'/'+REPO+'@'+INDEX,'anonymous_public_download':True,'template':template,'template_sha256':digest(templatefile.read_bytes())[7:],'production_template_sha256':digest(jb(template))[7:],'images':images,'stock_validator_commit':'a2c8b50b8caea78b704056494ee2a0445151c03b','build_evidence':{'run':52420125792,'attempt':1,'verification_run':52421101768,'verification_artifact':18102233820,'verification_sha256':'fff65413c6cf6da54315d26836dc394ebc6d18858dbcfbe2d6132f157b2fce19'},'technical_acceptance_evidence':{'run':52417986768,'attempt':1,'source':'6bfd32a8966b802ea9077ce099a17da133769e39','sha256':'1e8a08a9d4fefda14ca502e3ba9587bfc682be46d2b29ff9560275a71f789cf1'},'packaged_stock_acceptance_evidence':None}
 (out/'candidate-archive-preflight.json').write_text(json.dumps(receipt,ensure_ascii=False,indent=2)+'\n')
 print('PASS exact anonymous archive preflight',digest((out/'candidate-archive-preflight.json').read_bytes()))

if __name__=='__main__':
 assert len(sys.argv)==5
 main(*(pathlib.Path(arg).resolve() for arg in sys.argv[1:]))
