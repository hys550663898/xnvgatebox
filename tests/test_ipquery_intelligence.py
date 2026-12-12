"""IPQuery default-provider integration tests; transport is stubbed."""
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'src'))
from vpngate_toolbox.config import load_settings
from vpngate_toolbox.intelligence import profile_openvpn_exit
from vpngate_toolbox.ipquery import normalize

SETTINGS = load_settings(ROOT / 'config/settings.json')
IP = '118.104.104.100'


def ipquery_response(**risk):
    base = {'is_mobile': False, 'is_vpn': False, 'is_tor': False,
            'is_proxy': False, 'is_datacenter': False, 'risk_score': 0}
    base.update(risk)
    return {'ip': IP,
            'isp': {'asn': 'AS18126', 'org': 'Chubu Telecommunications Company, Inc.',
                    'isp': 'Chubu Telecommunications Company, Inc.'},
            'location': {'country': 'Japan', 'country_code': 'JP', 'city': 'Tokyo'},
            'risk': base}


class IPQueryIntelligenceTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.cache = Path(self.tmp.name) / 'cache.json'
        env = patch.dict(os.environ, {}, clear=True)
        env.start()
        self.addCleanup(env.stop)

    def profile(self, response):
        calls = []
        def transport(url, **kwargs):
            calls.append((url, kwargs.get('headers')))
            return response
        image = profile_openvpn_exit(IP, SETTINGS, self.cache, transport)
        return image, calls

    def test_unset_template_defaults_to_ipquery_likely_residential(self):
        image, calls = self.profile(ipquery_response())
        self.assertEqual(calls, [(f'https://api.ipquery.io/{IP}?format=json', {})])
        self.assertEqual(image['provider'], 'ipquery.io')
        self.assertEqual(image['ip_type'], 'likely_residential')
        self.assertEqual(image['country'], 'JP')
        self.assertEqual(image['asn'], 'AS18126')
        self.assertFalse(image['hosting'])
        self.assertFalse(image['proxy'])

    def test_proxy_signal_disqualifies_residential(self):
        image, _ = self.profile(ipquery_response(is_proxy=True))
        self.assertEqual(image['ip_type'], 'unknown')
        self.assertEqual(image['reason'], 'explicit_proxy_or_vpn_signal')
        self.assertTrue(image['proxy'])

    def test_datacenter_is_hosting(self):
        image, _ = self.profile(ipquery_response(is_datacenter=True))
        self.assertEqual(image['ip_type'], 'datacenter')

    def test_empty_template_still_disables(self):
        with patch.dict(os.environ, {'INTELLIGENCE_URL_TEMPLATE': ''}):
            image = profile_openvpn_exit(IP, SETTINGS, self.cache,
                                         lambda *a, **k: self.fail('must not query'))
        self.assertEqual(image['intelligence_status'], 'not_configured')
        self.assertIsNone(image['provider'])

    def test_normalize_tor_counts_as_proxy_and_missing_flags_stay_null(self):
        raw = normalize({'ip': IP, 'risk': {'is_tor': True}})
        self.assertTrue(raw['privacy']['is_proxy'])
        self.assertIsNone(raw['privacy']['is_hosting'])
        raw = normalize({'ip': IP, 'risk': {}})
        self.assertIsNone(raw['privacy']['is_proxy'])


if __name__ == '__main__':
    unittest.main()
