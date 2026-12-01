#!/usr/bin/env python3
"""Attach What to Test notes, add a build to external TestFlight groups, and submit for Beta App Review."""

from __future__ import annotations

import base64
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.asymmetric.utils import decode_dss_signature

API_BASE = "https://api.appstoreconnect.apple.com/v1"
BUNDLE_ID = os.environ.get("IOS_BUNDLE_ID", "io.hermesh.ios")


def b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def load_private_key(raw: str):
    text = raw.strip()
    if "BEGIN PRIVATE KEY" not in text:
        try:
            decoded = base64.b64decode(text).decode("utf-8").strip()
            if "BEGIN PRIVATE KEY" in decoded:
                text = decoded
        except Exception:
            pass
    if "\\n" in text and "\n" not in text:
        text = text.replace("\\n", "\n")
    return serialization.load_pem_private_key(text.encode("utf-8"), password=None)


def make_jwt(key_id: str, issuer_id: str, private_key) -> str:
    now = int(time.time())
    header = {"alg": "ES256", "kid": key_id, "typ": "JWT"}
    payload = {
        "iss": issuer_id,
        "iat": now,
        "exp": now + 1200,
        "aud": "appstoreconnect-v1",
    }
    signing_input = f"{b64url(json.dumps(header, separators=(',', ':')).encode())}.{b64url(json.dumps(payload, separators=(',', ':')).encode())}".encode("ascii")
    der_sig = private_key.sign(signing_input, ec.ECDSA(hashes.SHA256()))
    r, s = decode_dss_signature(der_sig)
    raw_sig = r.to_bytes(32, "big") + s.to_bytes(32, "big")
    return f"{signing_input.decode('ascii')}.{b64url(raw_sig)}"


class ASCClient:
    def __init__(self, key_id: str, issuer_id: str, p8_text: str):
        self.key_id = key_id
        self.issuer_id = issuer_id
        self.private_key = load_private_key(p8_text)
        self._token = ""
        self._token_at = 0.0

    def _bearer(self) -> str:
        now = time.time()
        if not self._token or now - self._token_at > 600:
            self._token = make_jwt(self.key_id, self.issuer_id, self.private_key)
            self._token_at = now
        return self._token

    def request(self, method: str, path: str, body: dict | None = None, params: dict | None = None):
        url = f"{API_BASE}{path}"
        if params:
            url = f"{url}?{urllib.parse.urlencode(params)}"
        data = json.dumps(body).encode("utf-8") if body is not None else None
        req = urllib.request.Request(url, data=data, method=method)
        req.add_header("Authorization", f"Bearer {self._bearer()}")
        req.add_header("Accept", "application/json")
        if data is not None:
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                raw = resp.read()
                return resp.status, json.loads(raw.decode("utf-8")) if raw else {}
        except urllib.error.HTTPError as exc:
            err_body = exc.read().decode("utf-8", errors="replace")
            return exc.code, err_body


def fail(msg: str) -> None:
    print(f"ERROR: {msg}", file=sys.stderr)
    sys.exit(1)


def find_app(client: ASCClient, bundle_id: str) -> str:
    status, data = client.request("GET", "/apps", params={"filter[bundleId]": bundle_id})
    if status != 200:
        fail(f"GET /apps failed ({status}): {data}")
    apps = data.get("data", [])
    if not apps:
        fail(f"No app found for bundleId={bundle_id}")
    app = apps[0]
    print(f"App: {app['attributes'].get('name')} ({bundle_id}, id={app['id']})")
    return app["id"]


def wait_for_build(client: ASCClient, app_id: str, version: str, build_num: str, timeout_s: int = 1200) -> dict:
    deadline = time.time() + timeout_s
    while True:
        status, data = client.request(
            "GET",
            "/builds",
            params={
                "filter[app]": app_id,
                "filter[version]": build_num,
                "include": "preReleaseVersion",
                "limit": "10",
            },
        )
        if status != 200:
            fail(f"GET /builds failed ({status}): {data}")

        pre_versions = {
            item["id"]: item.get("attributes", {}).get("version")
            for item in data.get("included", [])
            if item.get("type") == "preReleaseVersions"
        }

        matched = None
        for b in data.get("data", []):
            pre_rel = (b.get("relationships", {}).get("preReleaseVersion", {}).get("data") or {}).get("id")
            pre_ver = pre_versions.get(pre_rel)
            if pre_ver == version:
                matched = b
                break

        if matched is not None:
            state = matched["attributes"].get("processingState")
            print(f"Build {version} ({build_num}, id={matched['id']}): processingState={state}")
            if state == "VALID":
                return matched
            if state in ("INVALID", "FAILED"):
                fail(f"Build {version} ({build_num}) entered terminal state: {state}")
        else:
            print(f"Waiting for build {version} ({build_num}) to appear in App Store Connect...")

        if time.time() >= deadline:
            fail(f"Timed out waiting for build {version} ({build_num}) to become VALID")
        time.sleep(15)


def ensure_export_compliance(client: ASCClient, build: dict) -> None:
    if build["attributes"].get("usesNonExemptEncryption") is None:
        status, data = client.request(
            "PATCH",
            f"/builds/{build['id']}",
            body={
                "data": {
                    "type": "builds",
                    "id": build["id"],
                    "attributes": {"usesNonExemptEncryption": False},
                }
            },
        )
        if status not in (200, 204):
            print(f"Note: PATCH usesNonExemptEncryption returned {status}: {data}")


