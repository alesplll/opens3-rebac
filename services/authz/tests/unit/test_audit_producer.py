"""Broker acknowledgements control outbox deletion."""

import json
from unittest.mock import MagicMock

import pytest

from internal.repositories.kafka.producer import AuditProducer
from internal.repositories.cache.invalidation_consumer import CacheInvalidationConsumer


def test_acknowledge_only_confirmed_events_and_preserve_graph_time():
    producer = AuditProducer.__new__(AuditProducer)
    producer.producer = MagicMock()
    producer.topic = "auth-changes"
    worker = CacheInvalidationConsumer.__new__(CacheInvalidationConsumer)
    worker.producer = producer
    worker.store = MagicMock()
    change = dict(
        event_type="tuple_removed",
        timestamp=1789317191374,
        subject="user:alex",
        relation="HAS_PERMISSION",
        object="doc:1",
        previous="v1",
    )
    worker.store.pending_events.return_value = [
        dict(change, event_id=i) for i in ("a", "b")
    ]

    def flush(timeout):
        first, second = producer.producer.produce.call_args_list
        second.kwargs["callback"]("offline", None)
        first.kwargs["callback"](None, MagicMock())

    producer.producer.flush.side_effect = flush
    with pytest.raises(RuntimeError, match="acknowledge"):
        worker.relay()
    worker.store.acknowledge.assert_called_once_with(["a"])
    event = json.loads(producer.producer.produce.call_args_list[0].kwargs["value"])
    assert event["timestamp"] == change["timestamp"]
    assert event["event_id"] == "a"
    assert event["tuple"]["actor"] is None
    assert event["previous"] == "v1"


def test_duplicate_and_reordered_events_only_discard_retired_generations():
    worker = CacheInvalidationConsumer.__new__(CacheInvalidationConsumer)
    worker.redis_cache = MagicMock()
    for previous in ("v2", "v1", "v2", None):
        worker._handle_event(
            dict(
                event_type="tuple_written", previous=previous, tuple={"object": "doc:1"}
            )
        )
    assert [c.args for c in worker.redis_cache.discard.call_args_list] == [
        ("doc:1", "v2"),
        ("doc:1", "v1"),
        ("doc:1", "v2"),
    ]
