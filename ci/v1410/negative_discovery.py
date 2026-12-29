"""Bad owner credential through normal tenant saved access, never direct fixture."""
import json

def verify_bad_auth(api,tenant,pid,base):
    bad={**base,'usage':'grid','password':'fixture-intentionally-wrong'}
    voucher=json.dumps(bad)
    # Stock CE v1.4.9 GetServiceAccessDeviceList first looks up the
    # *exact voucher and tenant*; without saving it, the request never
    # reaches the plugin. No device is ever bound to this access point.
    access=api('POST','/api/v1/service/access',tenant,{'name':'TP819-LAB-P011-DENIED','service_plugin_id':pid,'voucher':voucher})
    aid=access['id']; assert aid
    try:
        try:
            result=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
        except RuntimeError:
            pass # Independent simulator audit still must observe denied_closed.
        else:
            assert isinstance(result,dict) and not result.get('list'), 'bad credentials returned device'
    finally:
        api('DELETE','/api/v1/service/access/'+aid,tenant)
