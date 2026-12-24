"""Read immutable GC commands. Neither consumer resolves a mutable bucket/key."""

import json
import logging
from dataclasses import dataclass
from uuid import UUID

from confluent_kafka import Consumer, KafkaException

from internal.repositories.kafka.topics import ensure_topic

log = logging.getLogger(__name__)


def canonical_id(value: object) -> str:
    if not isinstance(value, str) or str(UUID(value)) != value:
        raise ValueError("expected canonical UUID")
    return value


@dataclass(frozen=True)
class Deletion:
    generation: str
    version_id: str | None
    blob_id: str | None
    retire_object: bool

    @classmethod
    def parse(cls, raw: bytes) -> "Deletion":
        data = json.loads(raw)
        if not isinstance(data, dict):
            raise ValueError("invalid deletion")
        canonical_id(data.get("event_id"))
        generation = canonical_id(data.get("generation"))
        if (
            generation != data.get("object_id")
            or type(data.get("retire_object")) is not bool
        ):
            raise ValueError("invalid generation or retirement flag")
        if "version_id" not in data or "blob_id" not in data:
            raise ValueError("incomplete cleanup command")
        version, blob = data.get("version_id"), data.get("blob_id")
        if version is not None:
            canonical_id(version)
        if blob is not None:
            canonical_id(blob)
            canonical_id(version)
        elif not data["retire_object"]:
            raise ValueError("empty cleanup command")
        return cls(generation, version, blob, data["retire_object"])


def process(consumer, message, handler):
    try:
        command = Deletion.parse(message.value() or b"")
    except ValueError:
        # Legacy events lack a generation and cannot authorize destructive cleanup.
        log.warning(
            "Ignoring unsafe deletion at %s:%s", message.partition(), message.offset()
        )
    else:
        handler(command)
        log.info("Processed deletion at %s:%s", message.partition(), message.offset())
    # No later offset may be committed if the downstream operation failed.
    for partition in consumer.commit(message=message, asynchronous=False) or []:
        if partition.error:
            raise KafkaException(partition.error)


def consume(servers: str, topic: str, target: str, handler) -> None:
    ensure_topic(servers, topic)
    consumer = Consumer(
        {
            "bootstrap.servers": servers,
            "group.id": f"object-cleanup-{target}-v1",
            "auto.offset.reset": "earliest",
            "enable.auto.commit": False,
            "enable.auto.offset.store": False,
        }
    )
    consumer.subscribe([topic])
    try:
        while True:
            msg = consumer.poll(1)
            if msg is None:
                continue
            if msg.error():
                raise KafkaException(msg.error())
            process(consumer, msg, handler)
    finally:
        consumer.close()
