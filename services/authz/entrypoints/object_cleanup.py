"""Run one independent Kafka consumer group per cleanup target."""

import argparse
import logging
import os
import sys
from pathlib import Path

import grpc

for root in Path(__file__).resolve().parents:
    if (root / "shared").is_dir():
        sys.path.insert(0, str(root))
        break

from internal.config import cfg
from internal.repositories.kafka.object_deleted import Deletion, consume
from internal.repositories.neo4j.store import Neo4jStore
from shared.pkg.py_kit import logger


def delete_blob(storage, event: Deletion):
    from shared.pkg.py.storage.v1.storage_pb2 import DeleteObjectRequest

    if event.blob_id is not None:
        result = storage.DeleteObject(
            DeleteObjectRequest(blob_id=event.blob_id), timeout=10
        )
        if not result.success:
            raise RuntimeError("Storage did not confirm blob deletion")


def remove_grants(store, event: Deletion):
    if event.retire_object:
        store.retire_object(event.generation)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("target", choices=("storage", "authz"))
    target = parser.parse_args().target
    logging.basicConfig(level=logging.INFO)
    topic = os.getenv("KAFKA_OBJECT_DELETED_TOPIC", "object-deleted")
    if target == "storage":
        from shared.pkg.py.storage.v1.storage_pb2_grpc import DataStorageServiceStub

        with grpc.insecure_channel(
            os.getenv("STORAGE_GRPC_ADDR", "localhost:50053")
        ) as channel:
            storage = DataStorageServiceStub(channel)
            consume(
                cfg.kafka_bootstrap(),
                topic,
                target,
                lambda event: delete_blob(storage, event),
            )
    else:
        logger.init(cfg)
        logging.getLogger("neo4j").setLevel(logging.WARNING)
        store = Neo4jStore(cfg.neo4j_uri(), cfg.neo4j_user(), cfg.neo4j_password())
        try:
            consume(
                cfg.kafka_bootstrap(),
                topic,
                target,
                lambda event: remove_grants(store, event),
            )
        finally:
            store.close()


if __name__ == "__main__":
    main()
