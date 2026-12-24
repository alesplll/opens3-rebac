"""Standalone AuthZ outbox relay and Kafka invalidator."""

import logging
import sys
from pathlib import Path

for root in Path(__file__).resolve().parents:
    if (root / "shared").is_dir():
        sys.path.insert(0, str(root))
        break

from shared.pkg.py_kit import logger

from internal.config import cfg
from internal.repositories.cache.invalidation_consumer import CacheInvalidationConsumer
from internal.repositories.cache.redis_cache import RedisDecisionCache
from internal.repositories.kafka.producer import AuditProducer
from internal.repositories.neo4j.store import Neo4jStore


def main():
    logging.basicConfig(level=logging.INFO)
    logger.init(cfg)
    logging.getLogger("neo4j").setLevel(logging.WARNING)
    store = Neo4jStore(cfg.neo4j_uri(), cfg.neo4j_user(), cfg.neo4j_password())
    try:
        CacheInvalidationConsumer(
            cfg.kafka_bootstrap(),
            RedisDecisionCache(cfg.redis_host(), cfg.redis_port()),
            store,
            AuditProducer(cfg.kafka_bootstrap()),
        ).run()
    finally:
        store.close()


if __name__ == "__main__":
    main()
