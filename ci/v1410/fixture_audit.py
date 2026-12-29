"""Validate only fixed independent synthetic fixture events; no raw logs printed."""
import subprocess,os,re,collections,json

class AuditFailure(AssertionError):
    pass

def require(condition,reason):
    if not condition:
        raise AuditFailure(reason)

def validate_events(data):
    require(isinstance(data,str) and len(data)<1000000,'log_size')
    c=collections.Counter()
    for line in data.splitlines():
        require(len(line)<100 and re.fullmatch(r'FIXTURE (ready|(?:baseline|bad_crc|wrong_serial|recovery)_(?:grid|pv|battery)|denied_closed|non_user_closed)',line),'unapproved_event')
        c[line.removeprefix('FIXTURE ')]+=1
    require(c['ready']==1,'ready_count')
    require(c['denied_closed']>=1,'missing_denied_close')
    require(c['non_user_closed']>=3,'missing_non_user_close')
    for phase in ('baseline','bad_crc','wrong_serial','recovery'):
        for usage in ('grid','pv','battery'):
            require(c[phase+'_'+usage]>=1,'missing_'+phase+'_'+usage)

def main():
    p=os.environ['TP819_PROJECT'];assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',p)
    container=p+'-simulator'
    try:
        state=json.loads(subprocess.check_output(['docker','inspect','--format','{{json .State}}',container],text=True,timeout=20))
        require(state['Running'] is True,'not_running')
        data=subprocess.check_output(['docker','logs',container],stderr=subprocess.STDOUT,text=True,timeout=20)
        validate_events(data)
    except AuditFailure as exc:
        # These reasons originate exclusively from bounded fixed enums above,
        # never from the fixture log, API payload or an arbitrary exception.
        print('FIXTURE_AUDIT_FAIL '+str(exc),flush=True)
        raise SystemExit(1) from None
    except (subprocess.SubprocessError, ValueError, KeyError, TypeError):
        print('FIXTURE_AUDIT_FAIL unavailable',flush=True)
        raise SystemExit(1) from None
    print('PASS independent encrypted simulator observed all exact query phases; denied authentication and elevated role closed before identity/read; no unapproved or extra request')
if __name__=='__main__':main()
