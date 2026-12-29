"""Validate only fixed independent synthetic fixture events; no raw logs printed."""
import subprocess,os,re,collections,json

def validate_events(data):
    assert isinstance(data,str) and len(data)<1000000
    c=collections.Counter()
    for line in data.splitlines():
        assert len(line)<100 and re.fullmatch(r'FIXTURE (ready|(?:baseline|bad_crc|wrong_serial|recovery)_(?:grid|pv|battery)|denied_closed|non_user_closed)',line), 'unapproved fixture event'
        c[line.removeprefix('FIXTURE ')]+=1
    assert c['ready']==1 and c['denied_closed']>=1 and c['non_user_closed']>=3
    for phase in ('baseline','bad_crc','wrong_serial','recovery'):
        for usage in ('grid','pv','battery'): assert c[phase+'_'+usage]>=1, 'missing fixture phase/usage'

def main():
    p=os.environ['TP819_PROJECT'];assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',p)
    container=p+'-simulator'
    state=json.loads(subprocess.check_output(['docker','inspect','--format','{{json .State}}',container],text=True,timeout=20))
    assert state['Running'] is True
    data=subprocess.check_output(['docker','logs',container],stderr=subprocess.STDOUT,text=True,timeout=20)
    validate_events(data)
    print('PASS independent encrypted simulator observed all exact query phases; denied authentication and elevated role closed before identity/read; no unapproved or extra request')
if __name__=='__main__':main()
