"""Run from the repository root with a dedicated bucket created by cmd/smoke."""
import json
import sys
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import unquote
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


def listed_keys(page):
    keys = [entry["Key"] for entry in page.get("Contents", [])]
    assert page["KeyCount"] == len(keys), page
    return keys


def check_reads(owner, guest, obj):
    head = owner.head_object(**obj)
    tag, date = head["ETag"], head["LastModified"]
    for value, expected, span in [
        ("bytes=1-2", b"at", "1-2"), ("bytes=2-", b"ta", "2-3"),
        ("bytes=-3", b"ata", "1-3"), ("bytes=3-99", b"a", "3-3"),
    ]:
        response = owner.get_object(**obj, Range=value, IfMatch=tag)
        assert response["ResponseMetadata"]["HTTPStatusCode"] == 206
        assert response["ContentRange"] == f"bytes {span}/4"
        assert response["Body"].read() == expected
        assert owner.head_object(**obj, Range=value)["ContentLength"] == len(expected)
    denied(owner.get_object, obj, "InvalidRange", Range="bytes=4-")
    denied(owner.get_object, obj, "InvalidArgument", Range="bytes=1-0")
    denied(owner.get_object, obj, "InvalidArgument", Range="bytes=0-1,3-3")
    denied(owner.get_object, obj, "304", IfNoneMatch=tag, Range="bytes=4-")
    denied(owner.get_object, obj, "304", IfModifiedSince=date)
    denied(owner.head_object, obj, "304", IfNoneMatch=tag)
    denied(owner.head_object, obj, "412", IfMatch='"wrong"')
    denied(owner.get_object, obj, "PreconditionFailed", IfMatch='"wrong"')
    denied(guest.get_object, obj, IfNoneMatch=tag, ResponseContentType="text/plain")
    denied(guest.head_object, obj, "403", Range="bytes=4-")
    data = owner.get_object(**obj, ResponseContentType="text/plain",
                            ResponseContentDisposition="attachment")
    assert data["ContentType"] == "text/plain" and data["ContentDisposition"] == "attachment"
    assert data["Body"].read() == b"data"
    print("PASS signed ranges, date and ETag conditions, overrides and authorization")


def check_listing(owner, obj, special):
    bucket = obj["Bucket"]
    listing = owner.list_objects_v2(Bucket=bucket)
    assert listing["Name"] == bucket, listing
    assert {obj["Key"], special["Key"]}.issubset(listed_keys(listing)), listing

    query = dict(Bucket=bucket, Prefix=obj["Key"], MaxKeys=1)
    first = owner.list_objects_v2(**query)
    assert first["IsTruncated"], first
    entry = first["Contents"][0]
    head = owner.head_object(**obj)
    assert entry["Size"] == 4 and entry["ETag"] == head["ETag"], entry
    assert entry["LastModified"].tzinfo, entry
    token = first["NextContinuationToken"]
    assert token, first
    second = owner.list_objects_v2(**query, ContinuationToken=token)
    assert not second["IsTruncated"] and "NextContinuationToken" not in second, second
    assert listed_keys(first) == [obj["Key"]], first
    assert listed_keys(second) == [special["Key"]], second
    denied(owner.list_objects_v2, dict(query, Bucket=f"{bucket}-versioned"),
           "InvalidArgument", ContinuationToken=token)

    unicode_prefix = obj["Key"] + "/путь +%"
    encoded = owner.list_objects_v2(Bucket=bucket, Prefix=unicode_prefix, EncodingType="url")
    assert encoded["EncodingType"] == "url" and unquote(encoded["Prefix"]) == unicode_prefix, encoded
    assert [unquote(key) for key in listed_keys(encoded)] == [special["Key"]], encoded

    pages = owner.get_paginator("list_objects_v2").paginate(**query)
    assert [key for page in pages for key in listed_keys(page)] == [obj["Key"], special["Key"]]

    versioned = dict(Bucket=f"{bucket}-versioned", Key=obj["Key"])
    filtered = dict(Bucket=versioned["Bucket"], Prefix=versioned["Key"])
    assert not listed_keys(owner.list_objects_v2(**filtered))
    owner.put_object(**versioned, Body=b"history")
    assert listed_keys(owner.list_objects_v2(**filtered)) == [obj["Key"]]
    marker = owner.delete_object(**versioned)
    assert marker["DeleteMarker"]
    denied(owner.get_object, versioned, "NoSuchKey")
    denied(owner.get_object, versioned, "MethodNotAllowed", VersionId=marker["VersionId"])
    denied(owner.head_object, versioned, "405", VersionId=marker["VersionId"])
    denied(owner.delete_bucket, dict(Bucket=versioned["Bucket"]), "BucketNotEmpty")
    assert not listed_keys(owner.list_objects_v2(**filtered))

    owner.delete_object(**special)
    after_delete = owner.list_objects_v2(Bucket=bucket, Prefix=obj["Key"])
    assert listed_keys(after_delete) == [obj["Key"]], after_delete


