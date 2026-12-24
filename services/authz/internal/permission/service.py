"""ReBAC core service."""

import time
from typing import List

from internal.permission.interfaces import GraphStore
from internal.repositories.cache.interfaces import DecisionCache
from internal.repositories.kafka.producer import AuditProducer
from internal.types import Tuple
from internal import metric as authz_metrics

from shared.pkg.py_kit import logger
from shared.pkg.py_kit.tracing import start_span


class AuthorizationStateChanged(RuntimeError):
    """No stable version was observed within the retry budget."""


class PermissionService:
    """ReBAC authorization service."""

    def __init__(
        self,
        store: GraphStore,
        cache: DecisionCache,
        audit_producer: AuditProducer,
    ):
        self._store = store
        self._cache = cache
        self._audit_producer = audit_producer

    def _mutate_tuple(self, tuple_: Tuple, op: str) -> bool:
        """The store commits the audit outbox entry together with the change."""
        store_fn = getattr(self._store, f"{op}_tuple")
        with start_span(
            f"rebac.{op}_tuple",
            subject=tuple_.subject,
            relation=tuple_.relation,
            object=tuple_.object,
        ):
            t0 = time.perf_counter()
            recorded_at = store_fn(tuple_)
            authz_metrics.record_neo4j_query(op, time.perf_counter() - t0)

        return recorded_at is not None

    def write_tuple(self, tuple_: Tuple) -> bool:
        """Write relationship tuple to Neo4j."""
        logger.info(
            {},
            "Writing tuple",
            subject=tuple_.subject,
            relation=tuple_.relation,
            object=tuple_.object,
        )
        success = self._mutate_tuple(tuple_, "write")
        logger.debug({}, "Write tuple result", success=success)
        return success

    def delete_tuple(self, tuple_: Tuple) -> bool:
        """Delete relationship tuple from Neo4j."""
        logger.info(
            {},
            "Deleting tuple",
            subject=tuple_.subject,
            relation=tuple_.relation,
            object=tuple_.object,
        )
        success = self._mutate_tuple(tuple_, "delete")
        logger.debug({}, "Delete tuple result", success=success)
        return success

    def read_tuples(self, subject: str) -> List[Tuple]:
        """Read all outgoing relationships for subject."""
        logger.debug({}, "Reading tuples", subject=subject)

        with start_span("rebac.read_tuples", subject=subject):
            t0 = time.perf_counter()
            tuples = self._store.read_tuples(subject)
            authz_metrics.record_neo4j_query("read", time.perf_counter() - t0)

        logger.debug({}, "Read tuples result", subject=subject, count=len(tuples))
        return tuples

    def check(self, subject: str, action: str, object: str) -> tuple[bool, str]:
        """Validate both hits and graph lookups against committed graph versions."""
        with start_span(
            "rebac.check", subject=subject, action=action, object=object
        ) as root_span:
            for attempt in range(3):
                version = self._store.version(subject, object)
                with start_span("cache.lookup") as span:
                    allowed = self._cache.get(subject, action, object, version)
                    cache_hit = allowed is not None
                    span.set_attribute("result", "hit" if cache_hit else "miss")

                if allowed is not None:
                    authz_metrics.record_cache_hit()
                else:
                    authz_metrics.record_cache_miss()
                    with start_span("neo4j.check") as span:
                        t0 = time.perf_counter()
                        allowed = self._store.check(subject, action, object)
                        authz_metrics.record_neo4j_query(
                            "check", time.perf_counter() - t0
                        )
                        span.set_attribute("result", "allow" if allowed else "deny")
                    self._cache.set(
                        subject, action, object, allowed, version, ttl_seconds=30
                    )

                # A concurrent write may have retired this hash or membership field.
                # Never reuse the decision with a newer version.
                if self._store.version(subject, object) == version:
                    root_span.set_attribute("version_retries", attempt)
                    break
            else:
                raise AuthorizationStateChanged("Authorization changed during check")

            result_str = "allow" if allowed else "deny"
            if cache_hit:
                reason = "cache hit: granted" if allowed else "cache hit: denied"
            else:
                reason = (
                    "graph lookup: path found"
                    if allowed
                    else "graph lookup: no path found"
                )
            authz_metrics.record_decision(action, result_str)
            root_span.set_attribute("result", result_str)
            root_span.set_attribute("cache_hit", cache_hit)

            logger.info(
                {},
                "Authorization decision",
                subject=subject,
                action=action,
                object=object,
                result=result_str,
                cache_hit=cache_hit,
            )

            with start_span("audit.emit", result=result_str):
                self._audit_producer.send_decision_event(
                    subject, action, object, allowed
                )

        return allowed, reason

    def health_check(self) -> None:
        """Check all dependencies. Raises if any is unavailable."""
        errors = []
        try:
            self._store.health()
        except Exception as e:
            logger.warn({}, "Neo4j health check failed", error=str(e))
            errors.append(str(e))
        try:
            self._cache.health()
        except Exception as e:
            logger.warn({}, "Redis health check failed", error=str(e))
            errors.append(str(e))
        if errors:
            raise RuntimeError(f"Health check failed: {'; '.join(errors)}")

    def close(self) -> None:
        """Close underlying storage."""
        self._store.close()
