import unittest

from changes import ALL, GO, SERVICES, select


class SelectionTest(unittest.TestCase):
    def test_scopes(self):
        for paths, jobs, images in [
            (["README.md", "services/auth/README.md", "docs/diagram.svg"], set(), set()),
            (["services/auth/internal/login.go"], {"auth"}, {"auth"}),
            (["services/users/get_test.go"], {"users"}, set()),
            (["services/quota/tests/redis.rs", "Cargo.lock"], {"quota"}, {"quota"}),
            (["shared/api/quota/v1/quota.proto"], {"quota", "gateway", "proto"}, {"quota", "gateway"}),
            (["services/gateway/tests/identity.py"], {"gateway"}, set()),
            (["shared/pkg/go-kit/logger/log.go"], GO, GO),
            (["shared/api/auth/v1/auth.proto"], {"auth", "gateway", "proto"}, {"auth", "gateway"}),
            (["shared/pkg/py/authz/v1/authz_pb2.py"], {"authz", "gateway", "proto"}, {"authz", "gateway"}),
            (["shared/api/buf.yaml"], {"proto"}, set()),
            (["e2e/suite/config.go"], {"metadata"}, set()),
            (["services/users/a.go", "services/storage/b.go"], {"users", "storage"}, {"users", "storage"}),
            (["docker-compose.yml"], ALL, SERVICES),
            (["unknown"], ALL, SERVICES),
        ]:
            with self.subTest(paths=paths):
                self.assertEqual(select(paths), (jobs, images))

    def test_main(self):
        self.assertEqual(select(["docs/test.md"], main=True), (set(), set()))
        self.assertEqual(select(["services/auth/main.go"], main=True), (ALL, SERVICES))
