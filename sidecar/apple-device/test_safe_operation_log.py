import json
import unittest
from server import safe_operation_log


class SafeOperationLogTests(unittest.TestCase):
    def test_failure_logs_step_without_sensitive_payload(self):
        value = safe_operation_log(
            '/v1/profiles/private-device-id/provision-aps?secret=query-value', 502,
            {'error': 'APS provisioning worker exited 1: RuntimeError: Mac APS certificate provisioning failed',
             'password': 'private-password', 'certificate_pem': 'private-certificate'},
        )
        self.assertEqual(value['reason'], 'aps_registration_failed')
        self.assertEqual(value['operation'], 'provision-aps')
        self.assertEqual(value['status'], 502)
        self.assertEqual(set(value), {'event', 'operation', 'status', 'reason', 'time_utc'})
        serialized = json.dumps(value)
        for secret in ['private-device-id', 'query-value', 'private-password', 'private-certificate']:
            self.assertNotIn(secret, serialized)

    def test_native_timeout_and_unknown_error_are_sanitized(self):
        timeout = safe_operation_log('/v1/profiles/id/provision-aps', 502, {'error': 'Empty: private native payload'})
        self.assertEqual(timeout['reason'], 'native_worker_response_timeout')
        unknown = safe_operation_log('/v1/profiles/id/headers', 502, {'error': 'private-native-error-body'})
        self.assertEqual(unknown['reason'], 'unclassified_failure')
        self.assertNotIn('private-native-error-body', json.dumps(unknown))

    def test_health_and_unknown_routes_are_not_logged(self):
        self.assertIsNone(safe_operation_log('/healthz', 200, {'token': 'secret'}))
        self.assertIsNone(safe_operation_log('/v1/profiles/private-id', 204, {}))
        successful = safe_operation_log('/v1/profiles/private-id/headers', 200, {'headers': {'secret': 'private-header'}})
        self.assertEqual(successful['reason'], 'ok')
        self.assertNotIn('private-header', json.dumps(successful))


if __name__ == '__main__':
    unittest.main()
