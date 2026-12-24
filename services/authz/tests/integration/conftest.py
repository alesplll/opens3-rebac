"""Check the dedicated database before running integration tests."""

import os

import pytest
from neo4j import GraphDatabase


@pytest.fixture(scope="session", autouse=True)
def require_neo4j():
    uri = os.environ.get("NEO4J_URI", "bolt://localhost:7687")
    user = os.environ.get("NEO4J_USER", "neo4j")
    password = os.environ.get("NEO4J_PASSWORD", "password123")
    with GraphDatabase.driver(uri, auth=(user, password)) as driver:
        driver.verify_connectivity()
