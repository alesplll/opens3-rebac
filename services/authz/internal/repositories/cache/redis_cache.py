from typing import Optional
import logging
import json
from internal.types import DecisionVersion
import redis
from internal.repositories.cache.interfaces import DecisionCache

logger = logging.getLogger(__name__)


class RedisDecisionCache(DecisionCache):
    """Decision cache backed by Redis."""

    def __init__(
        self,
        host: str = "localhost",
        port: int = 6379,
        db: int = 0,
        prefix: str = "auth_decision",
    ):
        self._client = redis.Redis(host=host, port=port, db=db, decode_responses=True)
        self._prefix = prefix
        logger.info(f"Connected to Redis: {host}:{port}, db {db}")

    def _key(self, resource: str, epoch: str) -> str:
        return f"{self._prefix}:v2:{epoch}:{resource}"

    @staticmethod
    def _field(subject: str, action: str, version: DecisionVersion) -> str:
        return json.dumps([subject, action, version.membership])

    def get(
        self, subject: str, action: str, object_: str, version: DecisionVersion
    ) -> Optional[bool]:
        value = self._client.hget(
            self._key(object_, version.resource), self._field(subject, action, version)
        )
        return None if value is None else value == "1"

    def set(
        self,
        subject: str,
        action: str,
        object_: str,
        allowed: bool,
        version: DecisionVersion,
        ttl_seconds: int,
    ) -> None:
        key = self._key(object_, version.resource)
        # One absolute deadline for the hash. Later writes cannot extend it.
        with self._client.pipeline(transaction=True) as pipe:
            pipe.hset(key, self._field(subject, action, version), int(allowed))
            pipe.execute_command("EXPIRE", key, ttl_seconds, "NX")
            pipe.execute()

    def discard(self, resource: str, previous: str) -> None:
        self._client.unlink(self._key(resource, previous))

    def health(self) -> None:
        """Raise if Redis is unreachable."""
        self._client.ping()
