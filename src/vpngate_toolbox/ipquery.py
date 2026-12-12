"""IPQuery (api.ipquery.io) adapter: free, keyless IP intelligence.

Normalizes an IPQuery response into the raw schema classifier.classify
already understands (the IPLocate-like shape), so the rest of the pipeline
needs no provider-specific branches. IPQuery has no explicit residential
flag, so normalized records can reach likely_residential at best; strict
still requires a provider that asserts is_residential.
"""
from __future__ import annotations

IPQUERY_URL_TEMPLATE = "https://api.ipquery.io/{ip}?format=json"
PROVIDER = "ipquery.io"


def _flag(value):
    return value if type(value) is bool else None


def normalize(raw: dict) -> dict:
    isp = raw.get("isp") if isinstance(raw.get("isp"), dict) else {}
    location = raw.get("location") if isinstance(raw.get("location"), dict) else {}
    risk = raw.get("risk") if isinstance(raw.get("risk"), dict) else {}
    proxy_flags = [_flag(risk.get(k)) for k in ("is_proxy", "is_tor")]
    if any(v is True for v in proxy_flags):
        is_proxy = True
    elif all(v is False for v in proxy_flags):
        is_proxy = False
    else:
        is_proxy = None
    return {
        "ip": raw.get("ip"),
        "country_code": location.get("country_code"),
        "city": location.get("city"),
        "asn": {"asn": isp.get("asn"), "name": isp.get("isp") or isp.get("org")},
        "privacy": {
            "is_hosting": _flag(risk.get("is_datacenter")),
            "is_mobile": _flag(risk.get("is_mobile")),
            "is_proxy": is_proxy,
            "is_vpn": _flag(risk.get("is_vpn")),
        },
        "source": PROVIDER,
    }
