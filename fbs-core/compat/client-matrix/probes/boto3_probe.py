#!/usr/bin/env python3
"""End-to-end boto3 probe for FBS S3 compatibility across HTTP/HTTPS and path/vhost."""

from __future__ import annotations

import base64
import hashlib
import json
import os
import ssl
import sys
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone

import boto3
from botocore.config import Config
from botocore.exceptions import ClientError


def make_client(
    endpoint: str,
    ak: str,
    sk: str,
    *,
    addressing_style: str = "path",
    signature_version: str = "s3v4",
    verify: str | bool = False,
):
    return boto3.client(
        "s3",
        endpoint_url=endpoint,
        aws_access_key_id=ak,
        aws_secret_access_key=sk,
        region_name="us-east-1",
        verify=verify,
        config=Config(
            signature_version=signature_version,
            s3={"addressing_style": addressing_style},
        ),
    )


def ssl_context(ca_cert: str | None) -> ssl.SSLContext | None:
    if not ca_cert:
        return None
    ctx = ssl.create_default_context(cafile=ca_cert)
    return ctx


def fetch_url(url: str, *, method: str = "GET", headers: dict[str, str] | None = None, ca_cert: str | None = None):
    req = urllib.request.Request(url, method=method, headers=headers or {})
    ctx = ssl_context(ca_cert) if url.startswith("https://") else None
    try:
        with urllib.request.urlopen(req, context=ctx, timeout=15) as resp:
            return resp.status, dict(resp.headers), resp.read()
    except urllib.error.HTTPError as exc:
        return exc.code, dict(exc.headers), exc.read()


def run_core_flow(label: str, endpoint: str, ak: str, sk: str, addressing_style: str, verify: str | bool, ca_cert: str | None):
    bucket = f"cm-boto3-{label}".replace("_", "-")
    c = make_client(endpoint, ak, sk, addressing_style=addressing_style, verify=verify)
    c.create_bucket(Bucket=bucket)

    payload = b"hello from boto3 " + os.urandom(2048)
    c.put_object(
        Bucket=bucket,
        Key="nested/item.txt",
        Body=payload,
        ContentType="text/plain",
        ContentEncoding="identity",
        ContentDisposition='inline; filename="item.txt"',
        ContentLanguage="en-US",
        CacheControl="public, max-age=600",
        Metadata={"suite": "client-matrix", "mode": label},
    )

    head = c.head_object(Bucket=bucket, Key="nested/item.txt", ChecksumMode="ENABLED")
    assert head["ContentLength"] == len(payload), f"{label}: head length mismatch"
    assert head["ContentEncoding"] == "identity", f"{label}: ContentEncoding missing"
    assert head["ContentDisposition"] == 'inline; filename="item.txt"', f"{label}: ContentDisposition missing"
    assert head["ContentLanguage"] == "en-US", f"{label}: ContentLanguage missing"
    assert head["CacheControl"] == "public, max-age=600", f"{label}: CacheControl missing"
    assert head["Metadata"].get("suite") == "client-matrix", f"{label}: user metadata missing"

    got = c.get_object(
        Bucket=bucket,
        Key="nested/item.txt",
        ResponseContentType="application/octet-stream",
        ResponseContentDisposition='attachment; filename="dl.bin"',
    )
    assert got["Body"].read() == payload, f"{label}: get body mismatch"
    assert got["ContentType"] == "application/octet-stream", f"{label}: response-content-type failed"
    assert got["ContentDisposition"] == 'attachment; filename="dl.bin"', f"{label}: response-content-disposition failed"

    # Presigned URLs: SigV4 and SigV2
    for sig_ver in ("s3v4", "s3"):
        pc = make_client(endpoint, ak, sk, addressing_style=addressing_style, signature_version=sig_ver, verify=verify)
        url = pc.generate_presigned_url("get_object", Params={"Bucket": bucket, "Key": "nested/item.txt"}, ExpiresIn=300)
        status, _, body = fetch_url(url, ca_cert=ca_cert)
        assert status == 200 and body == payload, f"{label}: presigned {sig_ver} failed status={status}"

    # Multipart upload + PartNumber read + idempotent CompleteMultipartUpload
    part1 = b"A" * (5 * 1024 * 1024)
    part2 = b"B" * 1024
    up = c.create_multipart_upload(Bucket=bucket, Key="multi.bin", ContentType="application/octet-stream")
    uid = up["UploadId"]
    e1 = c.upload_part(Bucket=bucket, Key="multi.bin", UploadId=uid, PartNumber=1, Body=part1)["ETag"]
    e2 = c.upload_part(Bucket=bucket, Key="multi.bin", UploadId=uid, PartNumber=2, Body=part2)["ETag"]
    parts = [{"PartNumber": 1, "ETag": e1}, {"PartNumber": 2, "ETag": e2}]
    c.complete_multipart_upload(Bucket=bucket, Key="multi.bin", UploadId=uid, MultipartUpload={"Parts": parts})
    # Idempotent retry
    c.complete_multipart_upload(Bucket=bucket, Key="multi.bin", UploadId=uid, MultipartUpload={"Parts": parts})
    p2 = c.get_object(Bucket=bucket, Key="multi.bin", PartNumber=2)
    assert p2["Body"].read() == part2, f"{label}: PartNumber=2 mismatch"

    c.delete_objects(
        Bucket=bucket,
        Delete={"Objects": [{"Key": "nested/item.txt"}, {"Key": "multi.bin"}]},
    )
    c.delete_bucket(Bucket=bucket)


