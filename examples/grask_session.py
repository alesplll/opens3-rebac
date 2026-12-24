"""Client for the local Compose stack. Keep credentials in memory only."""
import argparse
import getpass
import json
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

import grpc

from shared.pkg.py.auth.v1 import auth_pb2 as auth
from shared.pkg.py.auth.v1.auth_pb2_grpc import AuthV1Stub
from shared.pkg.py.user.v1 import user_pb2 as users
from shared.pkg.py.user.v1.user_pb2_grpc import UserV1Stub


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def create_user(name, email, password):
    """Operator-only operation on the trusted local Users port."""
    with grpc.insecure_channel("127.0.0.1:50054") as channel:
        return UserV1Stub(channel).Create(users.CreateRequest(
            user_info=users.UserInfo(name=name, email=email),
            password=password, password_confirm=password,
        ), timeout=5).id


def credentials(access, method="POST"):
    request = Request("http://127.0.0.1:8080/_grask/credentials", method=method,
                      headers={"Authorization": "Bearer " + access})
    with build_opener(ProxyHandler({}), NoRedirect()).open(request, timeout=5) as response:
        if method == "POST":
            return json.load(response)


class Session:
    def __init__(self):
        self.channel = grpc.insecure_channel("127.0.0.1:50050")
        self.auth = AuthV1Stub(self.channel)
        self.refresh_token = None

    def login(self, email, password):
        self.refresh_token = self.auth.Login(
            auth.LoginRequest(email=email, password=password), timeout=5,
        ).refresh_token

    def access_token(self):
        return self.auth.GetAccessToken(
            auth.GetAccessTokenRequest(refresh_token=self.refresh_token), timeout=5,
        ).access_token

    def refresh(self):
        self.refresh_token = self.auth.GetRefreshToken(
            auth.GetRefreshTokenRequest(refresh_token=self.refresh_token), timeout=5,
        ).refresh_token

    def logout(self):
        try:
            credentials(self.access_token(), "DELETE")
        finally:
            self.auth.Logout(auth.RevokeSessionRequest(refresh_token=self.refresh_token), timeout=5)
            self.refresh_token = None

    def close(self):
        self.channel.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=["create-user", "session"])
    parser.add_argument("email")
    parser.add_argument("--name", default="Grask user")
    args = parser.parse_args()
    password = getpass.getpass()
    if args.command == "create-user":
        print(create_user(args.name, args.email, password))
        return
    session = Session()
    try:
        session.login(args.email, password)
        try:
            session.refresh()
            key = credentials(session.access_token())
            print("User UUID", key["user"], "expires at", key["expires_at"])
        finally:
            session.logout()
    finally:
        session.close()


if __name__ == "__main__":
    main()
