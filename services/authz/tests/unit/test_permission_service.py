"""Unit tests for PermissionService with mocked store and cache."""

from unittest.mock import MagicMock

import pytest

from internal.types import Tuple
from internal.permission.service import PermissionService
from shared.pkg.py.authz.v1 import authz_pb2


class TestPermissionServiceCheck:
    def test_delegates_to_store_and_caches_result(self):
        store = MagicMock()
        store.check.return_value = True
        cache = MagicMock()
        cache.get.return_value = None

        svc = PermissionService(store=store, cache=cache, audit_producer=MagicMock())
        allowed, reason = svc.check("user:alice", "read", "doc:1")

        assert allowed is True
        assert reason == "graph lookup: path found"
        store.check.assert_called_once_with("user:alice", "read", "doc:1")
        cache.get.assert_called_once_with(
            "user:alice", "read", "doc:1", store.version.return_value
        )
        cache.set.assert_called_once_with(
            "user:alice",
            "read",
            "doc:1",
            True,
            store.version.return_value,
            ttl_seconds=30,
        )

    def test_check_sends_audit_event_on_allow(self):
        store = MagicMock()
        store.check.return_value = True
        cache = MagicMock()
        cache.get.return_value = None
        audit = MagicMock()

        svc = PermissionService(store=store, cache=cache, audit_producer=audit)
        allowed, _ = svc.check("user:alice", "read", "doc:1")

        assert allowed is True
        audit.send_decision_event.assert_called_once_with(
            "user:alice", "read", "doc:1", True
        )

    def test_check_sends_audit_event_on_deny(self):
        store = MagicMock()
        store.check.return_value = False
        cache = MagicMock()
        cache.get.return_value = None
        audit = MagicMock()

        svc = PermissionService(store=store, cache=cache, audit_producer=audit)
        allowed, _ = svc.check("user:bob", "write", "doc:2")

        assert allowed is False
        audit.send_decision_event.assert_called_once_with(
            "user:bob", "write", "doc:2", False
        )

    def test_check_sends_audit_event_on_cache_hit(self):
        store = MagicMock()
        cache = MagicMock()
        cache.get.return_value = True  # cache hit
        audit = MagicMock()

        svc = PermissionService(store=store, cache=cache, audit_producer=audit)
        allowed, reason = svc.check("user:alice", "read", "doc:1")

        assert allowed is True
        assert reason == "cache hit: granted"
        store.check.assert_not_called()
        audit.send_decision_event.assert_called_once_with(
            "user:alice", "read", "doc:1", True
        )

    def test_returns_cached_result_without_calling_store(self):
        store = MagicMock()
        cache = MagicMock()
        cache.get.return_value = False

        svc = PermissionService(store=store, cache=cache, audit_producer=MagicMock())
        allowed, reason = svc.check("user:bob", "write", "doc:2")

        assert allowed is False
        assert reason == "cache hit: denied"
        store.check.assert_not_called()
        cache.set.assert_not_called()


class TestPermissionServiceWriteTuple:
    def test_delegates_to_store_with_transactional_outbox(self):
        store = MagicMock()
        store.write_tuple.return_value = 1789317191374
        audit = MagicMock()

        svc = PermissionService(store=store, cache=MagicMock(), audit_producer=audit)
        t = Tuple("group:devops", "HAS_PERMISSION", "resource:server-1", level="admin")
        result = svc.write_tuple(t)

        assert result is True
        store.write_tuple.assert_called_once_with(t)
        audit.send_tuple_event.assert_not_called()


class TestPermissionServiceDeleteTuple:
    def test_delegates_to_store_with_transactional_outbox(self):
        store = MagicMock()
        store.delete_tuple.return_value = 1789317191374
        audit = MagicMock()

        svc = PermissionService(store=store, cache=MagicMock(), audit_producer=audit)
        t = Tuple("user:alice", "MEMBER_OF", "group:dev")
        result = svc.delete_tuple(t)

        assert result is True
        store.delete_tuple.assert_called_once_with(t)
        audit.send_tuple_event.assert_not_called()

    def test_no_audit_if_delete_fails(self):
        store = MagicMock()
        store.delete_tuple.return_value = None
        audit = MagicMock()

        svc = PermissionService(store=store, cache=MagicMock(), audit_producer=audit)
        result = svc.delete_tuple(Tuple("user:alice", "MEMBER_OF", "group:dev"))

        assert result is False
        audit.send_tuple_event.assert_not_called()


class TestPermissionServiceReadTuples:
    def test_delegates_to_store(self):
        store = MagicMock()
        store.read_tuples.return_value = [
            Tuple("user:alice", "MEMBER_OF", "group:dev", level=None),
        ]

        svc = PermissionService(
            store=store, cache=MagicMock(), audit_producer=MagicMock()
        )
        result = svc.read_tuples("user:alice")

        assert len(result) == 1
        assert result[0].subject == "user:alice" and result[0].relation == "MEMBER_OF"
        store.read_tuples.assert_called_once_with("user:alice")


