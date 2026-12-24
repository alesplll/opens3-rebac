"""Exercise the actual graph and Redis without relying on Kafka delivery."""

import os
from concurrent.futures import ThreadPoolExecutor
from threading import Event
from unittest.mock import MagicMock
from uuid import uuid4

import pytest

from internal.permission.service import PermissionService
from internal.repositories.cache.redis_cache import RedisDecisionCache
from internal.repositories.neo4j.store import Neo4jStore
from internal.types import Tuple

pytestmark = pytest.mark.integration
USER, DOC = "user:alice", "doc:1"
GRANT = Tuple(USER, "HAS_PERMISSION", DOC, level="admin")


@pytest.fixture
def service():
    store = Neo4jStore(
        os.getenv("NEO4J_URI", "bolt://localhost:7687"),
        os.getenv("NEO4J_USER", "neo4j"),
        os.getenv("NEO4J_PASSWORD", "password123"),
    )
    cache = RedisDecisionCache(
        os.getenv("REDIS_HOST", "localhost"),
        int(os.getenv("REDIS_PORT", 6379)),
        prefix=f"test:{uuid4()}",
    )
    cache.health()
    with store.driver.session() as session:
        session.run("MATCH (n) DETACH DELETE n").consume()
    try:
        yield PermissionService(store, cache, MagicMock())
    finally:
        with store.driver.session() as session:
            session.run("MATCH (n) DETACH DELETE n").consume()
        store.close()


def test_resource_revoke_and_regrant_preserve_unrelated_hit(service):
    assert service.write_tuple(GRANT)
    assert service.write_tuple(Tuple(USER, "HAS_PERMISSION", "doc:2", level="read"))
    for action in ("read", "delete"):
        assert service.check(USER, action, DOC)[0]
    assert service.check(USER, "read", "doc:2")[0]
    assert service.delete_tuple(GRANT)
    for action in ("read", "delete"):
        assert not service.check(USER, action, DOC)[0]
    assert service.check(USER, "read", "doc:2") == (True, "cache hit: granted")
    assert service.write_tuple(GRANT)
    assert service.check(USER, "delete", DOC)[0]


@pytest.mark.parametrize("removed", [0, 1, 2])
def test_nested_membership_and_group_permission(service, removed):
    edges = [
        Tuple(USER, "MEMBER_OF", "group:a"),
        Tuple("group:a", "MEMBER_OF", "group:b"),
        Tuple("group:b", "HAS_PERMISSION", DOC, level="admin"),
    ]
    for edge in edges:
        assert service.write_tuple(edge)
    assert service.write_tuple(
        Tuple("group:b", "HAS_PERMISSION", "doc:2", level="read")
    )
    assert service.check(USER, "read", DOC)[0]
    assert service.check(USER, "read", "doc:2")[0]
    assert service.delete_tuple(edges[removed])
    assert not service.check(USER, "read", DOC)[0]
    assert service.check(USER, "read", "doc:2")[0] == (removed == 2)
    assert service.write_tuple(edges[removed])
    assert service.check(USER, "read", DOC)[0]


@pytest.mark.parametrize("hit", [False, True])
def test_revoke_while_check_holds_old_allow(service, monkeypatch, hit):
    assert service.write_tuple(GRANT)
    if hit:
        assert service.check(USER, "read", DOC)[0]
    service._audit_producer.reset_mock()
    arrived, resume = Event(), Event()
    target, method = (service._cache, "get") if hit else (service._store, "check")
    original = getattr(target, method)

    def paused(*args):
        result = original(*args)
        if result is True:
            arrived.set()
            assert resume.wait(10)
        return result

    monkeypatch.setattr(target, method, paused)
    with ThreadPoolExecutor(max_workers=1) as pool:
        future = pool.submit(service.check, USER, "read", DOC)
        try:
            assert arrived.wait(10)
            assert service.delete_tuple(GRANT)
        finally:
            resume.set()
        assert not future.result(timeout=10)[0]
    service._audit_producer.send_decision_event.assert_called_once_with(
        USER, "read", DOC, False
    )
    assert service.check(USER, "read", DOC) == (False, "cache hit: denied")


def test_hash_deadline_does_not_slide(service):
    assert service.write_tuple(GRANT)
    assert service.check(USER, "read", DOC)[0]
    cache = service._cache
    version = service._store.version(USER, DOC)
    key = cache._key(DOC, version.resource)
    assert 0 < cache._client.ttl(key) <= 30
    cache._client.expire(key, 10)
    assert service.check(USER, "admin", DOC)[0]
    assert 0 < cache._client.ttl(key) <= 10


def test_outbox_only_records_committed_changes(service):
    store = service._store
    assert not service.delete_tuple(GRANT)
    assert store.pending_events() == []
    assert service.write_tuple(GRANT)
    version = store.version(USER, DOC)
    assert service.delete_tuple(GRANT)
    events = store.pending_events()
    assert len(events) == 2
    deleted = next(e for e in events if e["event_type"] == "tuple_removed")
    assert deleted["previous"] == version.resource
    assert deleted["subject"] == USER and deleted["object"] == DOC
    store.acknowledge([deleted["event_id"]])
    assert [e["event_type"] for e in store.pending_events()] == ["tuple_written"]


def test_removing_one_of_two_paths_preserves_other_grant(service):
    for group in ("group:a", "group:b"):
        assert service.write_tuple(Tuple(USER, "MEMBER_OF", group))
        assert service.write_tuple(Tuple(group, "HAS_PERMISSION", DOC, level="read"))
    assert service.check(USER, "read", DOC)[0]
    assert service.delete_tuple(Tuple(USER, "MEMBER_OF", "group:a"))
    assert service.check(USER, "read", DOC)[0]
    assert service.delete_tuple(Tuple(USER, "MEMBER_OF", "group:b"))
    assert not service.check(USER, "read", DOC)[0]


def test_late_cleanup_never_removes_current_hash(service):
    from internal.repositories.cache.invalidation_consumer import (
        CacheInvalidationConsumer,
    )

    worker = CacheInvalidationConsumer.__new__(CacheInvalidationConsumer)
    worker.redis_cache = service._cache
    assert service.write_tuple(GRANT)
    assert service.check(USER, "read", DOC)[0]
    assert service.delete_tuple(GRANT)
    assert not service.check(USER, "read", DOC)[0]
    assert service.write_tuple(GRANT)
    assert service.check(USER, "read", DOC)[0]
    changes = service._store.pending_events()
    assert len(changes) == 3
    for change in reversed(changes * 2):
        worker._handle_event(
            {
                "event_type": change["event_type"],
                "tuple": {"object": DOC},
                "previous": change["previous"],
            }
        )
    assert service.check(USER, "read", DOC) == (True, "cache hit: granted")


def test_delayed_retirement_only_revokes_old_generation(service):
    old_id = str(uuid4())
    old, new, legacy = f"object:{old_id}", f"object:{uuid4()}", "object:bucket/key"
    for resource in (old, new, legacy):
        assert service.write_tuple(
            Tuple(USER, "HAS_PERMISSION", resource, level="read")
        )
        assert service.check(USER, "read", resource)[0]
    assert service.write_tuple(Tuple("group:a", "HAS_PERMISSION", old, level="admin"))
    before = len(service._store.pending_events())
    assert service._store.retire_object(old_id) == 2
    assert service._store.retire_object(old_id) == 0
    assert len(service._store.pending_events()) == before + 2
    assert not service.check(USER, "read", old)[0]
    for resource in (new, legacy):
        assert service.check(USER, "read", resource) == (True, "cache hit: granted")
