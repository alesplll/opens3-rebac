from abc import ABC, abstractmethod
from typing import Optional
from internal.types import DecisionVersion


class DecisionCache(ABC):
    """Contract for decision cache implementations."""

    @abstractmethod
    def get(
        self, subject: str, action: str, object_: str, version: DecisionVersion
    ) -> Optional[bool]:
        """Return cached decision or None if not present."""
        raise NotImplementedError

    @abstractmethod
    def set(
        self,
        subject: str,
        action: str,
        object_: str,
        allowed: bool,
        version: DecisionVersion,
        ttl_seconds: int,
    ) -> None:
        """Store decision with expiration."""
        raise NotImplementedError

    @abstractmethod
    def health(self) -> None:
        """Raise if cache is unavailable."""
        raise NotImplementedError
