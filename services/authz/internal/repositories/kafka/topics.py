"""Provision Kafka topics before subscribing on a fresh development broker."""

from confluent_kafka import KafkaError, KafkaException
from confluent_kafka.admin import AdminClient, NewTopic


def ensure_topic(servers: str, name: str) -> None:
    admin = AdminClient({"bootstrap.servers": servers})
    if name in admin.list_topics(timeout=10).topics:
        return
    topic = NewTopic(name, num_partitions=-1, replication_factor=-1)
    try:
        admin.create_topics([topic], request_timeout=10)[name].result()
    except KafkaException as exc:
        if exc.args[0].code() != KafkaError.TOPIC_ALREADY_EXISTS:
            raise
