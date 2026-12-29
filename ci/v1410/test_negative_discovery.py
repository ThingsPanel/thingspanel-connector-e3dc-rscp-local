import unittest,json
from negative_discovery import verify_bad_auth

class StockSavedVoucherContract(unittest.TestCase):
    def test_bad_access_saved_before_discovery_and_deleted(self):
        saved={}
        calls=[]
        def stock(method,path,tenant,body=None,query=None):
            calls.append(method)
            assert tenant=='fixture-tenant'
            if method=='POST':
                assert path=='/api/v1/service/access'
                saved['voucher']=body['voucher']
                return {'id':'fixture-denied-access'}
            if method=='GET':
                assert path=='/api/v1/service/access/device/list'
                # Mirrors stock DAL exact voucher + tenant lookup.
                assert query['voucher']==saved['voucher']
                value=json.loads(query['voucher'])
                assert value['password']=='fixture-intentionally-wrong'
                raise RuntimeError('fixture owner authentication denied')
            if method=='DELETE':
                assert path=='/api/v1/service/access/fixture-denied-access'
                saved.clear()
                return None
            raise AssertionError('unexpected action')
        verify_bad_auth(stock,'fixture-tenant','fixture-plugin',{'host':'fixture','password':'fake-good'})
        self.assertEqual(calls,['POST','GET','DELETE'])
        self.assertEqual(saved,{})
    def test_false_positive_discovery_fails_and_still_cleans(self):
        calls=[]
        def stock(method,path,tenant,body=None,query=None):
            calls.append(method)
            if method=='POST':return {'id':'fixture-denied-access'}
            if method=='GET':return {'list':[{'device_number':'unexpected'}]}
            if method=='DELETE':return None
            raise AssertionError('unexpected action')
        with self.assertRaisesRegex(AssertionError,'bad credentials returned device'):
            verify_bad_auth(stock,'fixture-tenant','fixture-plugin',{'host':'fixture'})
        self.assertEqual(calls,['POST','GET','DELETE'])