def check_buckets(owner, guest):
    def names(s3):
        return {entry["Name"] for entry in s3.list_buckets().get("Buckets", [])}

    bucket = f"grask-sdk-{uuid4()}"
    args = dict(Bucket=bucket)
    created = owner.create_bucket(**args)
    assert created["Location"] == f"/{bucket}", created
    assert bucket in names(owner) and bucket not in names(guest)
    assert owner.head_bucket(**args)["BucketRegion"] == REGION
    denied(guest.head_bucket, args, "403")
    denied(guest.delete_bucket, args)
    denied(owner.create_bucket, args, "BucketAlreadyOwnedByYou")
    denied(guest.create_bucket, args, "BucketAlreadyExists")
    obj = dict(args, Key="nested/test")
    owner.put_object(**obj, Body=b"hello")
    denied(owner.delete_bucket, args, "BucketNotEmpty")
    assert owner.get_object(**obj)["Body"].read() == b"hello"
    owner.delete_object(**obj)
    assert owner.delete_bucket(**args)["ResponseMetadata"]["HTTPStatusCode"] == 204
    assert bucket not in names(owner)
    denied(owner.head_bucket, args, "404")
    denied(owner.delete_bucket, args, "NoSuchBucket")

    # Reuse the name under a different owner. Even an admin only lists their own buckets.
    guest.create_bucket(**args)
    assert bucket in names(guest) and bucket not in names(owner)
    denied(owner.delete_bucket, args)
    assert not listed_keys(guest.list_objects_v2(**args))
    guest.put_object(**obj, Body=b"private")
    denied(owner.get_object, obj)
    denied(owner.put_object, obj, Body=b"overwrite")
    denied(owner.delete_object, obj)
    guest.delete_object(**obj)
    guest.delete_bucket(**args)
    assert bucket not in names(guest)
    print("PASS boto3 bucket creation, ownership, nonempty delete, name reuse and listing")


def main(bucket):
    assert bucket.startswith("gateway-smoke-")
    admin, reader = json.loads(Path(".gateway.env").read_text().split("=", 1)[1].strip().strip("'"))
    owner, guest = client(admin), client(reader)
    check_buckets(owner, guest)
    obj = dict(Bucket=bucket, Key=f"sdk/{uuid4()}")
    special = dict(Bucket=bucket, Key=obj["Key"] + "/путь +%.txt")
    denied(guest.list_objects_v2, dict(Bucket=bucket))
    denied(guest.put_object, obj, Body=b"new")
    history = dict(Bucket=f"{bucket}-versioned", Key=f"history/{uuid4()}")
    old = owner.put_object(**history, Body=b"old")["VersionId"]
    owner.put_object(**history, Body=b"current")
    history_id = owner.head_object(**history)["ResponseMetadata"]["HTTPHeaders"]["x-grask-object-id"]
    history_grant = f"/_grask/grants/{history_id}/{reader['user']}"
    signed(admin, "PUT", history_grant, 204)
    assert guest.get_object(**history)["Body"].read() == b"current"
    assert owner.get_object(**history, VersionId=old)["Body"].read() == b"old"
    denied(guest.get_object, history, VersionId=old)
    denied(guest.delete_object, history, VersionId=old)
    signed(admin, "DELETE", history_grant, 204)
    owner.put_object(**obj, Body=b"data")
    owner.put_object(**special, Body=b"special")
    assert owner.get_object(**special)["Body"].read() == b"special"
    check_reads(owner, guest, obj)
    check_listing(owner, obj, special)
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
    denied(guest.list_objects_v2, dict(Bucket=bucket, Prefix=obj["Key"]))
    denied(guest.put_object, obj, Body=b"overwrite")
    denied(guest.delete_object, obj)
    signed(admin, "PUT", f"/{bucket}/{obj['Key']}", 400, tamper=True)
    assert owner.get_object(**obj)["Body"].read() == b"data"
    signed(reader, "DELETE", grant, 403)
    signed(admin, "DELETE", grant, 204)
    denied(guest.get_object, obj)
    owner.delete_object(**obj)
    denied(owner.get_object, obj, "NoSuchKey")
    after_delete = owner.list_objects_v2(Bucket=bucket, Prefix=obj["Key"])
    assert listed_keys(after_delete) == [] and not after_delete["IsTruncated"], after_delete
    print("PASS boto3 objects, ListObjectsV2, payload integrity and grant/revoke")


if __name__ == "__main__":
    main(sys.argv[1])
