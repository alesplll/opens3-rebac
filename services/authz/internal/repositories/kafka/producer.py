"""Kafka producer for audit events."""

import json
import logging
import time

from confluent_kafka import Producer


logger = logging.getLogger(__name__)


class AuditProducer:
    """Produces audit events to Kafka."""

    def __init__(
        self, bootstrap_servers: str = "localhost:9092", topic: str = "auth-changes"
    ):
        self.producer = Producer(
            {
                "bootstrap.servers": bootstrap_servers,
                "message.timeout.ms": 10000,
                "acks": "all",
            }
        )
        self.topic = topic
        logger.info(f"Audit producer initialized: {bootstrap_servers}/{topic}")

    def publish_batch(self, changes: list[dict]) -> list[str]:
        """Only broker-acknowledged IDs can be removed from the graph outbox."""
        delivered = []
        for change in changes:
            event = {
                "event_id": change["event_id"],
                "event_type": change["event_type"],
                "timestamp": change["timestamp"],
                "tuple": {
                    k: change.get(k) for k in ("subject", "relation", "object", "actor")
                },
                "previous": change.get("previous"),
            }

            def confirmed(err, msg, event_id=change["event_id"]):
                self._delivery_report(err, msg)
                if err is None:
                    delivered.append(event_id)

            self.producer.produce(
                self.topic, value=json.dumps(event).encode(), callback=confirmed
            )
        self.producer.flush(12)
        return delivered

    def send_decision_event(
        self, subject: str, action: str, object_: str, allowed: bool
    ) -> None:
        """Send access decision audit event (ACCESS_GRANTED / ACCESS_DENIED)."""
        event = {
            "event_type": "ACCESS_GRANTED" if allowed else "ACCESS_DENIED",
            "timestamp": int(1000 * time.time()),  # ms
            "subject": subject,
            "action": action,
            "object": object_,
        }
        self.producer.produce(
            topic=self.topic,
            value=json.dumps(event).encode("utf-8"),
            callback=self._delivery_report,
        )
        self.producer.poll(0)

    def _delivery_report(self, err, msg):
        """Delivery callback."""
        if err is not None:
            logger.error(f"Message delivery failed: {err}")
        else:
            logger.debug(f"Message delivered to {msg.topic()} [{msg.partition()}]")