class TestPermissionServiceServicerHealthCheck:
    """Unit tests for HealthCheck RPC handler in PermissionServiceServicer."""

    def _make_servicer(self, neo4j_mock, redis_mock):
        """Create servicer with mocked dependencies via a fake container."""
        from entrypoints.server.servicer import PermissionServiceServicer
        from internal.permission.service import PermissionService

        container = MagicMock()
        container.rebac = PermissionService(
            store=neo4j_mock, cache=redis_mock, audit_producer=MagicMock()
        )
        return PermissionServiceServicer(container)

    def test_returns_serving_when_all_healthy(self):
        neo4j = MagicMock()
        redis = MagicMock()

        servicer = self._make_servicer(neo4j, redis)
        response = servicer.HealthCheck(MagicMock(), MagicMock())

        assert response.status == authz_pb2.HealthCheckResponse.SERVING

    def test_returns_not_serving_when_neo4j_down(self):
        neo4j = MagicMock()
        neo4j.health.side_effect = Exception("Neo4j unreachable")
        redis = MagicMock()

        servicer = self._make_servicer(neo4j, redis)
        response = servicer.HealthCheck(MagicMock(), MagicMock())

        assert response.status == authz_pb2.HealthCheckResponse.NOT_SERVING

    def test_returns_not_serving_when_redis_down(self):
        neo4j = MagicMock()
        redis = MagicMock()
        redis.health.side_effect = Exception("Redis unreachable")

        servicer = self._make_servicer(neo4j, redis)
        response = servicer.HealthCheck(MagicMock(), MagicMock())

        assert response.status == authz_pb2.HealthCheckResponse.NOT_SERVING

    def test_returns_not_serving_when_both_down(self):
        neo4j = MagicMock()
        neo4j.health.side_effect = Exception("Neo4j unreachable")
        redis = MagicMock()
        redis.health.side_effect = Exception("Redis unreachable")

        servicer = self._make_servicer(neo4j, redis)
        response = servicer.HealthCheck(MagicMock(), MagicMock())

        assert response.status == authz_pb2.HealthCheckResponse.NOT_SERVING


class TestTupleActor:
    """The initiator of a change travels from the request into the tuple."""

    def test_actor_defaults_to_unknown(self):
        assert Tuple("user:alice", "MEMBER_OF", "group:devops").actor is None

    def test_actor_is_carried_when_supplied(self):
        tuple_ = Tuple("user:alice", "MEMBER_OF", "group:devops", actor="user:root")
        assert tuple_.actor == "user:root"

    def test_write_tuple_request_carries_an_actor(self):
        request = authz_pb2.WriteTupleRequest(
            subject="user:alice",
            relation=authz_pb2.Relation.RELATION_MEMBER_OF,
            object="group:devops",
            actor="user:root",
        )
        assert request.actor == "user:root"

    def test_write_tuple_request_actor_is_optional(self):
        request = authz_pb2.WriteTupleRequest(
            subject="user:alice",
            relation=authz_pb2.Relation.RELATION_MEMBER_OF,
            object="group:devops",
        )
        # An omitted proto3 string is the empty string, which the servicer maps
        # to None so that "unknown" stays distinct from "nobody".
        assert request.actor == ""

    def test_delete_tuple_request_carries_an_actor(self):
        request = authz_pb2.DeleteTupleRequest(
            subject="user:alice",
            relation=authz_pb2.Relation.RELATION_MEMBER_OF,
            object="group:devops",
            actor="user:root",
        )
        assert request.actor == "user:root"


def test_unstable_versions_fail_closed_without_auditing_allow():
    from internal.permission.service import AuthorizationStateChanged

    store, cache, audit = MagicMock(), MagicMock(), MagicMock()
    store.version.side_effect = range(6)
    cache.get.return_value = True
    with pytest.raises(AuthorizationStateChanged):
        PermissionService(store, cache, audit).check("user:a", "read", "doc:1")
    assert cache.get.call_count == 3
    audit.send_decision_event.assert_not_called()


def test_unstable_check_maps_to_unavailable():
    import grpc
    from entrypoints.server.servicer import PermissionServiceServicer
    from internal.permission.service import AuthorizationStateChanged

    container, context = MagicMock(), MagicMock()
    container.rebac.check.side_effect = AuthorizationStateChanged("retry")
    context.abort.side_effect = grpc.RpcError()
    request = authz_pb2.CheckRequest(
        subject="user:a", action=authz_pb2.ACTION_READ, object="doc:1"
    )
    with pytest.raises(grpc.RpcError):
        PermissionServiceServicer(container).Check(request, context)
    context.abort.assert_called_once_with(grpc.StatusCode.UNAVAILABLE, "retry")
