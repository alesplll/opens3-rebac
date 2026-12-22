"""Relay committed mutations and reclaim retired resource hashes."""
import json
import logging
import time
from pathlib import Path

from confluent_kafka import Consumer, KafkaError, KafkaException
from confluent_kafka.admin import AdminClient, NewTopic

from internal.repositories.cache.redis_cache import RedisDecisionCache
from internal.repositories.kafka.producer import AuditProducer
from internal.repositories.neo4j.store import Neo4jStore

logger = logging.getLogger(__name__)
HEARTBEAT = Path("/tmp/authz-invalidator.ready")


class CacheInvalidationConsumer:
    def __init__(self, bootstrap_servers: str, redis_cache: RedisDecisionCache,
                 store: Neo4jStore, producer: AuditProducer):
        # A fresh broker may have no topic until the first mutation. Subscribe
        # only after provisioning it, so readiness needs no synthetic event.
        admin = AdminClient({"bootstrap.servers": bootstrap_servers})
        if producer.topic not in admin.list_topics(timeout=10).topics:
            topic = NewTopic(producer.topic, num_partitions=-1, replication_factor=-1)
            try:
                admin.create_topics([topic], request_timeout=10)[producer.topic].result()
            except KafkaException as exc:
                if exc.args[0].code() != KafkaError.TOPIC_ALREADY_EXISTS:
                    raise

        self.consumer = Consumer({
            "bootstrap.servers": bootstrap_servers,
            "group.id": "cache-invalidator",
            "auto.offset.reset": "earliest",
            "enable.auto.offset.store": False,
        })
        self.consumer.subscribe([producer.topic])
        self.redis_cache = redis_cache
        self.store = store
        self.producer = producer

    def relay(self):
        pending = self.store.pending_events()
        if pending:
            delivered = self.producer.publish_batch(pending)
            if delivered:
                self.store.acknowledge(delivered)
            logger.info("Outbox delivered %d/%d", len(delivered), len(pending))
            if len(delivered) != len(pending):
                raise RuntimeError("Kafka did not acknowledge the entire batch")

    def run(self):
        next_relay = 0
        HEARTBEAT.unlink(missing_ok=True)
        try:
            while True:
                msg = self.consumer.poll(0.5)
                if msg is not None:
                    if msg.error():
                        logger.error("Consumer error: %s", msg.error())
                        HEARTBEAT.unlink(missing_ok=True)
                    else:
                        try:
                            self._handle_event(json.loads(msg.value() or b""))
                        except ValueError:
                            logger.warning("Skipping malformed event at offset %s", msg.offset())
                        self.consumer.store_offsets(message=msg)

                if time.monotonic() >= next_relay:
                    self.relay()
                    self.redis_cache.health()
                    if self.consumer.assignment():
                        self.consumer.list_topics(timeout=5)
                        HEARTBEAT.touch()
                    next_relay = time.monotonic() + 1
        finally:
            HEARTBEAT.unlink(missing_ok=True)
            self.consumer.close()

    def _handle_event(self, event: dict):
        if not isinstance(event, dict) or event.get("event_type") not in ("tuple_written", "tuple_removed"):
            return
        previous = event.get("previous")
        edge = event.get("tuple")
        if isinstance(previous, str) and isinstance(edge, dict) and isinstance(edge.get("object"), str):
            # Membership fields expire with their hash. Never scan Redis or
            # delete the current generation on late or duplicate delivery.
            self.redis_cache.discard(edge["object"], previous)
            logger.info("Retired resource hash for event %s", event.get("event_id"))