def run_feature_flow(endpoint: str, ak: str, sk: str, verify: str | bool, ca_cert: str | None):
    c = make_client(endpoint, ak, sk, addressing_style="path", verify=verify)

    # 1. Versioning + delete markers + tagging
    b_ver = "cm-boto3-versioning"
    c.create_bucket(Bucket=b_ver)
    c.put_bucket_versioning(Bucket=b_ver, VersioningConfiguration={"Status": "Enabled"})
    v1 = c.put_object(Bucket=b_ver, Key="doc.txt", Body=b"v1")["VersionId"]
    v2 = c.put_object(Bucket=b_ver, Key="doc.txt", Body=b"v2")["VersionId"]
    assert v1 and v2 and v1 != v2
    assert c.get_object(Bucket=b_ver, Key="doc.txt", VersionId=v1)["Body"].read() == b"v1"
    dm = c.delete_object(Bucket=b_ver, Key="doc.txt")["VersionId"]
    versions = c.list_object_versions(Bucket=b_ver)
    assert len(versions.get("Versions", [])) == 2
    assert len(versions.get("DeleteMarkers", [])) == 1
    c.delete_object(Bucket=b_ver, Key="doc.txt", VersionId=dm)
    assert c.get_object(Bucket=b_ver, Key="doc.txt")["Body"].read() == b"v2"

    c.put_bucket_tagging(Bucket=b_ver, Tagging={"TagSet": [{"Key": "env", "Value": "test"}]})
    assert c.get_bucket_tagging(Bucket=b_ver)["TagSet"] == [{"Key": "env", "Value": "test"}]
    c.put_object_tagging(Bucket=b_ver, Key="doc.txt", Tagging={"TagSet": [{"Key": "tier", "Value": "hot"}]})
    assert c.get_object_tagging(Bucket=b_ver, Key="doc.txt")["TagSet"] == [{"Key": "tier", "Value": "hot"}]

    # 2. Object Lock (GOVERNANCE + legal hold)
    b_lock = "cm-boto3-lock"
    c.create_bucket(Bucket=b_lock, ObjectLockEnabledForBucket=True)
    retain_until = datetime.now(timezone.utc) + timedelta(days=2)
    lv = c.put_object(
        Bucket=b_lock,
        Key="worm.txt",
        Body=b"immutable",
        ObjectLockMode="GOVERNANCE",
        ObjectLockRetainUntilDate=retain_until,
        ObjectLockLegalHoldStatus="ON",
    )["VersionId"]
    try:
        c.delete_object(Bucket=b_lock, Key="worm.txt", VersionId=lv)
        raise AssertionError("expected locked delete to fail")
    except ClientError as exc:
        assert exc.response["Error"]["Code"] == "AccessDenied"
    c.put_object_legal_hold(Bucket=b_lock, Key="worm.txt", VersionId=lv, LegalHold={"Status": "OFF"})
    c.delete_object(Bucket=b_lock, Key="worm.txt", VersionId=lv, BypassGovernanceRetention=True)
    c.delete_bucket(Bucket=b_lock)

    # 3. Bucket policy + anonymous read + CORS + Public Access Block
    b_pub = "cm-boto3-policy"
    c.create_bucket(Bucket=b_pub)
    c.put_object(Bucket=b_pub, Key="public.txt", Body=b"open-read")
    policy = {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Effect": "Allow",
                "Principal": "*",
                "Action": "s3:GetObject",
                "Resource": f"arn:aws:s3:::{b_pub}/*",
            }
        ],
    }
    c.put_bucket_policy(Bucket=b_pub, Policy=json.dumps(policy))
    status, _, body = fetch_url(f"{endpoint}/{b_pub}/public.txt", ca_cert=ca_cert)
    assert status == 200 and body == b"open-read", f"anonymous read failed: {status}"

    c.put_bucket_cors(
        Bucket=b_pub,
        CORSConfiguration={
            "CORSRules": [
                {
                    "AllowedOrigins": ["https://app.example.com"],
                    "AllowedMethods": ["GET", "HEAD"],
                    "AllowedHeaders": ["*"],
                }
            ]
        },
    )
    cors_status, cors_hdrs, _ = fetch_url(
        f"{endpoint}/{b_pub}/public.txt",
        method="OPTIONS",
        headers={"Origin": "https://app.example.com", "Access-Control-Request-Method": "GET"},
        ca_cert=ca_cert,
    )
    lower_hdrs = {k.lower(): v for k, v in cors_hdrs.items()}
    assert cors_status in (200, 204), f"CORS preflight failed: {cors_status}"
    assert lower_hdrs.get("access-control-allow-origin") == "https://app.example.com"

    c.put_public_access_block(
        Bucket=b_pub,
        PublicAccessBlockConfiguration={
            "BlockPublicAcls": True,
            "IgnorePublicAcls": True,
            "BlockPublicPolicy": True,
            "RestrictPublicBuckets": True,
        },
    )
    blocked_status, _, _ = fetch_url(f"{endpoint}/{b_pub}/public.txt", ca_cert=ca_cert)
    assert blocked_status == 403, f"expected RestrictPublicBuckets 403, got {blocked_status}"

    # 4. SSE-S3 bucket default encryption + SSE-C Range read
    b_enc = "cm-boto3-sse"
    c.create_bucket(Bucket=b_enc)
    c.put_bucket_encryption(
        Bucket=b_enc,
        ServerSideEncryptionConfiguration={
            "Rules": [{"ApplyServerSideEncryptionByDefault": {"SSEAlgorithm": "AES256"}}]
        },
    )
    sse_data = os.urandom(140_000)
    put_res = c.put_object(Bucket=b_enc, Key="default-sse.bin", Body=sse_data)
    assert put_res.get("ServerSideEncryption") == "AES256"
    rng = c.get_object(Bucket=b_enc, Key="default-sse.bin", Range="bytes=65530-65560")
    assert rng["Body"].read() == sse_data[65530:65561]
    assert rng.get("ServerSideEncryption") == "AES256"

    ssec_key = os.urandom(32)
    ssec_md5 = base64.b64encode(hashlib.md5(ssec_key).digest()).decode()
    c.put_object(
        Bucket=b_enc,
        Key="ssec.bin",
        Body=sse_data,
        SSECustomerAlgorithm="AES256",
        SSECustomerKey=ssec_key,
    )
    try:
        c.get_object(Bucket=b_enc, Key="ssec.bin")
        raise AssertionError("expected SSE-C read without key to fail")
    except ClientError as exc:
        assert exc.response["ResponseMetadata"]["HTTPStatusCode"] in (400, 403)
    got_ssec = c.get_object(
        Bucket=b_enc,
        Key="ssec.bin",
        Range="bytes=65500-65600",
        SSECustomerAlgorithm="AES256",
        SSECustomerKey=ssec_key,
    )
    assert got_ssec["Body"].read() == sse_data[65500:65601]
    assert got_ssec.get("SSECustomerKeyMD5") == ssec_md5

    # Cleanup
    for b in (b_ver, b_pub, b_enc):
        lv_resp = c.list_object_versions(Bucket=b)
        objs = [{"Key": x["Key"], "VersionId": x["VersionId"]} for x in lv_resp.get("Versions", [])]
        objs += [{"Key": x["Key"], "VersionId": x["VersionId"]} for x in lv_resp.get("DeleteMarkers", [])]
        if objs:
            c.delete_objects(Bucket=b, Delete={"Objects": objs})
        c.delete_bucket(Bucket=b)


def main() -> int:
    http_ep = os.environ["CM_HTTP_ENDPOINT"]
    https_ep = os.environ["CM_HTTPS_ENDPOINT"]
    http_vh_ep = os.environ["CM_HTTP_VHOST_ENDPOINT"]
    https_vh_ep = os.environ["CM_HTTPS_VHOST_ENDPOINT"]
    ak = os.environ["CM_ACCESS_KEY"]
    sk = os.environ["CM_SECRET_KEY"]
    ca_cert = os.environ["CM_CA_CERT"]

    run_core_flow("http-path", http_ep, ak, sk, "path", False, None)
    run_core_flow("https-path", https_ep, ak, sk, "path", ca_cert, ca_cert)
    run_core_flow("http-vhost", http_vh_ep, ak, sk, "virtual", False, None)
    run_core_flow("https-vhost", https_vh_ep, ak, sk, "virtual", ca_cert, ca_cert)
    run_feature_flow(https_ep, ak, sk, ca_cert, ca_cert)
    print("boto3: PASS (http/https x path/vhost + S3 features)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
