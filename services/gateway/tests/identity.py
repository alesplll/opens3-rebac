"""Live Users -> Auth -> Gateway -> AuthZ test. Run after cmd/smoke."""
import json
import secrets
import sys
import time
from pathlib import Path
from urllib.error import HTTPError
from uuid import uuid4

import grpc
from examples.grask_session import Session, auth, create_user, credentials
from s3 import client, denied, signed


def rejected(token, expected):
    try:
        credentials(token)
    except HTTPError as exc:
        assert exc.code == expected, exc.code
        assert token.encode() not in exc.read()
        return
    raise AssertionError("Unexpected token acceptance")


def run(bucket):
    assert bucket.startswith("gateway-smoke-")
    email, password = f"{uuid4()}@example.com", secrets.token_hex(18) + "Pr!9"
    uid = create_user("Test Reader", email, password)
    admin = next(key for key in json.loads(
        Path(".gateway.env").read_text().split("=", 1)[1].strip().strip("'")
    ) if key["admin"])
    session = Session()
    session.login(email, password)
    try:
        rejected(session.refresh_token, 401)
        rejected("invalid-token", 401)
        session.refresh()
        access = session.access_token()
        first = credentials(access)
        assert first["user"] == uid and not first["admin"] and first["expires_at"] > time.time()
        guest = client(credentials(access))
        owner = client(admin)
        obj = dict(Bucket=bucket, Key=f"identity/{uuid4()}")
        denied(client(first).get_object, obj, "InvalidAccessKeyId")
        owner.put_object(**obj, Body=b"private")
        denied(guest.get_object, obj)
        oid = owner.head_object(**obj)["ResponseMetadata"]["HTTPHeaders"]["x-grask-object-id"]
        grant = f"/_grask/grants/{oid}/{uid}"
        signed(admin, "PUT", grant, 204)
        assert guest.get_object(**obj)["Body"].read() == b"private"
        denied(guest.delete_object, obj)
        refresh = session.refresh_token
        session.logout()
        denied(guest.get_object, obj, "InvalidAccessKeyId")
        try:
            session.auth.GetRefreshToken(auth.GetRefreshTokenRequest(refresh_token=refresh), timeout=5)
        except grpc.RpcError as exc:
            assert exc.code() == grpc.StatusCode.UNAUTHENTICATED, exc.code()
        else:
            raise AssertionError("Logged-out session refreshed")
        signed(admin, "DELETE", grant, 204)
        owner.delete_object(**obj)
    finally:
        session.close()
    print("PASS identity, SigV4 key rotation, ReBAC and logout")


if __name__ == "__main__":
    run(sys.argv[1])
