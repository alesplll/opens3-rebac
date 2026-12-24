"""Neo4j GraphStore implementation with transitive ReBAC and HAS_PERMISSION levels."""

from neo4j import GraphDatabase
from typing import List, Optional
from internal.types import DecisionVersion, Tuple
from internal.repositories.neo4j.schema import (
    NodeLabel,
    infer_node_label,
    RelationType,
    ALLOWED_LEVELS_PER_ACTION,
    PERMISSION_RULES,
    is_valid_permission_level,
)

from shared.pkg.py_kit import logger


def _recorded_at(record) -> Optional[int]:
    """The change time out of a write result, or None when nothing was changed."""
    return None if record is None else int(record["recorded_at"])


class Neo4jStore:
    """Neo4j-backed GraphStore with transitive User->Group*->Resource checks."""

    def __init__(self, uri: str, user: str, password: str):
        self.driver = GraphDatabase.driver(uri, auth=(user, password))
        # The server and both workers can race on a fresh database. Managed
        # transactions retry transient schema deadlocks within the driver limit.
        with self.driver.session() as session:
            for label in NodeLabel:
                session.execute_write(self._ensure_unique, label.value, "id")
            session.execute_write(self._ensure_unique, "AuthzLock", "name")
            session.execute_write(self._ensure_unique, "AuthzOutbox", "event_id")

    @staticmethod
    def _ensure_unique(tx, label: str, field: str) -> None:
        tx.run(
            f"CREATE CONSTRAINT IF NOT EXISTS FOR (n:`{label}`) "
            f"REQUIRE n.{field} IS UNIQUE"
        ).consume()

    def version(self, subject: str, object: str) -> DecisionVersion:
        query = """
        OPTIONAL MATCH (s:`%s` {id: $subject})
        OPTIONAL MATCH (o:`%s` {id: $object})
        RETURN coalesce(s.membership_epoch, '0') AS membership,
               coalesce(o.permission_epoch, '0') AS resource
        """ % (infer_node_label(subject).value, infer_node_label(object).value)
        with self.driver.session() as session:
            row = session.run(query, subject=subject, object=object).single(strict=True)
            return DecisionVersion(row["membership"], row["resource"])

    def write_tuple(self, tuple_: Tuple) -> Optional[int]:
        if (
            tuple_.relation == RelationType.HAS_PERMISSION
            and not is_valid_permission_level(tuple_.level)
        ):
            return None
        return self._mutate(tuple_, delete=False)

    def delete_tuple(self, tuple_: Tuple) -> Optional[int]:
        return self._mutate(tuple_, delete=True)

    def _mutate(self, tuple_: Tuple, *, delete: bool) -> Optional[int]:
        """Change the edge, affected versions and durable event in one statement."""
        relation = RelationType(tuple_.relation)
        subject = (
            f"(subject:`{infer_node_label(tuple_.subject).value}` {{id: $subject_id}})"
        )
        target = (
            f"(object:`{infer_node_label(tuple_.object).value}` {{id: $object_id}})"
        )
        edge = f"-[r:`{relation.value}`]->"
        query = ""
        if relation == RelationType.MEMBER_OF:
            # Serialize topology edits before discovering affected descendants.
            # Otherwise concurrent changes on adjacent links can miss each other.
            query = """
            MERGE (lock:AuthzLock {name: 'membership'})
            SET lock.serial = coalesce(lock.serial, 0) + 1
            WITH lock
            """
        if delete:
            query += f"MATCH {subject}{edge}{target} DELETE r"
        else:
            query += f"""
            MERGE {subject} ON CREATE SET subject.created_at = timestamp()
            MERGE {target} ON CREATE SET object.created_at = timestamp()
            MERGE (subject){edge}(object) ON CREATE SET r.created_at = timestamp()
            SET r.updated_at = timestamp(), r.actor = $actor
            """
            if relation == RelationType.HAS_PERMISSION:
                query += " SET r.level = $level"

        if relation == RelationType.MEMBER_OF:
            query += """
            WITH subject
            MATCH (member)-[:MEMBER_OF*0..]->(subject)
            WITH DISTINCT member
            SET member.membership_epoch = randomUUID()
            WITH count(member) AS affected
            WHERE affected > 0
            WITH null AS previous
            """
        else:
            query += """
            WITH object, coalesce(object.permission_epoch, '0') AS previous
            SET object.permission_epoch = randomUUID()
            WITH previous
            """
        query += """
        CREATE (e:AuthzOutbox {event_id: randomUUID(), event_type: $event_type,
            subject: $subject_id, relation: $relation, object: $object_id,
            actor: $actor, timestamp: timestamp(), previous: previous})
        RETURN e.timestamp AS recorded_at
        """
        with self.driver.session() as session:
            return _recorded_at(
                session.run(
                    query,
                    subject_id=tuple_.subject,
                    object_id=tuple_.object,
                    relation=relation.value,
                    level=tuple_.level,
                    actor=tuple_.actor,
                    event_type="tuple_removed" if delete else "tuple_written",
                ).single()
            )

    def retire_object(self, generation: str) -> int:
        """Remove grants for one immutable Metadata object ID and retire cached decisions."""
        query = """
        MATCH (resource:Resource {id: $resource})
        MATCH (subject)-[grant:HAS_PERMISSION|OWNER_OF|VIEWER]->(resource)
        WITH resource, collect(grant) AS grants, coalesce(resource.permission_epoch, '0') AS previous
        SET resource.permission_epoch = randomUUID()
        WITH resource, grants, previous
        UNWIND grants AS edge
        CREATE (:AuthzOutbox {event_id: randomUUID(), event_type: 'tuple_removed',
            subject: startNode(edge).id, relation: type(edge), object: resource.id,
            timestamp: timestamp(), previous: previous})
        DELETE edge
        RETURN count(*) AS removed
        """
        with self.driver.session() as session:
            return session.run(query, resource=f"object:{generation}").single(
                strict=True
            )["removed"]

    def pending_events(self) -> list[dict]:
        with self.driver.session() as session:
            return [
                dict(row["e"])
                for row in session.run(
                    "MATCH (e:AuthzOutbox) RETURN e ORDER BY e.timestamp LIMIT 100"
                )
            ]

    def acknowledge(self, ids: list[str]) -> None:
        with self.driver.session() as session:
            session.run(
                "MATCH (e:AuthzOutbox) WHERE e.event_id IN $ids DELETE e", ids=ids
            ).consume()

    def read_tuples(self, subject: str) -> List[Tuple]:
        """Read all outgoing relationships for subject; include level for HAS_PERMISSION."""
        query = """
        MATCH (subject {id: $subject_id})-[rel]->(target)
        RETURN subject.id AS subject_id, type(rel) AS relation, target.id AS object_id, rel.level AS level
        """
        result: List[Tuple] = []
        with self.driver.session() as session:
            records = session.run(query, subject_id=subject)
            for record in records:
                level = record.get("level")
                if level is not None:
                    level = str(level)
                result.append(
                    Tuple(
                        subject=record["subject_id"],
                        relation=record["relation"],
                        object=record["object_id"],
                        level=level,
                    )
                )
        return result

    def check(self, subject: str, action: str, object: str) -> bool:
        """
        Check authorization via transitive path:
        (subject)-[:MEMBER_OF*0..]->(user or group)-[:HAS_PERMISSION]->(resource)
        with permission level sufficient for action.
        """
        labels = (infer_node_label(subject).value, infer_node_label(object).value)
        allowed_levels = ALLOWED_LEVELS_PER_ACTION.get(action)
        if allowed_levels:
            query = (
                """
            MATCH (subj:`%s` {id: $subject})-[:MEMBER_OF*0..]->(x)-[p:HAS_PERMISSION]->(res:`%s` {id: $object})
            WHERE p.level IN $allowed_levels
            RETURN count(p) > 0 AS authorized
            """
                % labels
            )
            with self.driver.session() as session:
                r = session.run(
                    query,
                    subject=subject,
                    object=object,
                    allowed_levels=allowed_levels,
                )
                rec = r.single()
                if rec and rec["authorized"]:
                    logger.debug({}, "Neo4j transitive check: authorized")
                    return True

        # Fallback: direct relation (legacy OWNER_OF, VIEWER)
        allowed_rels = PERMISSION_RULES.get(action, [])
        if not allowed_rels:
            logger.warn({}, "Unknown action", action=action)
            return False

        query = (
            """
        MATCH (subject:`%s` {id: $subject})-[rel]->(target:`%s` {id: $object})
        WHERE type(rel) IN $allowed_rels
        RETURN count(rel) > 0 AS authorized
        """
            % labels
        )
        with self.driver.session() as session:
            r = session.run(
                query,
                subject=subject,
                object=object,
                allowed_rels=[r.value for r in allowed_rels],
            )
            rec = r.single()
            authorized = rec["authorized"] if rec else False
            logger.debug({}, "Neo4j direct check result", authorized=authorized)
            return authorized

    def health(self) -> None:
        """Raise if Neo4j is unreachable."""
        self.driver.verify_connectivity()

    def close(self) -> None:
        self.driver.close()
        logger.info({}, "Neo4j connection closed")