def upsert_whats_new(client: ASCClient, build_id: str, notes_by_locale: dict[str, str]) -> None:
    status, data = client.request("GET", f"/builds/{build_id}/betaBuildLocalizations", params={"limit": "50"})
    if status != 200:
        fail(f"GET betaBuildLocalizations failed ({status}): {data}")
    existing = {
        item["attributes"]["locale"]: item["id"]
        for item in data.get("data", [])
    }

    for locale, text in notes_by_locale.items():
        text = text.strip()
        if not text:
            continue
        if locale in existing:
            loc_id = existing[locale]
            status, resp = client.request(
                "PATCH",
                f"/betaBuildLocalizations/{loc_id}",
                body={
                    "data": {
                        "type": "betaBuildLocalizations",
                        "id": loc_id,
                        "attributes": {"whatsNew": text},
                    }
                },
            )
            if status not in (200, 204):
                fail(f"PATCH betaBuildLocalizations ({locale}) failed ({status}): {resp}")
            print(f"Updated What to Test ({locale})")
        else:
            status, resp = client.request(
                "POST",
                "/betaBuildLocalizations",
                body={
                    "data": {
                        "type": "betaBuildLocalizations",
                        "attributes": {"locale": locale, "whatsNew": text},
                        "relationships": {
                            "build": {"data": {"type": "builds", "id": build_id}}
                        },
                    }
                },
            )
            if status not in (200, 201):
                fail(f"POST betaBuildLocalizations ({locale}) failed ({status}): {resp}")
            print(f"Created What to Test ({locale})")


def attach_external_groups(client: ASCClient, app_id: str, build_id: str, group_name: str) -> list[dict]:
    status, data = client.request("GET", f"/apps/{app_id}/betaGroups", params={"limit": "50"})
    if status != 200:
        fail(f"GET betaGroups failed ({status}): {data}")

    groups = data.get("data", [])
    external = [g for g in groups if not g["attributes"].get("isInternalGroup", False)]
    if group_name:
        external = [g for g in external if g["attributes"].get("name") == group_name]

    if not external:
        summary = [
            f"{g['attributes'].get('name')} (internal={g['attributes'].get('isInternalGroup')})"
            for g in groups
        ]
        fail(f"No matching external beta groups found (filter={group_name!r}). Available: {summary}")

    attached = []
    for g in external:
        name = g["attributes"].get("name")
        gid = g["id"]
        status, resp = client.request(
            "POST",
            f"/betaGroups/{gid}/relationships/builds",
            body={"data": [{"type": "builds", "id": build_id}]},
        )
        if status not in (200, 204, 409):
            fail(f"POST betaGroups/{gid}/relationships/builds ({name}) failed ({status}): {resp}")
        print(f"Attached build to external group: {name} (id={gid}, publicLink={g['attributes'].get('publicLink') or 'none'})")
        attached.append(g)
    return attached


def submit_beta_review(client: ASCClient, build_id: str) -> str:
    status, data = client.request("GET", f"/builds/{build_id}/betaAppReviewSubmission")
    if status == 200 and data.get("data"):
        state = data["data"]["attributes"].get("betaReviewState")
        if state in ("WAITING_FOR_REVIEW", "IN_REVIEW", "APPROVED"):
            print(f"Beta App Review already in state: {state}")
            return state

    status, resp = client.request(
        "POST",
        "/betaAppReviewSubmissions",
        body={
            "data": {
                "type": "betaAppReviewSubmissions",
                "relationships": {
                    "build": {"data": {"type": "builds", "id": build_id}}
                },
            }
        },
    )
    if status in (200, 201):
        state = resp["data"]["attributes"].get("betaReviewState")
        print(f"Submitted for Beta App Review: state={state}")
        return state

    # Re-check in case adding to an external group auto-approved or auto-submitted.
    check_status, check_data = client.request("GET", f"/builds/{build_id}/betaAppReviewSubmission")
    if check_status == 200 and check_data.get("data"):
        state = check_data["data"]["attributes"].get("betaReviewState")
        print(f"Beta App Review state after POST ({status}): {state}")
        if state in ("WAITING_FOR_REVIEW", "IN_REVIEW", "APPROVED"):
            return state

    fail(f"POST /betaAppReviewSubmissions failed ({status}): {resp}")
    return ""


def main() -> None:
    key_id = os.environ.get("APPLE_API_KEY_ID", "").strip()
    issuer_id = os.environ.get("APPLE_API_ISSUER_ID", "").strip()
    p8_text = os.environ.get("APPLE_API_KEY_P8", "").strip()
    version = os.environ.get("VERSION", "").strip().lstrip("v")
    build_num = os.environ.get("BUILD", "").strip()
    whats_new_zh = os.environ.get("WHATS_NEW_ZH", "")
    whats_new_en = os.environ.get("WHATS_NEW_EN", "")
    group_name = os.environ.get("GROUP_NAME", "").strip()

    if not key_id or not issuer_id or not p8_text:
        fail("APPLE_API_KEY_ID, APPLE_API_ISSUER_ID, and APPLE_API_KEY_P8 are required")
    if not version or not build_num:
        fail("VERSION and BUILD are required")

    client = ASCClient(key_id, issuer_id, p8_text)
    app_id = find_app(client, BUNDLE_ID)
    build = wait_for_build(client, app_id, version, build_num)
    ensure_export_compliance(client, build)
    upsert_whats_new(
        client,
        build["id"],
        {"zh-Hans": whats_new_zh, "en-US": whats_new_en},
    )
    groups = attach_external_groups(client, app_id, build["id"], group_name)
    review_state = submit_beta_review(client, build["id"])
    group_names = ", ".join(g["attributes"].get("name", g["id"]) for g in groups)
    print(f"✓ Hermesh {version} ({build_num}) ready for external groups [{group_names}], betaReviewState={review_state}")


if __name__ == "__main__":
    main()
