"""One disposable bucket on the local smoke stack. Never set global user limits."""
import json
import os
from pathlib import Path
from uuid import uuid4

import grpc

from shared.pkg.py.metadata.v1 import metadata_pb2 as meta, metadata_pb2_grpc
from shared.pkg.py.quota.v1 import quota_pb2 as quota, quota_pb2_grpc
from s3 import client, denied


def run():
    keys = json.loads(Path(".gateway.env").read_text().split("=", 1)[1].strip().strip("'"))
    owner = next(k for k in keys if k["admin"])
    s3 = client(owner)
    bucket = f"grask-quota-{uuid4()}"
    obj = dict(Bucket=bucket, Key="object")
    s3.create_bucket(Bucket=bucket)
    with grpc.insecure_channel(os.getenv("QUOTA_GRPC_ADDR", "127.0.0.1:50055")) as qc, \
            grpc.insecure_channel(os.getenv("METADATA_GRPC_ADDR", "127.0.0.1:50052")) as mc:
        service = quota_pb2_grpc.QuotaServiceStub(qc)
        catalog = metadata_pb2_grpc.MetadataServiceStub(mc)
        info = catalog.HeadBucket(meta.HeadBucketRequest(bucket_name=bucket), timeout=5)
        assert info.exists and info.owner_id == owner["user"]
        subject = "bucket:" + info.bucket_id

        def usage():
            value = service.GetUsage(quota.GetUsageRequest(subject_id=subject), timeout=5).usage
            return value.bytes, value.objects

        limit = quota.SetQuotaRequest(subject_id=subject, bytes_limit=8,
                                      objects_limit=-1, buckets_limit=-1)
        assert service.SetQuota(limit, timeout=5).success
        first = s3.put_object(**obj, Body=b"data", ContentMD5="jXd/OF09/siBXSD3SWAm3A==")
        assert usage() == (4, 1)
        denied(s3.put_object, obj, "BadDigest", Body=b"data", ContentMD5="1B2M2Y8AsgTpgAmY7PhCfg==")
        assert usage() == (4, 1)
        second = s3.put_object(**obj, Body=b"data")
        assert first["VersionId"] != second["VersionId"]
        assert usage() == (8, 2)
        denied(s3.put_object, obj, "QuotaExceeded", Body=b"x")
        assert usage() == (8, 2)
        assert s3.head_object(**obj)["VersionId"] == second["VersionId"]
        assert s3.get_object(**obj)["Body"].read() == b"data"
        assert s3.list_objects_v2(Bucket=bucket)["KeyCount"] == 1
        s3.delete_object(**obj)
        s3.delete_bucket(Bucket=bucket)
        service.DeleteSubject(quota.DeleteSubjectRequest(subject_id=subject), timeout=5)
    print("PASS real quota reservation, digest rollback, independent PUTs and limit denial")


if __name__ == "__main__":
    run()
