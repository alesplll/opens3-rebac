"""Run from the repository root with a dedicated bucket created by cmd/smoke."""
import json
import sys
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener
from uuid import uuid4

import boto3
from botocore.auth import S3SigV4Auth
from botocore.awsrequest import AWSRequest
from botocore.config import Config
from botocore.credentials import Credentials
from botocore.exceptions import ClientError

ENDPOINT = "http://127.0.0.1:8080"
REGION = "us-east-1"


def client(key):
    return boto3.client(
        "s3", endpoint_url=ENDPOINT, region_name=REGION,
        aws_access_key_id=key["id"], aws_secret_access_key=key["secret"],
        config=Config(signature_version="s3v4", proxies={}, retries={"max_attempts": 0},
                      s3={"addressing_style": "path", "payload_signing_enabled": True},
                      request_checksum_calculation="when_required",
                      response_checksum_validation="when_required"),
    )


def signed(key, method, path, expected, tamper=False):
    data = b"original" if tamper else b""
    req = AWSRequest(method=method, url=ENDPOINT + path, data=data,
                     headers={"Content-Type": "application/octet-stream"})
    S3SigV4Auth(Credentials(key["id"], key["secret"]), "s3", REGION).add_auth(req)
    wire = Request(req.url, data=b"modified" if tamper else data,
                   headers=dict(req.headers), method=method)
    try:
        response = build_opener(ProxyHandler({})).open(wire, timeout=10)
    except HTTPError as exc:
        response = exc
    with response:
        assert response.status == expected, (response.status, response.read())
        if tamper:
            assert response.headers["X-Error-Code"] == "XAmzContentSHA256Mismatch"


def denied(operation, obj, code="AccessDenied", **kwargs):
    try:
        operation(**obj, **kwargs)
    except ClientError as exc:
        assert exc.response["Error"]["Code"] == code, exc
        return
    raise AssertionError("Unexpected success")


def main(bucket):
    assert bucket.startswith("gateway-smoke-")
    admin, reader = json.loads(Path(".gateway.env").read_text().split("=", 1)[1].strip().strip("'"))
    owner, guest = client(admin), client(reader)
    obj = dict(Bucket=bucket, Key=f"sdk/{uuid4()}")
    special = dict(Bucket=bucket, Key=obj["Key"] + "/путь +%.txt")
    owner.put_object(**special, Body=b"special")
    assert owner.get_object(**special)["Body"].read() == b"special"
    owner.delete_object(**special)
    denied(guest.put_object, obj, Body=b"new")
    owner.put_object(**obj, Body=b"data")
    meta = owner.head_object(**obj)["ResponseMetadata"]
    assert meta["RequestId"]
    oid = meta["HTTPHeaders"]["x-grask-object-id"]
    grant = f"/_grask/grants/{oid}/{reader['user']}"
    denied(client(dict(reader, id="unknown")).get_object, obj, "InvalidAccessKeyId")
    denied(guest.get_object, obj)
    signed(reader, "PUT", grant, 403)
    signed(admin, "PUT", grant, 204)
    assert guest.head_object(**obj)["ContentLength"] == 4
    assert guest.get_object(**obj)["Body"].read() == b"data"
    denied(guest.put_object, obj, Body=b"overwrite")
    denied(guest.delete_object, obj)
    signed(admin, "PUT", f"/{bucket}/{obj['Key']}", 400, tamper=True)
    assert owner.get_object(**obj)["Body"].read() == b"data"
    signed(reader, "DELETE", grant, 403)
    signed(admin, "DELETE", grant, 204)
    denied(guest.get_object, obj)
    owner.delete_object(**obj)
    denied(owner.get_object, obj, "NoSuchKey")
    print("PASS boto3 objects, payload integrity and grant/revoke")


if __name__ == "__main__":
    main(sys.argv[1])
