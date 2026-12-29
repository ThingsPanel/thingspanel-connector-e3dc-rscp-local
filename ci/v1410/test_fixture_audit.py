import unittest
from fixture_audit import validate_events

def sample():
    return ['FIXTURE ready','FIXTURE denied_closed']+['FIXTURE non_user_closed']*3+['FIXTURE '+p+'_'+u for p in ('baseline','bad_crc','wrong_serial','recovery') for u in ('grid','pv','battery')]

class FixtureAudit(unittest.TestCase):
    def test_complete(self):
        validate_events('\n'.join(sample()))
    def test_missing_phase(self):
        with self.assertRaises(AssertionError):
            validate_events('\n'.join(sample()[:-1]))
    def test_unknown_and_sensitive(self):
        for value in ('FIXTURE violation_post_role_read','FIXTURE baseline_grid password=secret','secret token','FIXTURE fixture_capacity_failure'):
            with self.assertRaisesRegex(AssertionError,'unapproved_event'):
                validate_events('\n'.join(sample()+[value]))
    def test_missing_denied_close(self):
        with self.assertRaisesRegex(AssertionError,'missing_denied_close'):
            validate_events('\n'.join(x for x in sample() if x!='FIXTURE denied_closed'))
    def test_duplicate_ready(self):
        with self.assertRaises(AssertionError):
            validate_events('\n'.join(sample()+['FIXTURE ready']))
